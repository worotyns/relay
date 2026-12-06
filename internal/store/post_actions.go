package store

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
)

var taskLineRe = regexp.MustCompile(`^(\s*[-*+] \[)([ xX])(\].*)$`)

// ListPinnedPosts returns the pinned posts of a Space, newest pin first.
func (s *Store) ListPinnedPosts(ctx context.Context, spaceID, viewerID string) ([]Post, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id,p.space_id,s.slug,s.name,p.author_id,
		u.username,u.display_name,CASE WHEN u.is_email_guest = 1 THEN 'guest' ELSE u.user_type END,
		CASE WHEN u.is_email_guest = 1 THEN u.email ELSE '' END,u.avatar_path,p.content,p.created_at,p.updated_at,
		p.deleted_at,p.reply_to_post_id,p.pinned_at,p.pinned_by,p.archived_at,p.archived_by,
		(SELECT COUNT(*) FROM comments c WHERE c.post_id = p.id AND c.deleted_at IS NULL)
		FROM posts p JOIN spaces s ON s.id = p.space_id JOIN users u ON u.id = p.author_id
		WHERE p.space_id = ? AND p.pinned_at IS NOT NULL AND p.deleted_at IS NULL
		AND p.archived_at IS NULL
		ORDER BY p.pinned_at DESC, p.id DESC LIMIT 12`, spaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	posts := []Post{}
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, err
		}
		posts = append(posts, *p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	ptrs := make([]*Post, len(posts))
	for i := range posts {
		ptrs[i] = &posts[i]
	}
	if err := s.hydratePosts(ctx, ptrs, viewerID); err != nil {
		return nil, err
	}
	return posts, nil
}

// SetPostPinned pins or unpins a post.
func (s *Store) SetPostPinned(ctx context.Context, postID, actorID string, pinned bool) (*Post, error) {
	var pinnedAt, pinnedBy any
	if pinned {
		pinnedAt = Now()
		pinnedBy = actorID
	}
	res, err := s.db.ExecContext(ctx, `UPDATE posts SET pinned_at = ?, pinned_by = ?
		WHERE id = ? AND deleted_at IS NULL`, pinnedAt, pinnedBy, postID)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}
	return s.GetPost(ctx, postID, actorID)
}

// SetPostArchived hides or restores a post without deleting its thread.
func (s *Store) SetPostArchived(ctx context.Context, postID, actorID string, archived bool) (*Post, error) {
	var archivedAt, archivedBy any
	if archived {
		archivedAt = Now()
		archivedBy = actorID
	}
	res, err := s.db.ExecContext(ctx, `UPDATE posts SET archived_at = ?, archived_by = ?
		WHERE id = ? AND deleted_at IS NULL`, archivedAt, archivedBy, postID)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}
	return s.GetPost(ctx, postID, actorID)
}

// TogglePostTask flips the Nth GitHub-style task item in a post.
// Only the author, a Space admin or an instance admin may change it.
func (s *Store) TogglePostTask(ctx context.Context, postID, actorID string, isAdmin bool, index int) (*Post, error) {
	var content, authorID string
	var deleted sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT content,author_id,deleted_at FROM posts WHERE id = ?`,
		postID).Scan(&content, &authorID, &deleted)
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
	next, err := toggleTaskContent(content, index)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE posts SET content = ?, updated_at = ? WHERE id = ?`,
		next, Now(), postID); err != nil {
		return nil, err
	}
	return s.GetPost(ctx, postID, actorID)
}

// ToggleCommentTask flips the Nth GitHub-style task item in a comment.
func (s *Store) ToggleCommentTask(ctx context.Context, commentID, actorID string, isAdmin bool, index int) (*Comment, error) {
	var content, authorID string
	var deleted sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT content,author_id,deleted_at FROM comments WHERE id = ?`,
		commentID).Scan(&content, &authorID, &deleted)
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
	next, err := toggleTaskContent(content, index)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE comments SET content = ?, updated_at = ? WHERE id = ?`,
		next, Now(), commentID); err != nil {
		return nil, err
	}
	return s.GetComment(ctx, commentID, actorID)
}

func toggleTaskContent(content string, index int) (string, error) {
	lines := strings.Split(content, "\n")
	seen := 0
	toggled := false
	for i, line := range lines {
		m := taskLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if seen == index {
			mark := "x"
			if strings.TrimSpace(m[2]) != "" {
				mark = " "
			}
			lines[i] = m[1] + mark + m[3]
			toggled = true
			break
		}
		seen++
	}
	if !toggled {
		return "", invalid("task item %d not found", index)
	}
	return strings.Join(lines, "\n"), nil
}

// WatchPost subscribes a user to replies on a thread.
func (s *Store) WatchPost(ctx context.Context, postID, userID string) error {
	var exists int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM posts WHERE id = ? AND deleted_at IS NULL`,
		postID).Scan(&exists)
	if err != nil {
		return err
	}
	if exists == 0 {
		return ErrNotFound
	}
	_, err = s.db.ExecContext(ctx, `INSERT OR IGNORE INTO post_watches
		(post_id,user_id,created_at) VALUES (?,?,?)`, postID, userID, Now())
	return err
}

// UnwatchPost removes a thread subscription.
func (s *Store) UnwatchPost(ctx context.Context, postID, userID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM post_watches WHERE post_id = ? AND user_id = ?`,
		postID, userID)
	return err
}

// IsWatching reports whether the user watches the thread.
func (s *Store) IsWatching(ctx context.Context, postID, userID string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM post_watches
		WHERE post_id = ? AND user_id = ?`, postID, userID).Scan(&n)
	return n > 0, err
}

// PostWatcherIDs returns the user ids watching a thread.
func (s *Store) PostWatcherIDs(ctx context.Context, postID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT user_id FROM post_watches
		WHERE post_id = ? ORDER BY created_at`, postID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
