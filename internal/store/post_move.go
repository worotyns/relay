package store

import (
	"context"
	"database/sql"
	"errors"
)

// MovePost changes a top-level post's Space. Permission checks happen in the
// HTTP layer; this method enforces the data invariants that must hold in every
// caller: the post exists and is active, the target Space exists and is active,
// and the post has no encrypted secrets whose recipients were chosen for the
// source Space. isInstanceAdmin is part of the caller contract; the HTTP layer
// owns the role checks because they depend on Space membership.
func (s *Store) MovePost(ctx context.Context, postID, actorID string, targetSpaceID string, isInstanceAdmin bool) (*Post, error) {
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var sourceSpaceID string
		var deleted, archived, replyTo sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT space_id,deleted_at,archived_at,reply_to_post_id
			FROM posts WHERE id = ?`, postID).
			Scan(&sourceSpaceID, &deleted, &archived, &replyTo)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if deleted.Valid {
			return ErrNotFound
		}
		if archived.Valid {
			return invalid("archived posts must be restored before they can be moved")
		}
		if replyTo.Valid {
			return invalid("only top-level posts can be moved")
		}
		if sourceSpaceID == targetSpaceID {
			return invalid("the post is already in that Space")
		}

		var sourceArchived, targetArchived sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT archived_at FROM spaces WHERE id = ?`,
			sourceSpaceID).Scan(&sourceArchived); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if sourceArchived.Valid {
			return invalid("the source Space is archived")
		}
		if err := tx.QueryRowContext(ctx, `SELECT archived_at FROM spaces WHERE id = ?`,
			targetSpaceID).Scan(&targetArchived); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if targetArchived.Valid {
			return invalid("the target Space is archived")
		}

		var secrets int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM post_secrets WHERE post_id = ?`,
			postID).Scan(&secrets); err != nil {
			return err
		}
		if secrets > 0 {
			return invalid("posts with encrypted secrets cannot be moved; delete the secrets first")
		}

		rows, err := tx.QueryContext(ctx, `SELECT t.slug,t.name FROM post_tags pt
			JOIN tags t ON t.id = pt.tag_id WHERE pt.post_id = ? ORDER BY t.slug`, postID)
		if err != nil {
			return err
		}
		type postTag struct{ slug, name string }
		var tags []postTag
		for rows.Next() {
			var t postTag
			if err := rows.Scan(&t.slug, &t.name); err != nil {
				rows.Close()
				return err
			}
			tags = append(tags, t)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM post_tags WHERE post_id = ?`, postID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE posts
			SET space_id = ?, pinned_at = NULL, pinned_by = NULL, updated_at = ?
			WHERE id = ?`, targetSpaceID, Now(), postID); err != nil {
			return err
		}
		for _, t := range tags {
			if _, err := tx.ExecContext(ctx, `INSERT INTO tags (id,space_id,slug,name)
				VALUES (?,?,?,?)
				ON CONFLICT(space_id,slug) DO UPDATE SET name = excluded.name`,
				NewID(), targetSpaceID, t.slug, t.name); err != nil {
				return err
			}
			var tagID string
			if err := tx.QueryRowContext(ctx, `SELECT id FROM tags WHERE space_id = ? AND slug = ?`,
				targetSpaceID, t.slug).Scan(&tagID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO post_tags (post_id,tag_id)
				VALUES (?,?)`, postID, tagID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.GetPost(ctx, postID, actorID)
}
