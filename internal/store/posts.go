package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/worotyns/relay/internal/mentions"
)

// CreatePostInput describes a new post.
type CreatePostInput struct {
	SpaceID        string
	AuthorID       string
	Content        string
	AttachmentIDs  []string
	TagSlugs       []string
	IdempotencyKey string
	ReplyToPostID  *string
	AgentDepth     int
	MaxAgentDepth  int
}

// CreatePost inserts a post, attaches tags/media, resolves mentions and enqueues
// agent runs in one transaction.
func (s *Store) CreatePost(ctx context.Context, in CreatePostInput) (*Post, error) {
	in.Content = strings.TrimSpace(in.Content)
	if in.Content == "" && len(in.AttachmentIDs) == 0 {
		return nil, invalid("content or an attachment is required")
	}
	if len(in.Content) > 20000 {
		return nil, invalid("content exceeds 20000 characters")
	}
	if len(in.AttachmentIDs) > 10 {
		return nil, invalid("at most 10 attachments are allowed")
	}
	if len(in.TagSlugs) > 10 {
		return nil, invalid("at most 10 tags are allowed")
	}

	if in.IdempotencyKey != "" {
		if existing, err := s.postByIdempotency(ctx, in.AuthorID, in.IdempotencyKey); err == nil {
			return existing, nil
		} else if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	}

	postID := NewID()
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var archived sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT archived_at FROM spaces WHERE id = ?`,
			in.SpaceID).Scan(&archived); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if archived.Valid {
			return ErrForbidden
		}
		now := Now()
		_, err := tx.ExecContext(ctx, `INSERT INTO posts
			(id,space_id,author_id,content,idempotency_key,reply_to_post_id,created_at,updated_at)
			VALUES (?,?,?,?,?,?,?,?)`,
			postID, in.SpaceID, in.AuthorID, in.Content, nullString(in.IdempotencyKey),
			in.ReplyToPostID, now, now)
		if err != nil {
			if isUnique(err) {
				return ErrConflict
			}
			return err
		}
		if err := attachTagsTx(ctx, tx, in.SpaceID, postID, in.TagSlugs); err != nil {
			return err
		}
		if err := attachMediaTx(ctx, tx, "post_id", postID, in.AuthorID, in.AttachmentIDs); err != nil {
			return err
		}
		if _, err := resolveMentionsTx(ctx, tx, in.Content, in.AuthorID, &postID, nil,
			in.SpaceID, in.AgentDepth, in.MaxAgentDepth, ""); err != nil {
			return err
		}
		if err := syncArtifactLinksTx(ctx, tx, "post", postID, in.SpaceID, in.Content); err != nil {
			return err
		}
		return syncCollectionLinksTx(ctx, tx, "post", postID, in.SpaceID, in.Content)
	})
	if err != nil {
		return nil, err
	}
	return s.GetPost(ctx, postID, in.AuthorID)
}

func (s *Store) postByIdempotency(ctx context.Context, authorID, key string) (*Post, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM posts WHERE author_id = ? AND idempotency_key = ?`,
		authorID, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.GetPost(ctx, id, authorID)
}

// GetPost returns a post with hydrated tags, media, reactions, mentions and run.
func (s *Store) GetPost(ctx context.Context, id, viewerID string) (*Post, error) {
	row := s.db.QueryRowContext(ctx, `SELECT p.id,p.space_id,s.slug,s.name,p.author_id,
		u.username,u.display_name,CASE WHEN u.is_email_guest = 1 THEN 'guest' ELSE u.user_type END,
		CASE WHEN u.is_email_guest = 1 THEN u.email ELSE '' END,u.avatar_path,p.content,p.created_at,p.updated_at,
		p.deleted_at,p.reply_to_post_id,p.pinned_at,p.pinned_by,p.archived_at,p.archived_by,
		(SELECT COUNT(*) FROM comments c WHERE c.post_id = p.id AND c.deleted_at IS NULL)
		FROM posts p JOIN spaces s ON s.id = p.space_id JOIN users u ON u.id = p.author_id
		WHERE p.id = ?`, id)
	p, err := scanPost(row)
	if err != nil {
		return nil, err
	}
	if err := s.hydratePosts(ctx, []*Post{p}, viewerID); err != nil {
		return nil, err
	}
	return p, nil
}

func scanPost(row chainScanner) (*Post, error) {
	var p Post
	var avatar, deleted, replyTo, pinnedAt, pinnedBy, archivedAt, archivedBy sql.NullString
	err := row.Scan(&p.ID, &p.Space.ID, &p.Space.Slug, &p.Space.Name, &p.Author.ID,
		&p.Author.Username, &p.Author.DisplayName, &p.Author.UserType, &p.Author.Email, &avatar,
		&p.Content, &p.CreatedAt, &p.UpdatedAt, &deleted, &replyTo, &pinnedAt, &pinnedBy,
		&archivedAt, &archivedBy, &p.CommentCount)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if avatar.Valid && avatar.String != "" {
		url := "/api/v1/users/" + p.Author.Username + "/avatar"
		p.Author.AvatarURL = &url
	}
	if deleted.Valid {
		p.DeletedAt = &deleted.String
		p.Content = "[deleted]"
	}
	if replyTo.Valid {
		p.ReplyToPostID = &replyTo.String
	}
	if pinnedAt.Valid {
		p.PinnedAt = &pinnedAt.String
	}
	if pinnedBy.Valid {
		p.PinnedBy = &pinnedBy.String
	}
	if archivedAt.Valid {
		p.ArchivedAt = &archivedAt.String
	}
	if archivedBy.Valid {
		p.ArchivedBy = &archivedBy.String
	}
	p.Tags = []Tag{}
	p.Attachments = []Attachment{}
	p.Secrets = []PostSecret{}
	p.Reactions = []Reaction{}
	p.Mentions = []MentionRef{}
	p.Artifacts = []ArtifactRef{}
	p.Collections = []CollectionRef{}
	return &p, nil
}

// ListPosts returns a page of the timeline. spaceID nil means All Activity.
func (s *Store) ListPosts(ctx context.Context, viewerID string, spaceID *string, tag string, limit int, cursor *Cursor, archived bool) ([]Post, *Cursor, error) {
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	args := []any{}
	where := []string{"p.deleted_at IS NULL"}
	if archived {
		where = append(where, "p.archived_at IS NOT NULL")
	} else {
		where = append(where, "p.archived_at IS NULL")
	}
	if spaceID != nil {
		where = append(where, "p.space_id = ?")
		args = append(args, *spaceID)
	}
	if tag != "" {
		where = append(where, `EXISTS (SELECT 1 FROM post_tags pt JOIN tags t ON t.id = pt.tag_id
			WHERE pt.post_id = p.id AND t.slug = ? AND t.space_id = p.space_id)`)
		args = append(args, normalizeTag(tag))
	}
	if cursor != nil {
		where = append(where, "(p.created_at < ? OR (p.created_at = ? AND p.id < ?))")
		args = append(args, cursor.CreatedAt, cursor.CreatedAt, cursor.ID)
	}
	args = append(args, limit+1)

	q := `SELECT p.id,p.space_id,s.slug,s.name,p.author_id,u.username,u.display_name,
		CASE WHEN u.is_email_guest = 1 THEN 'guest' ELSE u.user_type END,
		CASE WHEN u.is_email_guest = 1 THEN u.email ELSE '' END,u.avatar_path,p.content,p.created_at,p.updated_at,p.deleted_at,
		p.reply_to_post_id,p.pinned_at,p.pinned_by,p.archived_at,p.archived_by,
		(SELECT COUNT(*) FROM comments c WHERE c.post_id = p.id AND c.deleted_at IS NULL)
		FROM posts p JOIN spaces s ON s.id = p.space_id JOIN users u ON u.id = p.author_id
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY p.created_at DESC, p.id DESC LIMIT ?`

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	posts := []Post{}
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, nil, err
		}
		posts = append(posts, *p)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	var next *Cursor
	if len(posts) > limit {
		posts = posts[:limit]
		last := posts[limit-1]
		next = &Cursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	ptrs := make([]*Post, len(posts))
	for i := range posts {
		ptrs[i] = &posts[i]
	}
	if err := s.hydratePosts(ctx, ptrs, viewerID); err != nil {
		return nil, nil, err
	}
	return posts, next, nil
}

// UpdatePost edits content; author or instance admin only.
func (s *Store) UpdatePost(ctx context.Context, id, editorID, content string, isAdmin bool) (*Post, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, invalid("content is required")
	}
	if len(content) > 20000 {
		return nil, invalid("content exceeds 20000 characters")
	}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var authorID, spaceID string
		var deleted sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT author_id,space_id,deleted_at FROM posts WHERE id = ?`, id).
			Scan(&authorID, &spaceID, &deleted)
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
		if _, err := tx.ExecContext(ctx, `UPDATE posts SET content = ?, updated_at = ?, edited_at = ?
			WHERE id = ?`, content, now, now, id); err != nil {
			return err
		}
		if err := syncArtifactLinksTx(ctx, tx, "post", id, spaceID, content); err != nil {
			return err
		}
		return syncCollectionLinksTx(ctx, tx, "post", id, spaceID, content)
	})
	if err != nil {
		return nil, err
	}
	return s.GetPost(ctx, id, editorID)
}

// DeletePost soft-deletes a post.
func (s *Store) DeletePost(ctx context.Context, id, actorID string, isAdmin bool) error {
	var authorID string
	var deleted sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT author_id,deleted_at FROM posts WHERE id = ?`, id).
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
	_, err = s.db.ExecContext(ctx, `UPDATE posts SET deleted_at = ?, updated_at = ? WHERE id = ?`,
		Now(), Now(), id)
	if err != nil {
		return err
	}
	_ = s.CancelQueuedMailForPost(ctx, id)
	_ = s.CancelRunsForPost(ctx, id)
	return nil
}

// Hydration -----------------------------------------------------------------

func (s *Store) hydratePosts(ctx context.Context, posts []*Post, viewerID string) error {
	if len(posts) == 0 {
		return nil
	}
	ids := make([]string, 0, len(posts))
	hasDeleted := map[string]bool{}
	for _, p := range posts {
		ids = append(ids, p.ID)
		if p.DeletedAt != nil {
			hasDeleted[p.ID] = true
		}
	}
	ph := placeholders(len(ids))
	args := stringsToAny(ids)

	tags, err := s.queryPostTags(ctx, ph, args)
	if err != nil {
		return err
	}
	atts, err := s.queryAttachments(ctx, `post_id IN (`+ph+`) AND comment_id IS NULL`, args)
	if err != nil {
		return err
	}
	reacts, err := s.queryPostReactions(ctx, ph, ids, viewerID)
	if err != nil {
		return err
	}
	mens, err := s.queryPostMentions(ctx, ph, args)
	if err != nil {
		return err
	}
	secrets, err := s.queryPostSecrets(ctx, ph, args)
	if err != nil {
		return err
	}
	cards, err := s.queryMailCards(ctx, "post_id", ph, args)
	if err != nil {
		return err
	}
	runs, err := s.queryRunsForPosts(ctx, ph, args)
	if err != nil {
		return err
	}
	arts, err := s.queryArtifactRefs(ctx, "post", ph, args)
	if err != nil {
		return err
	}
	colls, err := s.queryCollectionRefs(ctx, "post", ph, args)
	if err != nil {
		return err
	}

	for _, p := range posts {
		if v, ok := tags[p.ID]; ok {
			p.Tags = v
		}
		if v, ok := atts[p.ID]; ok {
			p.Attachments = v
		}
		if v, ok := reacts[p.ID]; ok {
			p.Reactions = v
		}
		if v, ok := mens[p.ID]; ok {
			p.Mentions = v
		}
		if v, ok := secrets[p.ID]; ok {
			p.Secrets = v
		}
		if v, ok := cards[p.ID]; ok {
			p.EmailCard = v
		}
		if v, ok := runs[p.ID]; ok {
			p.AgentRun = v
		}
		if v, ok := arts[p.ID]; ok {
			p.Artifacts = v
		}
		if v, ok := colls[p.ID]; ok {
			p.Collections = v
		}
		if hasDeleted[p.ID] {
			p.Attachments = []Attachment{}
			p.Secrets = []PostSecret{}
			p.Reactions = []Reaction{}
			p.Artifacts = []ArtifactRef{}
			p.Collections = []CollectionRef{}
		}
	}
	return nil
}

func (s *Store) queryPostTags(ctx context.Context, ph string, args []any) (map[string][]Tag, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT pt.post_id,t.slug,t.name FROM post_tags pt
		JOIN tags t ON t.id = pt.tag_id WHERE pt.post_id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Tag{}
	for rows.Next() {
		var id string
		var t Tag
		if err := rows.Scan(&id, &t.Slug, &t.Name); err != nil {
			return nil, err
		}
		out[id] = append(out[id], t)
	}
	return out, rows.Err()
}

func (s *Store) queryPostReactions(ctx context.Context, ph string, ids []string, viewerID string) (map[string][]Reaction, error) {
	args := append([]any{viewerID, viewerID}, stringsToAny(ids)...)
	rows, err := s.db.QueryContext(ctx, `SELECT post_id,emoji,COUNT(*),
		SUM(CASE WHEN user_id = ? THEN 1 ELSE 0 END),
		MIN(CASE WHEN user_id = ? THEN id END)
		FROM reactions WHERE post_id IN (`+ph+`) GROUP BY post_id,emoji
		ORDER BY MIN(created_at)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Reaction{}
	for rows.Next() {
		var postID string
		var r Reaction
		var mine int
		var rid sql.NullString
		if err := rows.Scan(&postID, &r.Emoji, &r.Count, &mine, &rid); err != nil {
			return nil, err
		}
		r.Reacted = mine > 0
		if rid.Valid {
			r.ID = rid.String
		}
		out[postID] = append(out[postID], r)
	}
	return out, rows.Err()
}

func (s *Store) queryPostMentions(ctx context.Context, ph string, args []any) (map[string][]MentionRef, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.post_id,u.id,u.username FROM mentions m
		JOIN users u ON u.id = m.mentioned_user_id
		WHERE m.post_id IN (`+ph+`) ORDER BY m.created_at`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]MentionRef{}
	for rows.Next() {
		var postID string
		var m MentionRef
		if err := rows.Scan(&postID, &m.UserID, &m.Username); err != nil {
			return nil, err
		}
		out[postID] = append(out[postID], m)
	}
	return out, rows.Err()
}

func (s *Store) queryRunsForPosts(ctx context.Context, ph string, args []any) (map[string]*AgentRunRef, error) {
	all := append(append([]any{}, args...), args...)
	rows, err := s.db.QueryContext(ctx, `SELECT id,status,input_tokens,output_tokens,cost_usd,
		started_at,finished_at,error_message,result_post_id,trigger_post_id
		FROM agent_runs WHERE result_post_id IN (`+ph+`) OR trigger_post_id IN (`+ph+`)
		ORDER BY created_at DESC`, all...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*AgentRunRef{}
	for rows.Next() {
		var r AgentRunRef
		var started, finished, errMsg, result, trigger sql.NullString
		if err := rows.Scan(&r.ID, &r.Status, &r.InputTokens, &r.OutputTokens, &r.CostUSD,
			&started, &finished, &errMsg, &result, &trigger); err != nil {
			return nil, err
		}
		if started.Valid && finished.Valid {
			if st, e1 := time.Parse(time.RFC3339Nano, started.String); e1 == nil {
				if fi, e2 := time.Parse(time.RFC3339Nano, finished.String); e2 == nil {
					r.DurationMS = fi.Sub(st).Milliseconds()
				}
			}
		}
		if errMsg.Valid {
			r.ErrorMessage = &errMsg.String
		}
		key := ""
		if result.Valid && result.String != "" {
			key = result.String
		} else if trigger.Valid {
			key = trigger.String
		}
		if key != "" {
			if _, exists := out[key]; !exists {
				cp := r
				out[key] = &cp
			}
		}
	}
	return out, rows.Err()
}

// Helpers -------------------------------------------------------------------

func attachTagsTx(ctx context.Context, tx *sql.Tx, spaceID, postID string, slugs []string) error {
	for _, raw := range slugs {
		slug := normalizeTag(raw)
		if slug == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO tags (id,space_id,slug,name)
			VALUES (?,?,?,?) ON CONFLICT(space_id,slug) DO NOTHING`,
			NewID(), spaceID, slug, slug); err != nil {
			return err
		}
		var tagID string
		if err := tx.QueryRowContext(ctx, `SELECT id FROM tags WHERE space_id = ? AND slug = ?`,
			spaceID, slug).Scan(&tagID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO post_tags (post_id,tag_id)
			VALUES (?,?)`, postID, tagID); err != nil {
			return err
		}
	}
	return nil
}

func attachMediaTx(ctx context.Context, tx *sql.Tx, column, ownerID, uploaderID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	for _, aid := range ids {
		res, err := tx.ExecContext(ctx, `UPDATE attachments SET `+column+` = ?
			WHERE id = ? AND uploaded_by = ? AND post_id IS NULL AND comment_id IS NULL
			AND vault_note_id IS NULL AND artifact_id IS NULL`, ownerID, aid, uploaderID)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return invalid("attachment %s is not available", aid)
		}
	}
	return nil
}

func resolveMentionsTx(ctx context.Context, tx *sql.Tx, content, actorID string, postID, commentID *string,
	spaceID string, depth, maxDepth int, implicitUserID string) ([]string, error) {
	usernames := mentions.Extract(content)
	if len(usernames) == 0 && implicitUserID == "" {
		return nil, nil
	}
	if maxDepth <= 0 {
		maxDepth = 2
	}
	// Only humans may wake agents. Email guests and agent-authored messages can
	// mention people for context, but must not trigger a run (prompt-injection
	// and mail-loop safety).
	canTriggerAgents := false
	var actorType string
	var actorGuest int
	if err := tx.QueryRowContext(ctx, `SELECT user_type,is_email_guest FROM users WHERE id = ?`,
		actorID).Scan(&actorType, &actorGuest); err == nil {
		canTriggerAgents = actorType == "human" && actorGuest == 0
	}
	ph := placeholders(len(usernames))
	args := stringsToAny(usernames)
	rows, err := tx.QueryContext(ctx, `SELECT id,username,user_type FROM users
		WHERE username IN (`+ph+`) AND status = 'active'`, args...)
	if err != nil {
		return nil, err
	}
	type mu struct{ id, username, userType string }
	var found []mu
	for rows.Next() {
		var m mu
		if err := rows.Scan(&m.id, &m.username, &m.userType); err != nil {
			rows.Close()
			return nil, err
		}
		found = append(found, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// A direct reply to an agent triggers that agent even without an explicit
	// @mention. An explicit agent mention wins, so a reply threading under one
	// agent but addressed to another only wakes the addressed one.
	if canTriggerAgents && implicitUserID != "" && depth == 0 && depth < maxDepth {
		explicitAgent := false
		for _, m := range found {
			if m.userType == "agent" && m.id != actorID {
				explicitAgent = true
				break
			}
		}
		if !explicitAgent {
			var m mu
			err := tx.QueryRowContext(ctx, `SELECT id,username,user_type FROM users
				WHERE id = ? AND status = 'active' AND user_type = 'agent'`, implicitUserID).
				Scan(&m.id, &m.username, &m.userType)
			if err == nil {
				found = append(found, m)
			} else if !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		}
	}

	now := Now()
	mentioned := []string{}
	for _, m := range found {
		if m.id == actorID {
			continue
		}
		var mentionPostID *string
		if commentID == nil {
			mentionPostID = postID
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO mentions
			(id,post_id,comment_id,mentioned_user_id,actor_id,created_at) VALUES (?,?,?,?,?,?)`,
			NewID(), mentionPostID, commentID, m.id, actorID, now); err != nil {
			return nil, err
		}
		mentioned = append(mentioned, m.id)
		// Mentions inside agent-authored content are informational: they must not
		// spawn more runs. Agents delegate explicitly with relay.agents.invoke, so
		// one human mention never fans out to every agent in the Space.
		if !canTriggerAgents || m.userType != "agent" || depth > 0 || depth >= maxDepth {
			continue
		}
		var agentID, model string
		var assigned int
		err := tx.QueryRowContext(ctx, `SELECT a.id,a.model,COALESCE(sa.enabled,-1)
			FROM agents a
			LEFT JOIN space_agents sa ON sa.agent_id = a.id AND sa.space_id = ?
			WHERE a.user_id = ? AND a.enabled = 1`, spaceID, m.id).
			Scan(&agentID, &model, &assigned)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if assigned == 0 {
			// An explicit disable wins; a missing assignment is created on first
			// mention so that inviting an agent is one step, not two.
			continue
		}
		if assigned < 0 {
			if _, err := tx.ExecContext(ctx, `INSERT INTO space_agents
				(space_id,agent_id,enabled,tool_permissions_json,created_at)
				VALUES (?,?,1,'{}',?) ON CONFLICT(space_id,agent_id) DO NOTHING`,
				spaceID, agentID, now); err != nil {
				return nil, err
			}
		}
		runID := NewID()
		if _, err := tx.ExecContext(ctx, `INSERT INTO agent_runs
			(id,agent_id,space_id,trigger_post_id,trigger_comment_id,status,model,depth,created_at)
			VALUES (?,?,?,?,?, 'queued', ?,?,?)`,
			runID, agentID, spaceID, postID, commentID, model, depth, now); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO jobs
			(id,type,payload_json,status,attempts,max_attempts,available_at,created_at)
			VALUES (?,?,?, 'queued',0,3,?,?)`,
			NewID(), "agent.run", fmt.Sprintf(`{"run_id":%q}`, runID), now, now); err != nil {
			return nil, err
		}
	}
	return mentioned, nil
}

func normalizeTag(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(raw, "#")))
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-_")
	if len(out) > 24 {
		out = out[:24]
	}
	return out
}

func placeholders(n int) string {
	if n <= 0 {
		return "''"
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func stringsToAny(in []string) []any {
	out := make([]any, len(in))
	for i, v := range in {
		out[i] = v
	}
	return out
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ListMentionsForUser returns recent mentions for an inbox/tool.
func (s *Store) ListMentionsForUser(ctx context.Context, userID string, limit int) ([]MentionItem, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := s.db.QueryContext(ctx, `SELECT m.id,m.post_id,m.comment_id,p.id,s.id,s.slug,
		u.id,u.username,u.display_name,CASE WHEN u.is_email_guest = 1 THEN 'guest' ELSE u.user_type END,u.avatar_path,p.content,
		COALESCE(c.content,''),m.created_at
		FROM mentions m
		LEFT JOIN comments c ON c.id = m.comment_id
		JOIN posts p ON p.id = COALESCE(m.post_id, c.post_id)
		JOIN spaces s ON s.id = p.space_id
		JOIN users u ON u.id = m.actor_id
		WHERE m.mentioned_user_id = ?
		ORDER BY m.created_at DESC, m.id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MentionItem{}
	for rows.Next() {
		var m MentionItem
		var mentionPost, commentID, commentText, avatar sql.NullString
		if err := rows.Scan(&m.ID, &mentionPost, &commentID, &m.PostID, &m.SpaceID, &m.SpaceSlug,
			&m.Actor.ID, &m.Actor.Username, &m.Actor.DisplayName, &m.Actor.UserType, &avatar,
			&m.PostContent, &commentText, &m.CreatedAt); err != nil {
			return nil, err
		}
		if commentID.Valid {
			m.CommentID = &commentID.String
		}
		if commentText.Valid {
			m.CommentText = commentText.String
		}
		if avatar.Valid && avatar.String != "" {
			url := "/api/v1/users/" + m.Actor.Username + "/avatar"
			m.Actor.AvatarURL = &url
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
