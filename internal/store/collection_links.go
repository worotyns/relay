package store

import (
	"context"
	"database/sql"
	"errors"

	collectionrefs "github.com/worotyns/relay/internal/collections"
)

// queryCollectionRefs hydrates referenced collection metadata for posts and
// comments.
func (s *Store) queryCollectionRefs(ctx context.Context, sourceType, ph string, args []any) (map[string][]CollectionRef, error) {
	queryArgs := append([]any{sourceType}, args...)
	rows, err := s.db.QueryContext(ctx, `SELECT l.source_id,c.id,c.slug,c.name,sp.slug,
		(SELECT COUNT(*) FROM collection_items ci
		 WHERE ci.collection_id = c.id AND ci.deleted_at IS NULL)
		FROM collection_links l
		JOIN collections c ON c.id = l.collection_id
		JOIN spaces sp ON sp.id = c.space_id
		WHERE l.source_type = ? AND l.source_id IN (`+ph+`)
		ORDER BY c.name`, queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]CollectionRef{}
	for rows.Next() {
		var sourceID string
		var ref CollectionRef
		if err := rows.Scan(&sourceID, &ref.ID, &ref.Slug, &ref.Name, &ref.SpaceSlug,
			&ref.ItemCount); err != nil {
			return nil, err
		}
		out[sourceID] = append(out[sourceID], ref)
	}
	return out, rows.Err()
}

// syncCollectionLinksTx replaces the collection references for one source.
// Refs resolve against the source Space, or an explicitly named readable Space.
func syncCollectionLinksTx(ctx context.Context, tx *sql.Tx, sourceType, sourceID, spaceID, content string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM collection_links
		WHERE source_type = ? AND source_id = ?`, sourceType, sourceID); err != nil {
		return err
	}
	refs := collectionrefs.Extract(content)
	if len(refs) == 0 {
		return nil
	}
	now := Now()
	for _, ref := range refs {
		targetSpace := spaceID
		if ref.SpaceSlug != "" {
			err := tx.QueryRowContext(ctx, `SELECT id FROM spaces WHERE slug = ?`,
				ref.SpaceSlug).Scan(&targetSpace)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
		}
		var collectionID string
		err := tx.QueryRowContext(ctx, `SELECT id FROM collections
			WHERE space_id = ? AND slug = ?`, targetSpace, ref.Slug).Scan(&collectionID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO collection_links
			(source_type,source_id,collection_id,created_at) VALUES (?,?,?,?)`,
			sourceType, sourceID, collectionID, now); err != nil {
			return err
		}
	}
	return nil
}
