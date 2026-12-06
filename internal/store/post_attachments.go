package store

import (
	"context"
	"database/sql"
	"errors"
)

// AttachToPost attaches already-uploaded media to an existing post.
func (s *Store) AttachToPost(ctx context.Context, postID, uploaderID string, ids []string) (*Post, error) {
	if len(ids) == 0 {
		return nil, invalid("attachment_ids is required")
	}
	if len(ids) > 10 {
		return nil, invalid("at most 10 attachments are allowed")
	}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var deleted sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT deleted_at FROM posts WHERE id = ?`, postID).
			Scan(&deleted); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if deleted.Valid {
			return ErrNotFound
		}
		var existing int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM attachments WHERE post_id = ?`,
			postID).Scan(&existing); err != nil {
			return err
		}
		if existing+len(ids) > 10 {
			return invalid("a post can have at most 10 attachments")
		}
		return attachMediaTx(ctx, tx, "post_id", postID, uploaderID, ids)
	})
	if err != nil {
		return nil, err
	}
	return s.GetPost(ctx, postID, uploaderID)
}
