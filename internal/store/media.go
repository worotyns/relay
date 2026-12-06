package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// CreateAttachment records an uploaded object (not yet attached to a post).
func (s *Store) CreateAttachment(ctx context.Context, uploadedBy, storageKey, filename, mime string, size int64, metadata string) (*Attachment, error) {
	if metadata == "" {
		metadata = "{}"
	}
	id := NewID()
	_, err := s.db.ExecContext(ctx, `INSERT INTO attachments
		(id,uploaded_by,storage_key,filename,mime_type,size_bytes,metadata_json,created_at)
		VALUES (?,?,?,?,?,?,?,?)`,
		id, uploadedBy, storageKey, filename, mime, size, metadata, Now())
	if err != nil {
		if isUnique(err) {
			return nil, ErrConflict
		}
		return nil, err
	}
	return s.GetAttachment(ctx, id)
}

// CreateVaultAttachment records an encrypted attachment owned by a note revision.
func (s *Store) CreateVaultAttachment(ctx context.Context, uploadedBy, noteID string, revision int, storageKey, filename, mime string, size int64) (*Attachment, error) {
	id := NewID()
	_, err := s.db.ExecContext(ctx, `INSERT INTO attachments
		(id,uploaded_by,vault_note_id,vault_revision,storage_key,filename,mime_type,size_bytes,
		 metadata_json,encrypted,created_at)
		VALUES (?,?,?,?,?,?,?,?, '{}',1,?)`,
		id, uploadedBy, noteID, revision, storageKey, filename, mime, size, Now())
	if err != nil {
		return nil, err
	}
	return s.GetAttachment(ctx, id)
}

// GetAttachment returns one attachment by ID.
func (s *Store) GetAttachment(ctx context.Context, id string) (*Attachment, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,uploaded_by,post_id,comment_id,vault_note_id,
		artifact_id,storage_key,filename,mime_type,size_bytes,metadata_json,encrypted,created_at
		FROM attachments WHERE id = ?`, id)
	var a Attachment
	var post, comment, note, artifact sql.NullString
	var enabled int
	var metadata string
	if err := row.Scan(&a.ID, &a.UploadedBy, &post, &comment, &note, &artifact, &a.StorageKey,
		&a.Filename, &a.MimeType, &a.SizeBytes, &metadata, &enabled, &a.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if post.Valid {
		a.PostID = &post.String
	}
	if comment.Valid {
		a.CommentID = &comment.String
	}
	if note.Valid {
		a.VaultNoteID = &note.String
	}
	if artifact.Valid {
		a.ArtifactID = &artifact.String
	}
	a.Encrypted = enabled == 1
	a.Metadata = []byte(metadata)
	a.URL = attachmentURL(&a)
	return &a, nil
}

func attachmentURL(a *Attachment) string {
	if a.VaultNoteID != nil {
		return "/api/v1/vault/attachments/" + a.ID
	}
	return "/api/v1/media/" + a.ID
}

// queryAttachments loads attachments for a set of post/comment ids.
func (s *Store) queryAttachments(ctx context.Context, where string, args []any) (map[string][]Attachment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,uploaded_by,post_id,comment_id,vault_note_id,
		artifact_id,storage_key,filename,mime_type,size_bytes,metadata_json,encrypted,created_at
		FROM attachments WHERE `+where+` ORDER BY created_at ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Attachment{}
	for rows.Next() {
		var a Attachment
		var post, comment, note, artifact sql.NullString
		var enabled int
		var metadata string
		if err := rows.Scan(&a.ID, &a.UploadedBy, &post, &comment, &note, &artifact, &a.StorageKey,
			&a.Filename, &a.MimeType, &a.SizeBytes, &metadata, &enabled, &a.CreatedAt); err != nil {
			return nil, err
		}
		if post.Valid {
			a.PostID = &post.String
		}
		if comment.Valid {
			a.CommentID = &comment.String
		}
		if note.Valid {
			a.VaultNoteID = &note.String
		}
		if artifact.Valid {
			a.ArtifactID = &artifact.String
		}
		a.Encrypted = enabled == 1
		a.Metadata = []byte(metadata)
		a.URL = attachmentURL(&a)
		key := ""
		if post.Valid {
			key = post.String
		} else if comment.Valid {
			key = comment.String
		} else if note.Valid {
			key = note.String
		} else if artifact.Valid {
			key = artifact.String
		}
		if key != "" {
			out[key] = append(out[key], a)
		}
	}
	return out, rows.Err()
}

// ListVaultAttachments returns ciphertext attachments for a note.
func (s *Store) ListVaultAttachments(ctx context.Context, noteID string) ([]Attachment, error) {
	m, err := s.queryAttachments(ctx, `vault_note_id = ?`, []any{noteID})
	if err != nil {
		return nil, err
	}
	return m[noteID], nil
}

// DeleteAttachment removes the row and returns the storage key for object cleanup.
func (s *Store) DeleteAttachment(ctx context.Context, id string) (string, error) {
	var key string
	err := s.db.QueryRowContext(ctx, `SELECT storage_key FROM attachments WHERE id = ?`, id).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM attachments WHERE id = ?`, id); err != nil {
		return "", err
	}
	return key, nil
}

// ListOrphanAttachments returns unattached uploads older than the cutoff.
func (s *Store) ListOrphanAttachments(ctx context.Context, olderThan time.Duration) ([]Attachment, error) {
	cutoff := FormatTime(time.Now().Add(-olderThan))
	rows, err := s.db.QueryContext(ctx, `SELECT id,storage_key FROM attachments
		WHERE post_id IS NULL AND comment_id IS NULL AND vault_note_id IS NULL
		AND artifact_id IS NULL
		AND created_at < ? LIMIT 200`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Attachment{}
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.ID, &a.StorageKey); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListAttachmentsForPost is used by MCP/tools.
func (s *Store) ListAttachmentsForPost(ctx context.Context, postID string) ([]Attachment, error) {
	m, err := s.queryAttachments(ctx, `post_id = ?`, []any{postID})
	if err != nil {
		return nil, err
	}
	return m[postID], nil
}
