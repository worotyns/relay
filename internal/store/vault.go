package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// VaultAuditEvent records a non-sensitive Vault action.
type VaultAuditEvent struct {
	ID        string          `json:"id"`
	SpaceID   string          `json:"space_id"`
	NoteID    *string         `json:"note_id,omitempty"`
	ActorID   string          `json:"actor_id"`
	EventType string          `json:"event_type"`
	Metadata  json.RawMessage `json:"metadata"`
	CreatedAt string          `json:"created_at"`
}

var fingerprintRe = regexp.MustCompile(`^[A-F0-9]{16,128}$`)

// ListVaultNotes returns notes with their current ciphertext for local title
// decryption. The server never interprets the payload.
func (s *Store) ListVaultNotes(ctx context.Context, spaceID string) ([]VaultNote, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT n.id,n.space_id,s.slug,s.name,n.current_revision,
		n.metadata_json,n.created_at,n.updated_at,n.deleted_at,
		u.id,u.username,u.display_name,CASE WHEN u.is_email_guest = 1 THEN 'guest' ELSE u.user_type END,u.avatar_path,
		r.encrypted_payload,r.recipients_json
		FROM vault_notes n
		JOIN spaces s ON s.id = n.space_id
		JOIN users u ON u.id = n.created_by
		JOIN vault_note_revisions r ON r.note_id = n.id AND r.revision = n.current_revision
		WHERE n.space_id = ? AND n.deleted_at IS NULL
		ORDER BY n.updated_at DESC`, spaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VaultNote{}
	for rows.Next() {
		n, err := scanVaultNote(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, rows.Err()
}

// GetVaultNote returns a note with its current revision.
func (s *Store) GetVaultNote(ctx context.Context, id string) (*VaultNote, error) {
	row := s.db.QueryRowContext(ctx, `SELECT n.id,n.space_id,s.slug,s.name,n.current_revision,
		n.metadata_json,n.created_at,n.updated_at,n.deleted_at,
		u.id,u.username,u.display_name,CASE WHEN u.is_email_guest = 1 THEN 'guest' ELSE u.user_type END,u.avatar_path,
		r.encrypted_payload,r.recipients_json
		FROM vault_notes n
		JOIN spaces s ON s.id = n.space_id
		JOIN users u ON u.id = n.created_by
		JOIN vault_note_revisions r ON r.note_id = n.id AND r.revision = n.current_revision
		WHERE n.id = ?`, id)
	return scanVaultNote(row)
}

func scanVaultNote(row chainScanner) (*VaultNote, error) {
	var n VaultNote
	var deleted, avatar sql.NullString
	var metadata, recipients string
	err := row.Scan(&n.ID, &n.Space.ID, &n.Space.Slug, &n.Space.Name, &n.CurrentRevision,
		&metadata, &n.CreatedAt, &n.UpdatedAt, &deleted,
		&n.CreatedBy.ID, &n.CreatedBy.Username, &n.CreatedBy.DisplayName, &n.CreatedBy.UserType,
		&avatar, &n.EncryptedPayload, &recipients)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if deleted.Valid {
		n.DeletedAt = &deleted.String
	}
	if avatar.Valid && avatar.String != "" {
		url := "/api/v1/users/" + n.CreatedBy.Username + "/avatar"
		n.CreatedBy.AvatarURL = &url
	}
	n.Metadata = []byte(metadata)
	_ = json.Unmarshal([]byte(recipients), &n.Recipients)
	if n.Recipients == nil {
		n.Recipients = []string{}
	}
	return &n, nil
}

// CreateVaultNote stores revision 1 of a client-encrypted document.
func (s *Store) CreateVaultNote(ctx context.Context, spaceID, userID, payload string, recipients []string, metadata string) (*VaultNote, error) {
	if err := s.validateVaultInput(ctx, payload, recipients); err != nil {
		return nil, err
	}
	if metadata == "" {
		metadata = "{}"
	}
	noteID := NewID()
	now := Now()
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO vault_notes
			(id,space_id,current_revision,metadata_json,created_by,created_at,updated_at)
			VALUES (?,?,1,?,?,?,?)`, noteID, spaceID, metadata, userID, now, now); err != nil {
			return err
		}
		if err := insertVaultRevisionTx(ctx, tx, noteID, 1, payload, recipients, userID); err != nil {
			return err
		}
		return insertVaultAuditTx(ctx, tx, spaceID, &noteID, userID, "note.created", "{}")
	})
	if err != nil {
		return nil, err
	}
	return s.GetVaultNote(ctx, noteID)
}

// UpdateVaultNote appends a revision with optimistic concurrency.
func (s *Store) UpdateVaultNote(ctx context.Context, noteID, userID, payload string, recipients []string, baseRevision int, metadata string) (*VaultNote, error) {
	if err := s.validateVaultInput(ctx, payload, recipients); err != nil {
		return nil, err
	}
	if metadata == "" {
		metadata = "{}"
	}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var spaceID string
		var current int
		var deleted sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT space_id,current_revision,deleted_at
			FROM vault_notes WHERE id = ?`, noteID).Scan(&spaceID, &current, &deleted)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if deleted.Valid {
			return ErrNotFound
		}
		if current != baseRevision {
			return ErrConflict
		}
		next := current + 1
		if err := insertVaultRevisionTx(ctx, tx, noteID, next, payload, recipients, userID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE vault_notes
			SET current_revision = ?, updated_at = ?, metadata_json = ? WHERE id = ?`,
			next, Now(), metadata, noteID); err != nil {
			return err
		}
		meta := jsonObject(map[string]any{"revision": next, "recipients": len(recipients)})
		return insertVaultAuditTx(ctx, tx, spaceID, &noteID, userID, "note.updated", meta)
	})
	if err != nil {
		return nil, err
	}
	return s.GetVaultNote(ctx, noteID)
}

// DeleteVaultNote soft-deletes a note and records an audit event.
func (s *Store) DeleteVaultNote(ctx context.Context, noteID, userID string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var spaceID string
		var deleted sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT space_id,deleted_at FROM vault_notes WHERE id = ?`,
			noteID).Scan(&spaceID, &deleted)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if deleted.Valid {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE vault_notes SET deleted_at = ?, updated_at = ? WHERE id = ?`,
			Now(), Now(), noteID); err != nil {
			return err
		}
		return insertVaultAuditTx(ctx, tx, spaceID, &noteID, userID, "note.deleted", "{}")
	})
}

// ListVaultAudit returns recent non-sensitive audit events for a Space.
func (s *Store) ListVaultAudit(ctx context.Context, spaceID string, limit int) ([]VaultAuditEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,space_id,note_id,actor_id,event_type,
		metadata_json,created_at FROM vault_audit_events WHERE space_id = ?
		ORDER BY created_at DESC LIMIT ?`, spaceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VaultAuditEvent{}
	for rows.Next() {
		var e VaultAuditEvent
		var note sql.NullString
		var meta string
		if err := rows.Scan(&e.ID, &e.SpaceID, &note, &e.ActorID, &e.EventType,
			&meta, &e.CreatedAt); err != nil {
			return nil, err
		}
		if note.Valid {
			e.NoteID = &note.String
		}
		e.Metadata = []byte(meta)
		out = append(out, e)
	}
	return out, rows.Err()
}

// VaultRecipientsForNote returns fingerprints per revision.
func (s *Store) VaultRecipientsForNote(ctx context.Context, noteID string, revision int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key_fingerprint FROM vault_recipients
		WHERE note_id = ? AND revision = ? ORDER BY key_fingerprint`, noteID, revision)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var fp string
		if err := rows.Scan(&fp); err != nil {
			return nil, err
		}
		out = append(out, fp)
	}
	return out, rows.Err()
}

func (s *Store) validateVaultInput(ctx context.Context, payload string, recipients []string) error {
	if strings.TrimSpace(payload) == "" {
		return invalid("encrypted_payload is required")
	}
	if len(payload) > 8<<20 {
		return invalid("encrypted_payload exceeds 8 MB")
	}
	if len(recipients) == 0 {
		return invalid("at least one recipient key is required")
	}
	seen := map[string]bool{}
	for _, fp := range recipients {
		fp = strings.ToUpper(strings.TrimSpace(fp))
		if !fingerprintRe.MatchString(fp) {
			return invalid("invalid key fingerprint")
		}
		if seen[fp] {
			return invalid("duplicate recipient key")
		}
		seen[fp] = true
	}
	// Every recipient must be an active registered public key.
	ph := placeholders(len(seen))
	args := make([]any, 0, len(seen))
	for fp := range seen {
		args = append(args, fp)
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_public_keys
		WHERE revoked_at IS NULL AND fingerprint IN (`+ph+`)`, args...).Scan(&count); err != nil {
		return err
	}
	if count != len(seen) {
		return invalid("one or more recipient keys are not registered or are revoked")
	}
	return nil
}

func insertVaultRevisionTx(ctx context.Context, tx *sql.Tx, noteID string, revision int, payload string, recipients []string, userID string) error {
	recJSON := jsonArray(recipients)
	if _, err := tx.ExecContext(ctx, `INSERT INTO vault_note_revisions
		(id,note_id,revision,encrypted_payload,encryption_version,recipients_json,created_by,created_at)
		VALUES (?,?,?,?, 'openpgp-v1', ?,?,?)`,
		NewID(), noteID, revision, payload, recJSON, userID, Now()); err != nil {
		return err
	}
	for _, fp := range recipients {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO vault_recipients
			(note_id,revision,key_fingerprint,created_at) VALUES (?,?,?,?)`,
			noteID, revision, strings.ToUpper(fp), Now()); err != nil {
			return err
		}
	}
	return nil
}

func insertVaultAuditTx(ctx context.Context, tx *sql.Tx, spaceID string, noteID *string, actorID, eventType, metadata string) error {
	if metadata == "" {
		metadata = "{}"
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO vault_audit_events
		(id,space_id,note_id,actor_id,event_type,metadata_json,created_at) VALUES (?,?,?,?,?,?,?)`,
		NewID(), spaceID, noteID, actorID, eventType, metadata, Now())
	return err
}
