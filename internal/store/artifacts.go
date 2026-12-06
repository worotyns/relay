package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/worotyns/relay/internal/artifacts"
)

const (
	maxArtifactContent = 250_000
	maxArtifactTitle   = 200
	maxArtifactDesc    = 4000
)

// CreateArtifactInput describes a new artifact and its first revision.
type CreateArtifactInput struct {
	SpaceID     string
	AuthorID    string
	Slug        string
	Title       string
	Description string
	ContentMD   string
}

// UpdateArtifactInput saves a new revision with optimistic concurrency.
type UpdateArtifactInput struct {
	ID           string
	EditorID     string
	Title        string
	Description  string
	ContentMD    string
	BaseRevision int
}

const artifactCols = `a.id,s.id,s.slug,s.name,a.slug,a.title,a.description,
	a.current_revision,u.id,u.username,u.display_name,u.user_type,u.avatar_path,
	a.created_at,a.updated_at,a.archived_at,a.deleted_at`

func scanArtifact(row chainScanner, content *string) (*Artifact, error) {
	var a Artifact
	var avatar, archived, deleted sql.NullString
	dest := []any{&a.ID, &a.Space.ID, &a.Space.Slug, &a.Space.Name, &a.Slug, &a.Title,
		&a.Description, &a.CurrentRevision, &a.CreatedBy.ID, &a.CreatedBy.Username,
		&a.CreatedBy.DisplayName, &a.CreatedBy.UserType, &avatar, &a.CreatedAt,
		&a.UpdatedAt, &archived, &deleted}
	if content != nil {
		dest = append(dest, content)
	}
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if avatar.Valid && avatar.String != "" {
		url := "/api/v1/users/" + a.CreatedBy.Username + "/avatar"
		a.CreatedBy.AvatarURL = &url
	}
	if archived.Valid {
		a.ArchivedAt = &archived.String
	}
	if deleted.Valid {
		a.DeletedAt = &deleted.String
	}
	if content != nil {
		a.ContentMD = *content
	}
	a.Attachments = []Attachment{}
	return &a, nil
}

// CreateArtifact inserts an artifact and its first revision.
func (s *Store) CreateArtifact(ctx context.Context, in CreateArtifactInput) (*Artifact, error) {
	slug := artifacts.NormalizeSlug(in.Slug)
	if !artifacts.ValidSlug(slug) {
		return nil, invalid("slug must start with a letter and use 1-80 characters: a-z, 0-9, _ or -")
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Description = strings.TrimSpace(in.Description)
	if in.Title == "" {
		return nil, invalid("title is required")
	}
	if len(in.Title) > maxArtifactTitle {
		return nil, invalid("title is too long")
	}
	if len(in.Description) > maxArtifactDesc {
		return nil, invalid("description is too long")
	}
	if len(in.ContentMD) > maxArtifactContent {
		return nil, invalid("content exceeds the artifact size limit")
	}

	id := NewID()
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
		if _, err := tx.ExecContext(ctx, `INSERT INTO artifacts
			(id,space_id,slug,title,description,current_revision,created_by,created_at,updated_at)
			VALUES (?,?,?,?,?,1,?,?,?)`,
			id, in.SpaceID, slug, in.Title, in.Description, in.AuthorID, now, now); err != nil {
			if isUnique(err) {
				return ErrConflict
			}
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO artifact_revisions
			(id,artifact_id,revision,content_md,created_by,created_at) VALUES (?,?,1,?,?,?)`,
			NewID(), id, in.ContentMD, in.AuthorID, now); err != nil {
			return err
		}
		return syncArtifactLinksTx(ctx, tx, "artifact", id, in.SpaceID, in.ContentMD)
	})
	if err != nil {
		return nil, err
	}
	return s.GetArtifact(ctx, id)
}

// GetArtifact returns a live artifact with its current Markdown and attachments.
func (s *Store) GetArtifact(ctx context.Context, id string) (*Artifact, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+artifactCols+`,r.content_md
		FROM artifacts a JOIN spaces s ON s.id = a.space_id
		JOIN users u ON u.id = a.created_by
		JOIN artifact_revisions r ON r.artifact_id = a.id AND r.revision = a.current_revision
		WHERE a.id = ? AND a.deleted_at IS NULL`, id)
	var content string
	a, err := scanArtifact(row, &content)
	if err != nil {
		return nil, err
	}
	atts, err := s.queryAttachments(ctx, `artifact_id = ?`, []any{a.ID})
	if err != nil {
		return nil, err
	}
	if v, ok := atts[a.ID]; ok {
		a.Attachments = v
	}
	return a, nil
}

// GetArtifactBySlug returns a live artifact in a Space by slug.
func (s *Store) GetArtifactBySlug(ctx context.Context, spaceID, slug string) (*Artifact, error) {
	slug = artifacts.NormalizeSlug(slug)
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM artifacts
		WHERE space_id = ? AND slug = ? AND deleted_at IS NULL`, spaceID, slug).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.GetArtifact(ctx, id)
}

// ListArtifacts returns artifacts in a Space, newest update first. Content is
// omitted; callers fetch details by id. Archived artifacts are hidden unless
// includeArchived is true.
func (s *Store) ListArtifacts(ctx context.Context, spaceID, query string, includeArchived bool, limit int) ([]Artifact, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 200 {
		limit = 200
	}
	where := []string{"a.space_id = ?", "a.deleted_at IS NULL"}
	args := []any{spaceID}
	if !includeArchived {
		where = append(where, "a.archived_at IS NULL")
	}
	if q := strings.TrimSpace(query); q != "" {
		where = append(where, "(LOWER(a.title) LIKE ? OR LOWER(a.description) LIKE ? OR LOWER(a.slug) LIKE ?)")
		like := "%" + strings.ToLower(q) + "%"
		args = append(args, like, like, like)
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `SELECT `+artifactCols+`
		FROM artifacts a JOIN spaces s ON s.id = a.space_id
		JOIN users u ON u.id = a.created_by
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY a.updated_at DESC, a.id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Artifact{}
	for rows.Next() {
		a, err := scanArtifact(rows, nil)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// UpdateArtifact appends a revision when baseRevision matches current_revision.
func (s *Store) UpdateArtifact(ctx context.Context, in UpdateArtifactInput) (*Artifact, error) {
	in.Title = strings.TrimSpace(in.Title)
	in.Description = strings.TrimSpace(in.Description)
	if in.Title == "" {
		return nil, invalid("title is required")
	}
	if len(in.Title) > maxArtifactTitle {
		return nil, invalid("title is too long")
	}
	if len(in.Description) > maxArtifactDesc {
		return nil, invalid("description is too long")
	}
	if len(in.ContentMD) > maxArtifactContent {
		return nil, invalid("content exceeds the artifact size limit")
	}
	if in.BaseRevision <= 0 {
		return nil, invalid("base_revision is required")
	}

	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var current int
		var spaceID string
		var deleted sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT current_revision,space_id,deleted_at
			FROM artifacts WHERE id = ?`, in.ID).Scan(&current, &spaceID, &deleted)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if deleted.Valid {
			return ErrNotFound
		}
		if current != in.BaseRevision {
			return ErrConflict
		}
		next := current + 1
		now := Now()
		res, err := tx.ExecContext(ctx, `UPDATE artifacts SET title = ?, description = ?,
			current_revision = ?, updated_at = ? WHERE id = ? AND current_revision = ?
			AND deleted_at IS NULL`,
			in.Title, in.Description, next, now, in.ID, current)
		if err != nil {
			if isUnique(err) {
				return ErrConflict
			}
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return ErrConflict
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO artifact_revisions
			(id,artifact_id,revision,content_md,created_by,created_at) VALUES (?,?,?,?,?,?)`,
			NewID(), in.ID, next, in.ContentMD, in.EditorID, now); err != nil {
			if isUnique(err) {
				return ErrConflict
			}
			return err
		}
		return syncArtifactLinksTx(ctx, tx, "artifact", in.ID, spaceID, in.ContentMD)
	})
	if err != nil {
		return nil, err
	}
	return s.GetArtifact(ctx, in.ID)
}

// DeleteArtifact soft-deletes an artifact. Permission checks live in the server.
func (s *Store) DeleteArtifact(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE artifacts SET deleted_at = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`, Now(), Now(), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetArtifactArchived is reserved for future UI; archived artifacts remain
// readable by slug but disappear from lists.
func (s *Store) SetArtifactArchived(ctx context.Context, id string, archived bool) error {
	var val any
	if archived {
		val = Now()
	}
	res, err := s.db.ExecContext(ctx, `UPDATE artifacts SET archived_at = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`, val, Now(), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListArtifactRevisions returns every revision, newest first.
func (s *Store) ListArtifactRevisions(ctx context.Context, artifactID string) ([]ArtifactRevision, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id,r.artifact_id,r.revision,r.content_md,
		u.id,u.username,u.display_name,u.user_type,u.avatar_path,r.created_at
		FROM artifact_revisions r JOIN users u ON u.id = r.created_by
		WHERE r.artifact_id = ? ORDER BY r.revision DESC`, artifactID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ArtifactRevision{}
	for rows.Next() {
		var rev ArtifactRevision
		var avatar sql.NullString
		if err := rows.Scan(&rev.ID, &rev.ArtifactID, &rev.Revision, &rev.ContentMD,
			&rev.CreatedBy.ID, &rev.CreatedBy.Username, &rev.CreatedBy.DisplayName,
			&rev.CreatedBy.UserType, &avatar, &rev.CreatedAt); err != nil {
			return nil, err
		}
		if avatar.Valid && avatar.String != "" {
			url := "/api/v1/users/" + rev.CreatedBy.Username + "/avatar"
			rev.CreatedBy.AvatarURL = &url
		}
		out = append(out, rev)
	}
	return out, rows.Err()
}

// ListArtifactBacklinks returns posts, comments and artifacts that reference an
// artifact, newest first.
func (s *Store) ListArtifactBacklinks(ctx context.Context, artifactID string) ([]Backlink, error) {
	out := []Backlink{}
	queries := []struct {
		sourceType string
		sql        string
	}{
		{"post", `SELECT 'post',p.id,'','',p.content,s.slug,p.id,u.id,u.username,
			u.display_name,u.user_type,u.avatar_path,p.created_at
			FROM artifact_links l
			JOIN posts p ON p.id = l.source_id AND p.deleted_at IS NULL
			JOIN spaces s ON s.id = p.space_id
			JOIN users u ON u.id = p.author_id
			WHERE l.artifact_id = ? AND l.source_type = 'post'
			ORDER BY l.created_at DESC LIMIT 100`},
		{"comment", `SELECT 'comment',c.id,'','',c.content,s.slug,c.post_id,u.id,u.username,
			u.display_name,u.user_type,u.avatar_path,c.created_at
			FROM artifact_links l
			JOIN comments c ON c.id = l.source_id AND c.deleted_at IS NULL
			JOIN posts p ON p.id = c.post_id
			JOIN spaces s ON s.id = p.space_id
			JOIN users u ON u.id = c.author_id
			WHERE l.artifact_id = ? AND l.source_type = 'comment'
			ORDER BY l.created_at DESC LIMIT 100`},
		{"artifact", `SELECT 'artifact',a2.id,a2.title,a2.slug,
			COALESCE(NULLIF(a2.description,''), substr(COALESCE(r.content_md,''),1,240)),
			s.slug,'',u.id,u.username,u.display_name,u.user_type,u.avatar_path,a2.updated_at
			FROM artifact_links l
			JOIN artifacts a2 ON a2.id = l.source_id AND a2.deleted_at IS NULL
			JOIN spaces s ON s.id = a2.space_id
			JOIN users u ON u.id = a2.created_by
			LEFT JOIN artifact_revisions r ON r.artifact_id = a2.id AND r.revision = a2.current_revision
			WHERE l.artifact_id = ? AND l.source_type = 'artifact'
			ORDER BY l.created_at DESC LIMIT 100`},
	}
	for _, q := range queries {
		rows, err := s.db.QueryContext(ctx, q.sql, artifactID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var b Backlink
			var title, content, postID string
			var avatar sql.NullString
			if err := rows.Scan(&b.SourceType, &b.SourceID, &title, &b.Slug, &content, &b.SpaceSlug,
				&postID, &b.Author.ID, &b.Author.Username, &b.Author.DisplayName,
				&b.Author.UserType, &avatar, &b.CreatedAt); err != nil {
				rows.Close()
				return nil, err
			}
			if avatar.Valid && avatar.String != "" {
				url := "/api/v1/users/" + b.Author.Username + "/avatar"
				b.Author.AvatarURL = &url
			}
			b.PostID = postID
			switch b.SourceType {
			case "artifact":
				b.Title = title
			case "comment":
				b.Title = "Comment by @" + b.Author.Username
			default:
				b.Title = "Post by @" + b.Author.Username
			}
			b.Snippet = excerpt(content, 240)
			out = append(out, b)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

// AttachToArtifact attaches already-uploaded media to an artifact.
func (s *Store) AttachToArtifact(ctx context.Context, artifactID, uploaderID string, ids []string) (*Artifact, error) {
	if len(ids) == 0 {
		return nil, invalid("attachment_ids is required")
	}
	if len(ids) > 10 {
		return nil, invalid("at most 10 attachments are allowed")
	}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var deleted sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT deleted_at FROM artifacts WHERE id = ?`,
			artifactID).Scan(&deleted); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if deleted.Valid {
			return ErrNotFound
		}
		var existing int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM attachments WHERE artifact_id = ?`,
			artifactID).Scan(&existing); err != nil {
			return err
		}
		if existing+len(ids) > 10 {
			return invalid("an artifact can have at most 10 attachments")
		}
		return attachMediaTx(ctx, tx, "artifact_id", artifactID, uploaderID, ids)
	})
	if err != nil {
		return nil, err
	}
	return s.GetArtifact(ctx, artifactID)
}

// queryArtifactRefs hydrates referenced artifact metadata for posts/comments.
func (s *Store) queryArtifactRefs(ctx context.Context, sourceType, ph string, args []any) (map[string][]ArtifactRef, error) {
	queryArgs := append([]any{sourceType}, args...)
	rows, err := s.db.QueryContext(ctx, `SELECT l.source_id,a.id,a.slug,a.title,s.slug
		FROM artifact_links l
		JOIN artifacts a ON a.id = l.artifact_id AND a.deleted_at IS NULL
		JOIN spaces s ON s.id = a.space_id
		WHERE l.source_type = ? AND l.source_id IN (`+ph+`)
		ORDER BY a.title`, queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]ArtifactRef{}
	for rows.Next() {
		var sourceID string
		var ref ArtifactRef
		if err := rows.Scan(&sourceID, &ref.ID, &ref.Slug, &ref.Title, &ref.SpaceSlug); err != nil {
			return nil, err
		}
		out[sourceID] = append(out[sourceID], ref)
	}
	return out, rows.Err()
}

// syncArtifactLinksTx replaces the artifact references for one source. Refs are
// resolved against the source Space, or an explicitly named readable Space.
func syncArtifactLinksTx(ctx context.Context, tx *sql.Tx, sourceType, sourceID, spaceID, content string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM artifact_links
		WHERE source_type = ? AND source_id = ?`, sourceType, sourceID); err != nil {
		return err
	}
	refs := artifacts.Extract(content)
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
		var artifactID string
		err := tx.QueryRowContext(ctx, `SELECT id FROM artifacts
			WHERE space_id = ? AND slug = ? AND deleted_at IS NULL`,
			targetSpace, ref.Slug).Scan(&artifactID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if sourceType == "artifact" && artifactID == sourceID {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO artifact_links
			(source_type,source_id,artifact_id,created_at) VALUES (?,?,?,?)`,
			sourceType, sourceID, artifactID, now); err != nil {
			return err
		}
	}
	return nil
}

func excerpt(text string, max int) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\n", " "))
	r := []rune(text)
	if len(r) <= max {
		return text
	}
	return string(r[:max]) + "…"
}
