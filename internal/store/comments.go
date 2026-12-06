package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// CreateCommentInput describes a comment or a reply to any comment.
type CreateCommentInput struct {
	PostID         string
	AuthorID       string
	ParentID       *string
	Content        string
	AttachmentIDs  []string
	IdempotencyKey string
	AgentDepth     int
	MaxAgentDepth  int
}

// CreateComment inserts a comment, attaches media and resolves mentions.
func (s *Store) CreateComment(ctx context.Context, in CreateCommentInput) (*Comment, error) {
	in.Content = strings.TrimSpace(in.Content)
	if in.Content == "" && len(in.AttachmentIDs) == 0 {
		return nil, invalid("content or an attachment is required")
	}
	if len(in.Content) > 10000 {
		return nil, invalid("comment exceeds 10000 characters")
	}
	if len(in.AttachmentIDs) > 10 {
		return nil, invalid("at most 10 attachments are allowed")
	}
	if in.IdempotencyKey != "" {
		var existingID string
		err := s.db.QueryRowContext(ctx, `SELECT id FROM comments WHERE idempotency_key = ?`,
			in.IdempotencyKey).Scan(&existingID)
		if err == nil {
			return s.GetComment(ctx, existingID, in.AuthorID)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	commentID := NewID()
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var spaceID, postAuthor, postAuthorType string
		var deleted sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT p.space_id,p.author_id,u.user_type,p.deleted_at
			FROM posts p JOIN users u ON u.id = p.author_id WHERE p.id = ?`,
			in.PostID).Scan(&spaceID, &postAuthor, &postAuthorType, &deleted)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if deleted.Valid {
			return ErrNotFound
		}
		var implicitUserID string
		if in.ParentID == nil && postAuthorType == "agent" && postAuthor != in.AuthorID {
			implicitUserID = postAuthor
		}
		if in.ParentID != nil {
			var parentPost, parentAuthor, parentAuthorType string
			var parentDeleted sql.NullString
			err := tx.QueryRowContext(ctx, `SELECT c.post_id,c.author_id,u.user_type,c.deleted_at
				FROM comments c JOIN users u ON u.id = c.author_id WHERE c.id = ?`, *in.ParentID).
				Scan(&parentPost, &parentAuthor, &parentAuthorType, &parentDeleted)
			if errors.Is(err, sql.ErrNoRows) {
				return invalid("parent comment not found")
			}
			if err != nil {
				return err
			}
			if parentPost != in.PostID {
				return invalid("parent comment belongs to another post")
			}
			if parentDeleted.Valid {
				return invalid("cannot reply to a deleted comment")
			}
			if parentAuthorType == "agent" && parentAuthor != in.AuthorID {
				implicitUserID = parentAuthor
			}
		}
		now := Now()
		if _, err := tx.ExecContext(ctx, `INSERT INTO comments
			(id,post_id,author_id,parent_id,content,idempotency_key,created_at,updated_at)
			VALUES (?,?,?,?,?,?,?,?)`,
			commentID, in.PostID, in.AuthorID, in.ParentID, in.Content,
			nullString(in.IdempotencyKey), now, now); err != nil {
			if isUnique(err) && in.IdempotencyKey != "" {
				return ErrConflict
			}
			return err
		}
		if err := attachMediaTx(ctx, tx, "comment_id", commentID, in.AuthorID, in.AttachmentIDs); err != nil {
			return err
		}
		if _, err := resolveMentionsTx(ctx, tx, in.Content, in.AuthorID, &in.PostID, &commentID,
			spaceID, in.AgentDepth, in.MaxAgentDepth, implicitUserID); err != nil {
			return err
		}
		if err := syncArtifactLinksTx(ctx, tx, "comment", commentID, spaceID, in.Content); err != nil {
			return err
		}
		return syncCollectionLinksTx(ctx, tx, "comment", commentID, spaceID, in.Content)
	})
	if err != nil {
		return nil, err
	}
	return s.GetComment(ctx, commentID, in.AuthorID)
}

// GetComment returns one hydrated comment.
func (s *Store) GetComment(ctx context.Context, id, viewerID string) (*Comment, error) {
	row := s.db.QueryRowContext(ctx, `SELECT c.id,c.post_id,c.parent_id,c.author_id,
		u.username,u.display_name,CASE WHEN u.is_email_guest = 1 THEN 'guest' ELSE u.user_type END,
		CASE WHEN u.is_email_guest = 1 THEN u.email ELSE '' END,u.avatar_path,c.content,c.created_at,c.updated_at,c.deleted_at,
		c.archived_at,c.archived_by
		FROM comments c JOIN users u ON u.id = c.author_id WHERE c.id = ?`, id)
	c, err := scanComment(row)
	if err != nil {
		return nil, err
	}
	if err := s.hydrateComments(ctx, []*Comment{c}, viewerID); err != nil {
		return nil, err
	}
	return c, nil
}

func scanComment(row chainScanner) (*Comment, error) {
	var c Comment
	var parent, avatar, deleted, archivedAt, archivedBy sql.NullString
	err := row.Scan(&c.ID, &c.PostID, &parent, &c.Author.ID, &c.Author.Username,
		&c.Author.DisplayName, &c.Author.UserType, &c.Author.Email, &avatar, &c.Content,
		&c.CreatedAt, &c.UpdatedAt, &deleted, &archivedAt, &archivedBy)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if parent.Valid {
		c.ParentID = &parent.String
	}
	if avatar.Valid && avatar.String != "" {
		url := "/api/v1/users/" + c.Author.Username + "/avatar"
		c.Author.AvatarURL = &url
	}
	if deleted.Valid {
		c.DeletedAt = &deleted.String
		c.Content = "[deleted]"
	}
	if archivedAt.Valid {
		c.ArchivedAt = &archivedAt.String
	}
	if archivedBy.Valid {
		c.ArchivedBy = &archivedBy.String
	}
	c.Attachments = []Attachment{}
	c.Reactions = []Reaction{}
	c.Mentions = []MentionRef{}
	c.Artifacts = []ArtifactRef{}
	c.Collections = []CollectionRef{}
	return &c, nil
}

// ListComments returns the active comment tree for a post.
func (s *Store) ListComments(ctx context.Context, postID, viewerID string) ([]Comment, error) {
	return s.listComments(ctx, postID, viewerID, false)
}

func (s *Store) listComments(ctx context.Context, postID, viewerID string, includeArchived bool) ([]Comment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.id,c.post_id,c.parent_id,c.author_id,
		u.username,u.display_name,CASE WHEN u.is_email_guest = 1 THEN 'guest' ELSE u.user_type END,
		CASE WHEN u.is_email_guest = 1 THEN u.email ELSE '' END,u.avatar_path,c.content,c.created_at,c.updated_at,c.deleted_at,
		c.archived_at,c.archived_by
		FROM comments c JOIN users u ON u.id = c.author_id
		WHERE c.post_id = ? ORDER BY c.created_at ASC, c.id ASC`, postID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	all := []*Comment{}
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return nil, err
		}
		all = append(all, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.hydrateComments(ctx, all, viewerID); err != nil {
		return nil, err
	}
	return nestComments(all, includeArchived), nil
}

func nestComments(all []*Comment, includeArchived bool) []Comment {
	byID := make(map[string]*Comment, len(all))
	for _, c := range all {
		byID[c.ID] = c
	}
	children := make(map[string][]*Comment, len(all))
	roots := make([]*Comment, 0, len(all))
	for _, c := range all {
		if c.ParentID == nil {
			roots = append(roots, c)
			continue
		}
		parent, ok := byID[*c.ParentID]
		if !ok || parent == c {
			// Orphaned or self-referencing rows stay visible at the root.
			roots = append(roots, c)
			continue
		}
		children[parent.ID] = append(children[parent.ID], c)
	}

	var build func(*Comment) Comment
	build = func(c *Comment) Comment {
		out := *c
		out.Replies = nil
		for _, child := range children[c.ID] {
			if !includeArchived && child.ArchivedAt != nil {
				continue
			}
			out.Replies = append(out.Replies, build(child))
		}
		return out
	}
	out := make([]Comment, 0, len(roots))
	for _, c := range roots {
		if !includeArchived && c.ArchivedAt != nil {
			continue
		}
		out = append(out, build(c))
	}
	return out
}

// SetCommentArchived hides/restores a comment and its replies.
func (s *Store) SetCommentArchived(ctx context.Context, commentID, actorID string, isAdmin, archived bool) (*Comment, error) {
	var authorID string
	var deleted sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT author_id,deleted_at FROM comments WHERE id = ?`, commentID).
		Scan(&authorID, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if deleted.Valid {
		return nil, ErrNotFound
	}
	if authorID != actorID && !isAdmin {
		return nil, ErrForbidden
	}
	var archivedAt, archivedBy any
	if archived {
		archivedAt = Now()
		archivedBy = actorID
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE comments SET archived_at = ?, archived_by = ?,
		updated_at = ? WHERE id = ?`, archivedAt, archivedBy, Now(), commentID); err != nil {
		return nil, err
	}
	return s.GetComment(ctx, commentID, actorID)
}

// GetThread returns a post and its active comments in one call.
func (s *Store) GetThread(ctx context.Context, postID, viewerID string) (*Thread, error) {
	return s.GetThreadArchived(ctx, postID, viewerID, false)
}

// GetThreadArchived can include archived comments for admins.
func (s *Store) GetThreadArchived(ctx context.Context, postID, viewerID string, includeArchived bool) (*Thread, error) {
	p, err := s.GetPost(ctx, postID, viewerID)
	if err != nil {
		return nil, err
	}
	comments, err := s.listComments(ctx, postID, viewerID, includeArchived)
	if err != nil {
		return nil, err
	}
	watching, err := s.IsWatching(ctx, postID, viewerID)
	if err != nil {
		return nil, err
	}
	return &Thread{Post: *p, Comments: comments, Watching: watching}, nil
}

// UpdateComment edits a comment; author or instance admin only.
func (s *Store) UpdateComment(ctx context.Context, id, editorID, content string, isAdmin bool) (*Comment, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, invalid("content is required")
	}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var authorID string
		var deleted sql.NullString
		var spaceID string
		err := tx.QueryRowContext(ctx, `SELECT c.author_id,c.deleted_at,p.space_id
			FROM comments c JOIN posts p ON p.id = c.post_id WHERE c.id = ?`, id).
			Scan(&authorID, &deleted, &spaceID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if deleted.Valid {
			return ErrNotFound
		}
		if authorID != editorID && !isAdmin {
			return ErrForbidden
		}
		now := Now()
		if _, err := tx.ExecContext(ctx, `UPDATE comments SET content = ?, updated_at = ?, edited_at = ?
			WHERE id = ?`, content, now, now, id); err != nil {
			return err
		}
		if err := syncArtifactLinksTx(ctx, tx, "comment", id, spaceID, content); err != nil {
			return err
		}
		return syncCollectionLinksTx(ctx, tx, "comment", id, spaceID, content)
	})
	if err != nil {
		return nil, err
	}
	return s.GetComment(ctx, id, editorID)
}

// DeleteComment soft-deletes a comment.
func (s *Store) DeleteComment(ctx context.Context, id, actorID string, isAdmin bool) error {
	var authorID string
	var deleted sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT author_id,deleted_at FROM comments WHERE id = ?`, id).
		Scan(&authorID, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if deleted.Valid {
		return nil
	}
	if authorID != actorID && !isAdmin {
		return ErrForbidden
	}
	_, err = s.db.ExecContext(ctx, `UPDATE comments SET deleted_at = ?, updated_at = ? WHERE id = ?`,
		Now(), Now(), id)
	if err != nil {
		return err
	}
	_ = s.CancelQueuedMailForComment(ctx, id)
	_ = s.CancelRunsForComment(ctx, id)
	return nil
}

func (s *Store) hydrateComments(ctx context.Context, comments []*Comment, viewerID string) error {
	if len(comments) == 0 {
		return nil
	}
	ids := make([]string, 0, len(comments))
	deleted := map[string]bool{}
	for _, c := range comments {
		ids = append(ids, c.ID)
		if c.DeletedAt != nil {
			deleted[c.ID] = true
		}
	}
	ph := placeholders(len(ids))
	args := stringsToAny(ids)

	atts, err := s.queryAttachments(ctx, `comment_id IN (`+ph+`)`, args)
	if err != nil {
		return err
	}
	reacts, err := s.queryCommentReactions(ctx, ph, ids, viewerID)
	if err != nil {
		return err
	}
	mens, err := s.queryCommentMentions(ctx, ph, args)
	if err != nil {
		return err
	}
	cards, err := s.queryMailCards(ctx, "comment_id", ph, args)
	if err != nil {
		return err
	}
	arts, err := s.queryArtifactRefs(ctx, "comment", ph, args)
	if err != nil {
		return err
	}
	colls, err := s.queryCollectionRefs(ctx, "comment", ph, args)
	if err != nil {
		return err
	}
	for _, c := range comments {
		if v, ok := atts[c.ID]; ok {
			c.Attachments = v
		}
		if v, ok := reacts[c.ID]; ok {
			c.Reactions = v
		}
		if v, ok := mens[c.ID]; ok {
			c.Mentions = v
		}
		if v, ok := cards[c.ID]; ok {
			c.EmailCard = v
		}
		if v, ok := arts[c.ID]; ok {
			c.Artifacts = v
		}
		if v, ok := colls[c.ID]; ok {
			c.Collections = v
		}
		if deleted[c.ID] {
			c.Attachments = []Attachment{}
			c.Reactions = []Reaction{}
			c.Artifacts = []ArtifactRef{}
			c.Collections = []CollectionRef{}
		}
	}
	return nil
}

func (s *Store) queryCommentReactions(ctx context.Context, ph string, ids []string, viewerID string) (map[string][]Reaction, error) {
	args := append([]any{viewerID, viewerID}, stringsToAny(ids)...)
	rows, err := s.db.QueryContext(ctx, `SELECT comment_id,emoji,COUNT(*),
		SUM(CASE WHEN user_id = ? THEN 1 ELSE 0 END),
		MIN(CASE WHEN user_id = ? THEN id END)
		FROM reactions WHERE comment_id IN (`+ph+`) GROUP BY comment_id,emoji
		ORDER BY MIN(created_at)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Reaction{}
	for rows.Next() {
		var id string
		var r Reaction
		var mine int
		var rid sql.NullString
		if err := rows.Scan(&id, &r.Emoji, &r.Count, &mine, &rid); err != nil {
			return nil, err
		}
		r.Reacted = mine > 0
		if rid.Valid {
			r.ID = rid.String
		}
		out[id] = append(out[id], r)
	}
	return out, rows.Err()
}

func (s *Store) queryCommentMentions(ctx context.Context, ph string, args []any) (map[string][]MentionRef, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.comment_id,u.id,u.username FROM mentions m
		JOIN users u ON u.id = m.mentioned_user_id
		WHERE m.comment_id IN (`+ph+`) ORDER BY m.created_at`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]MentionRef{}
	for rows.Next() {
		var id string
		var m MentionRef
		if err := rows.Scan(&id, &m.UserID, &m.Username); err != nil {
			return nil, err
		}
		out[id] = append(out[id], m)
	}
	return out, rows.Err()
}

// Reactions ----------------------------------------------------------------

// AddPostReaction adds an idempotent reaction and returns its summary.
func (s *Store) AddPostReaction(ctx context.Context, postID, userID, emoji string) (*Reaction, error) {
	if err := validateEmoji(emoji); err != nil {
		return nil, err
	}
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM posts WHERE id = ? AND deleted_at IS NULL`,
		postID).Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		return nil, ErrNotFound
	}
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO reactions
		(id,post_id,user_id,emoji,created_at) VALUES (?,?,?,?,?)`,
		NewID(), postID, userID, emoji, Now()); err != nil {
		return nil, err
	}
	return s.postReactionSummary(ctx, postID, userID, emoji)
}

// AddCommentReaction adds an idempotent reaction on a comment.
func (s *Store) AddCommentReaction(ctx context.Context, commentID, userID, emoji string) (*Reaction, error) {
	if err := validateEmoji(emoji); err != nil {
		return nil, err
	}
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM comments WHERE id = ? AND deleted_at IS NULL`,
		commentID).Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		return nil, ErrNotFound
	}
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO reactions
		(id,comment_id,user_id,emoji,created_at) VALUES (?,?,?,?,?)`,
		NewID(), commentID, userID, emoji, Now()); err != nil {
		return nil, err
	}
	return s.commentReactionSummary(ctx, commentID, userID, emoji)
}

// DeleteReaction removes a reaction owned by the caller.
func (s *Store) DeleteReaction(ctx context.Context, reactionID, userID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM reactions WHERE id = ? AND user_id = ?`,
		reactionID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) postReactionSummary(ctx context.Context, postID, viewerID, emoji string) (*Reaction, error) {
	var r Reaction
	var mine int
	var rid sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*),
		SUM(CASE WHEN user_id = ? THEN 1 ELSE 0 END),
		MIN(CASE WHEN user_id = ? THEN id END)
		FROM reactions WHERE post_id = ? AND emoji = ?`, viewerID, viewerID, postID, emoji).
		Scan(&r.Count, &mine, &rid)
	if err != nil {
		return nil, err
	}
	r.Emoji = emoji
	r.Reacted = mine > 0
	if rid.Valid {
		r.ID = rid.String
	}
	return &r, nil
}

func (s *Store) commentReactionSummary(ctx context.Context, commentID, viewerID, emoji string) (*Reaction, error) {
	var r Reaction
	var mine int
	var rid sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*),
		SUM(CASE WHEN user_id = ? THEN 1 ELSE 0 END),
		MIN(CASE WHEN user_id = ? THEN id END)
		FROM reactions WHERE comment_id = ? AND emoji = ?`, viewerID, viewerID, commentID, emoji).
		Scan(&r.Count, &mine, &rid)
	if err != nil {
		return nil, err
	}
	r.Emoji = emoji
	r.Reacted = mine > 0
	if rid.Valid {
		r.ID = rid.String
	}
	return &r, nil
}

func validateEmoji(emoji string) error {
	emoji = strings.TrimSpace(emoji)
	if emoji == "" || len(emoji) > 32 {
		return invalid("emoji must be 1..32 bytes")
	}
	if strings.ContainsAny(emoji, "\n\r\t") {
		return invalid("invalid emoji")
	}
	return nil
}
