package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// CreatePostSecret stores client-side encrypted content attached to a post.
func (s *Store) CreatePostSecret(ctx context.Context, postID, userID, payload string, recipients []string) (*PostSecret, error) {
	if err := s.validateVaultInput(ctx, payload, recipients); err != nil {
		return nil, err
	}
	var deleted sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT deleted_at FROM posts WHERE id = ?`, postID).Scan(&deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if deleted.Valid {
		return nil, ErrNotFound
	}
	id := NewID()
	upper := make([]string, len(recipients))
	for i, fp := range recipients {
		upper[i] = upperFingerprint(fp)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO post_secrets
		(id,post_id,created_by,encrypted_payload,recipients_json,created_at)
		VALUES (?,?,?,?,?,?)`,
		id, postID, userID, payload, jsonArray(upper), Now()); err != nil {
		return nil, err
	}
	return s.GetPostSecret(ctx, id)
}

// GetPostSecret returns ciphertext for an authorized caller.
func (s *Store) GetPostSecret(ctx context.Context, id string) (*PostSecret, error) {
	row := s.db.QueryRowContext(ctx, `SELECT s.id,s.post_id,s.created_by,u.username,u.display_name,
		CASE WHEN u.is_email_guest = 1 THEN 'guest' ELSE u.user_type END,u.avatar_path,s.encrypted_payload,s.recipients_json,s.created_at
		FROM post_secrets s JOIN users u ON u.id = s.created_by WHERE s.id = ?`, id)
	var sec PostSecret
	var avatar sql.NullString
	var payload, recipients string
	if err := row.Scan(&sec.ID, &sec.PostID, &sec.CreatedBy.ID, &sec.CreatedBy.Username,
		&sec.CreatedBy.DisplayName, &sec.CreatedBy.UserType, &avatar, &payload,
		&recipients, &sec.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if avatar.Valid && avatar.String != "" {
		url := "/api/v1/users/" + sec.CreatedBy.Username + "/avatar"
		sec.CreatedBy.AvatarURL = &url
	}
	sec.EncryptedPayload = payload
	_ = json.Unmarshal([]byte(recipients), &sec.Recipients)
	if sec.Recipients == nil {
		sec.Recipients = []string{}
	}
	sec.RecipientCount = len(sec.Recipients)
	return &sec, nil
}

// DeletePostSecret removes a secret row.
func (s *Store) DeletePostSecret(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM post_secrets WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListPostSecrets returns metadata (no ciphertext) for a post.
func (s *Store) ListPostSecrets(ctx context.Context, postID string) ([]PostSecret, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id,s.post_id,s.created_by,u.username,u.display_name,
		CASE WHEN u.is_email_guest = 1 THEN 'guest' ELSE u.user_type END,u.avatar_path,s.recipients_json,s.created_at
		FROM post_secrets s JOIN users u ON u.id = s.created_by
		WHERE s.post_id = ? ORDER BY s.created_at`, postID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PostSecret{}
	for rows.Next() {
		var sec PostSecret
		var avatar sql.NullString
		var recipients string
		if err := rows.Scan(&sec.ID, &sec.PostID, &sec.CreatedBy.ID, &sec.CreatedBy.Username,
			&sec.CreatedBy.DisplayName, &sec.CreatedBy.UserType, &avatar,
			&recipients, &sec.CreatedAt); err != nil {
			return nil, err
		}
		if avatar.Valid && avatar.String != "" {
			url := "/api/v1/users/" + sec.CreatedBy.Username + "/avatar"
			sec.CreatedBy.AvatarURL = &url
		}
		_ = json.Unmarshal([]byte(recipients), &sec.Recipients)
		if sec.Recipients == nil {
			sec.Recipients = []string{}
		}
		sec.RecipientCount = len(sec.Recipients)
		out = append(out, sec)
	}
	return out, rows.Err()
}

func (s *Store) queryPostSecrets(ctx context.Context, ph string, args []any) (map[string][]PostSecret, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id,s.post_id,s.created_by,u.username,u.display_name,
		CASE WHEN u.is_email_guest = 1 THEN 'guest' ELSE u.user_type END,u.avatar_path,s.recipients_json,s.created_at
		FROM post_secrets s JOIN users u ON u.id = s.created_by
		WHERE s.post_id IN (`+ph+`) ORDER BY s.created_at`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]PostSecret{}
	for rows.Next() {
		var sec PostSecret
		var avatar sql.NullString
		var recipients string
		if err := rows.Scan(&sec.ID, &sec.PostID, &sec.CreatedBy.ID, &sec.CreatedBy.Username,
			&sec.CreatedBy.DisplayName, &sec.CreatedBy.UserType, &avatar,
			&recipients, &sec.CreatedAt); err != nil {
			return nil, err
		}
		if avatar.Valid && avatar.String != "" {
			url := "/api/v1/users/" + sec.CreatedBy.Username + "/avatar"
			sec.CreatedBy.AvatarURL = &url
		}
		_ = json.Unmarshal([]byte(recipients), &sec.Recipients)
		if sec.Recipients == nil {
			sec.Recipients = []string{}
		}
		sec.RecipientCount = len(sec.Recipients)
		out[sec.PostID] = append(out[sec.PostID], sec)
	}
	return out, rows.Err()
}

func upperFingerprint(fp string) string {
	b := []byte(fp)
	for i := range b {
		if b[i] >= 'a' && b[i] <= 'z' {
			b[i] -= 'a' - 'A'
		}
	}
	return string(b)
}
