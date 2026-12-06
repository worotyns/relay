package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// NewID returns a UUIDv7 string. UUIDv7 is time-ordered, which keeps indexes hot.
func NewID() string {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.NewString()
	}
	return id.String()
}

// Now returns the storage timestamp for the current UTC instant.
func Now() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

// FormatTime converts a time to the storage representation.
func FormatTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// Cursor is a keyset pagination position.
type Cursor struct {
	CreatedAt string
	ID        string
}

// Encode serializes a cursor to an opaque token.
func (c Cursor) Encode() string {
	return encodeToken(c.CreatedAt + "|" + c.ID)
}

// DecodeCursor parses an opaque cursor token.
func DecodeCursor(token string) (*Cursor, error) {
	if token == "" {
		return nil, nil
	}
	raw, err := decodeToken(token)
	if err != nil {
		return nil, ErrInvalid
	}
	ca, id, ok := cut(raw, "|")
	if !ok || ca == "" || id == "" {
		return nil, ErrInvalid
	}
	return &Cursor{CreatedAt: ca, ID: id}, nil
}

func cut(s, sep string) (string, string, bool) {
	for i := 0; i+len(sep) <= len(s); i++ {
		if s[i:i+len(sep)] == sep {
			return s[:i], s[i+len(sep):], true
		}
	}
	return "", "", false
}

// Sessions ------------------------------------------------------------------

// CreateSession stores a hashed session token.
func (s *Store) CreateSession(ctx context.Context, userID, tokenHash, expiresAt, ua, ip string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions
		(id,user_id,token_hash,expires_at,created_at,last_seen_at,user_agent,ip)
		VALUES (?,?,?,?,?,?,?,?)`,
		NewID(), userID, tokenHash, expiresAt, Now(), Now(), ua, ip)
	return err
}

// SessionByTokenHash resolves an unexpired session and its user.
func (s *Store) SessionByTokenHash(ctx context.Context, hash string) (*Session, *User, error) {
	row := s.db.QueryRowContext(ctx, `SELECT s.id,s.user_id,s.expires_at,s.created_at,s.last_seen_at,
		u.id,u.email,u.username,u.display_name,u.avatar_path,u.user_type,u.status,u.is_instance_admin,u.is_email_guest,u.created_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > ? AND u.status = 'active'`, hash, Now())
	var sess Session
	var u User
	var admin, guest int
	if err := row.Scan(&sess.ID, &sess.UserID, &sess.ExpiresAt, &sess.CreatedAt, &sess.LastSeenAt,
		&u.ID, &u.Email, &u.Username, &u.DisplayName, &u.AvatarPath, &u.UserType,
		&u.Status, &admin, &guest, &u.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, err
	}
	u.IsInstanceAdmin = admin == 1
	u.IsEmailGuest = guest == 1
	if u.IsEmailGuest {
		u.UserType = "guest"
	}
	return &sess, &u, nil
}

// DeleteSession removes a session by hash.
func (s *Store) DeleteSession(ctx context.Context, hash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hash)
	return err
}

// TouchSession updates last_seen at most every five minutes.
func (s *Store) TouchSession(ctx context.Context, id, lastSeen string) {
	_, _ = s.db.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ?
		WHERE id = ? AND last_seen_at < ?`,
		Now(), id, FormatTime(time.Now().Add(-5*time.Minute)))
}

// DeleteExpiredSessions is called by the cleanup worker.
func (s *Store) DeleteExpiredSessions(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, Now())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// CreateLoginToken stores a hashed single-use magic-link token.
func (s *Store) CreateLoginToken(ctx context.Context, email, tokenHash, expiresAt, ip string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO login_tokens
		(id,email,token_hash,expires_at,created_at,ip) VALUES (?,?,?,?,?,?)`,
		NewID(), email, tokenHash, expiresAt, Now(), ip)
	return err
}

// ConsumeLoginToken validates and burns a magic-link token.
func (s *Store) ConsumeLoginToken(ctx context.Context, tokenHash string) (string, error) {
	var email string
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var id, expires string
		var used sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT id,email,expires_at,used_at FROM login_tokens
			WHERE token_hash = ?`, tokenHash).Scan(&id, &email, &expires, &used)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if used.Valid || expires <= Now() {
			return ErrNotFound
		}
		_, err = tx.ExecContext(ctx, `UPDATE login_tokens SET used_at = ? WHERE id = ?`, Now(), id)
		return err
	})
	if err != nil {
		return "", err
	}
	return email, nil
}

// CleanupLoginTokens removes old tokens.
func (s *Store) CleanupLoginTokens(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM login_tokens WHERE expires_at < ?`,
		FormatTime(time.Now().Add(-24*time.Hour)))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// API tokens ----------------------------------------------------------------

// CreateAPIToken stores a hashed bearer token.
func (s *Store) CreateAPIToken(ctx context.Context, userID, name, prefix, hash string, scopes []string, expiresAt *string) (*APIToken, error) {
	id := NewID()
	_, err := s.db.ExecContext(ctx, `INSERT INTO api_tokens
		(id,user_id,name,token_prefix,token_hash,scopes,expires_at,created_at)
		VALUES (?,?,?,?,?,?,?,?)`,
		id, userID, name, prefix, hash, jsonArray(scopes), expiresAt, Now())
	if err != nil {
		return nil, err
	}
	return s.apiTokenByID(ctx, id)
}

func (s *Store) apiTokenByID(ctx context.Context, id string) (*APIToken, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,user_id,name,token_prefix,scopes,expires_at,
		last_used_at,created_at,revoked_at FROM api_tokens WHERE id = ?`, id)
	return scanAPIToken(row)
}

func scanAPIToken(row chainScanner) (*APIToken, error) {
	var t APIToken
	var scopes string
	var expires, lastUsed, revoked sql.NullString
	if err := row.Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &scopes, &expires,
		&lastUsed, &t.CreatedAt, &revoked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	_ = json.Unmarshal([]byte(scopes), &t.Scopes)
	if t.Scopes == nil {
		t.Scopes = []string{}
	}
	if expires.Valid {
		t.ExpiresAt = &expires.String
	}
	if lastUsed.Valid {
		t.LastUsedAt = &lastUsed.String
	}
	if revoked.Valid {
		t.RevokedAt = &revoked.String
	}
	return &t, nil
}

// APITokenByHash resolves an active bearer token and its user.
func (s *Store) APITokenByHash(ctx context.Context, hash string) (*APIToken, *User, error) {
	row := s.db.QueryRowContext(ctx, `SELECT t.id,t.user_id,t.name,t.token_prefix,t.scopes,
		t.expires_at,t.last_used_at,t.created_at,t.revoked_at
		FROM api_tokens t JOIN users u ON u.id = t.user_id
		WHERE t.token_hash = ? AND t.revoked_at IS NULL
		AND (t.expires_at IS NULL OR t.expires_at > ?) AND u.status = 'active'`, hash, Now())
	t, err := scanAPIToken(row)
	if err != nil {
		return nil, nil, err
	}
	u, err := s.userByID(ctx, t.UserID)
	if err != nil {
		return nil, nil, err
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, Now(), t.ID)
	return t, u, nil
}

// ListAPITokens returns a user's tokens (no hashes).
func (s *Store) ListAPITokens(ctx context.Context, userID string) ([]APIToken, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,user_id,name,token_prefix,scopes,expires_at,
		last_used_at,created_at,revoked_at FROM api_tokens WHERE user_id = ?
		ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIToken{}
	for rows.Next() {
		t, err := scanAPIToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// RevokeAPIToken revokes a token owned by the caller.
func (s *Store) RevokeAPIToken(ctx context.Context, userID, tokenID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE api_tokens SET revoked_at = ?
		WHERE id = ? AND user_id = ? AND revoked_at IS NULL`, Now(), tokenID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
