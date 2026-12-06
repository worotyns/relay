package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// UserByID returns a user or ErrNotFound.
func (s *Store) UserByID(ctx context.Context, id string) (*User, error) {
	return s.userByID(ctx, id)
}

// UserByEmail looks up by normalized email.
func (s *Store) UserByEmail(ctx context.Context, email string) (*User, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,email,username,display_name,avatar_path,
		user_type,status,is_instance_admin,is_email_guest,created_at FROM users WHERE email = ?`,
		strings.ToLower(strings.TrimSpace(email)))
	return scanUser(row)
}

// UserByUsername looks up by username.
func (s *Store) UserByUsername(ctx context.Context, username string) (*User, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,email,username,display_name,avatar_path,
		user_type,status,is_instance_admin,is_email_guest,created_at FROM users WHERE username = ?`,
		strings.ToLower(strings.TrimSpace(username)))
	return scanUser(row)
}

// PublicUserByUsername returns a public profile.
func (s *Store) PublicUserByUsername(ctx context.Context, username string) (*PublicUser, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,username,display_name,
		CASE WHEN is_email_guest = 1 THEN 'guest' ELSE user_type END,avatar_path,created_at
		FROM users WHERE username = ?`, strings.ToLower(strings.TrimSpace(username)))
	var u PublicUser
	var avatar sql.NullString
	if err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.UserType, &avatar, &u.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if avatar.Valid && avatar.String != "" {
		url := "/api/v1/users/" + u.Username + "/avatar"
		u.AvatarURL = &url
	}
	return &u, nil
}

// CountUsers returns the number of accounts.
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// CreateUser inserts a user. The caller decides whether it is the first admin.
func (s *Store) CreateUser(ctx context.Context, email, username, displayName string, isAdmin bool) (*User, error) {
	id := NewID()
	now := Now()
	admin := 0
	if isAdmin {
		admin = 1
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO users
		(id,email,username,display_name,user_type,status,is_instance_admin,created_at)
		VALUES (?,?,?,?, 'human','active',?,?)`,
		id, strings.ToLower(strings.TrimSpace(email)), username, displayName, admin, now)
	if err != nil {
		if isUnique(err) {
			return nil, ErrConflict
		}
		return nil, err
	}
	return s.userByID(ctx, id)
}

// CreateGuestUser creates or reuses an email-only identity. Guest users never
// authenticate; they exist so mail posts have a stable author and thread owner.
func (s *Store) CreateGuestUser(ctx context.Context, email, displayName string) (*User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || !strings.Contains(email, "@") {
		return nil, invalid("a valid email is required")
	}
	if existing, err := s.UserByEmail(ctx, email); err == nil {
		if existing.IsEmailGuest {
			return existing, nil
		}
		return nil, ErrConflict
	} else if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		local := strings.SplitN(email, "@", 2)[0]
		displayName = local
	}
	if len(displayName) > 80 {
		displayName = displayName[:80]
	}
	sum := sha256.Sum256([]byte(email))
	base := "mail-" + hex.EncodeToString(sum[:4])
	for attempt := 0; attempt < 20; attempt++ {
		username := base
		if attempt > 0 {
			username = fmt.Sprintf("%s%d", base, attempt)
		}
		id := NewID()
		_, err := s.db.ExecContext(ctx, `INSERT INTO users
			(id,email,username,display_name,user_type,status,is_instance_admin,is_email_guest,created_at)
			VALUES (?,?,?,?, 'human','active',0,1,?)`,
			id, email, username, displayName, Now())
		if err == nil {
			return s.userByID(ctx, id)
		}
		if !isUnique(err) {
			return nil, err
		}
		if existing, lookup := s.UserByEmail(ctx, email); lookup == nil {
			if existing.IsEmailGuest {
				return existing, nil
			}
			return nil, ErrConflict
		}
	}
	return nil, ErrConflict
}

// UpdateProfile changes display name, username and/or avatar.
func (s *Store) UpdateProfile(ctx context.Context, userID, username, displayName string, avatarSet bool, avatarPath *string) (*User, error) {
	if username != "" {
		if _, err := s.db.ExecContext(ctx, `UPDATE users SET username = ? WHERE id = ?`, username, userID); err != nil {
			if isUnique(err) {
				return nil, ErrConflict
			}
			return nil, err
		}
	}
	if displayName != "" {
		if _, err := s.db.ExecContext(ctx, `UPDATE users SET display_name = ? WHERE id = ?`, displayName, userID); err != nil {
			return nil, err
		}
	}
	if avatarSet {
		if _, err := s.db.ExecContext(ctx, `UPDATE users SET avatar_path = ? WHERE id = ?`, avatarPath, userID); err != nil {
			return nil, err
		}
	}
	return s.userByID(ctx, userID)
}

// SetNotifyPrefs stores the opaque notification preference JSON.
func (s *Store) SetNotifyPrefs(ctx context.Context, userID, raw string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET notify_json = ? WHERE id = ?`, raw, userID)
	return err
}

// NotifyPrefs returns the raw preference JSON.
func (s *Store) NotifyPrefs(ctx context.Context, userID string) (string, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT notify_json FROM users WHERE id = ?`, userID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "{}", ErrNotFound
	}
	return raw, err
}

// UsersByUsernames resolves mentions in one query.
func (s *Store) UsersByUsernames(ctx context.Context, usernames []string) (map[string]*User, error) {
	out := map[string]*User{}
	if len(usernames) == 0 {
		return out, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(usernames)), ",")
	args := make([]any, len(usernames))
	for i, u := range usernames {
		args[i] = strings.ToLower(u)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,email,username,display_name,avatar_path,
		user_type,status,is_instance_admin,is_email_guest,created_at FROM users WHERE username IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out[u.Username] = u
	}
	return out, rows.Err()
}

// EnsureDefaultSpaces creates #general and #announcements once, on a fresh instance.
func (s *Store) EnsureDefaultSpaces(ctx context.Context, creatorID string) error {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM spaces`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		now := Now()
		defaults := []struct{ slug, name, desc string }{
			{"general", "General", "Everything that does not need its own Space."},
			{"announcements", "Announcements", "Important updates for everyone."},
		}
		for _, d := range defaults {
			spaceID := NewID()
			if _, err := tx.ExecContext(ctx, `INSERT INTO spaces
				(id,slug,name,description,created_by,created_at) VALUES (?,?,?,?,?,?)`,
				spaceID, d.slug, d.name, d.desc, creatorID, now); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO space_members
				(space_id,user_id,role,created_at) VALUES (?,?, 'admin', ?)`,
				spaceID, creatorID, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// Public keys ---------------------------------------------------------------

// RegisterKey stores an armored public key for a user.
func (s *Store) RegisterKey(ctx context.Context, userID, fingerprint, armored, label string) (*PublicKey, error) {
	id := NewID()
	now := Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO user_public_keys
		(id,user_id,fingerprint,public_key_armored,label,created_at) VALUES (?,?,?,?,?,?)`,
		id, userID, strings.ToUpper(strings.TrimSpace(fingerprint)), armored, label, now)
	if err != nil {
		if isUnique(err) {
			return nil, ErrConflict
		}
		return nil, err
	}
	return s.keyByID(ctx, id)
}

func (s *Store) keyByID(ctx context.Context, id string) (*PublicKey, error) {
	row := s.db.QueryRowContext(ctx, `SELECT k.id,k.user_id,u.username,k.fingerprint,
		k.public_key_armored,k.label,k.created_at,k.revoked_at
		FROM user_public_keys k JOIN users u ON u.id = k.user_id WHERE k.id = ?`, id)
	return scanKey(row)
}

func scanKey(row chainScanner) (*PublicKey, error) {
	var k PublicKey
	var revoked sql.NullString
	if err := row.Scan(&k.ID, &k.UserID, &k.Username, &k.Fingerprint, &k.Armored,
		&k.Label, &k.CreatedAt, &revoked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if revoked.Valid {
		k.RevokedAt = &revoked.String
	}
	return &k, nil
}

// ListKeys returns a user's keys including revoked ones.
func (s *Store) ListKeys(ctx context.Context, userID string) ([]PublicKey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT k.id,k.user_id,u.username,k.fingerprint,
		k.public_key_armored,k.label,k.created_at,k.revoked_at
		FROM user_public_keys k JOIN users u ON u.id = k.user_id
		WHERE k.user_id = ? ORDER BY k.created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PublicKey{}
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *k)
	}
	return out, rows.Err()
}

// ListKeysByUsername returns public keys for any user (public information).
func (s *Store) ListKeysByUsername(ctx context.Context, username string) ([]PublicKey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT k.id,k.user_id,u.username,k.fingerprint,
		k.public_key_armored,k.label,k.created_at,k.revoked_at
		FROM user_public_keys k JOIN users u ON u.id = k.user_id
		WHERE u.username = ? AND k.revoked_at IS NULL ORDER BY k.created_at DESC`,
		strings.ToLower(username))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PublicKey{}
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *k)
	}
	return out, rows.Err()
}

// ActiveKeysForSpace returns recipients: active keys of Space members.
func (s *Store) ActiveKeysForSpace(ctx context.Context, spaceID string) ([]PublicKey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT k.id,k.user_id,u.username,k.fingerprint,
		k.public_key_armored,k.label,k.created_at,k.revoked_at
		FROM user_public_keys k
		JOIN users u ON u.id = k.user_id
		JOIN space_members m ON m.user_id = k.user_id
		WHERE m.space_id = ? AND k.revoked_at IS NULL AND u.user_type = 'human'
		AND u.is_email_guest = 0
		ORDER BY u.username, k.created_at`, spaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PublicKey{}
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *k)
	}
	return out, rows.Err()
}

// RevokeKey marks a key revoked if the caller owns it.
func (s *Store) RevokeKey(ctx context.Context, userID, keyID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE user_public_keys SET revoked_at = ?
		WHERE id = ? AND user_id = ? AND revoked_at IS NULL`, Now(), keyID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// KeyByFingerprint looks up an active key.
func (s *Store) KeyByFingerprint(ctx context.Context, fingerprint string) (*PublicKey, error) {
	row := s.db.QueryRowContext(ctx, `SELECT k.id,k.user_id,u.username,k.fingerprint,
		k.public_key_armored,k.label,k.created_at,k.revoked_at
		FROM user_public_keys k JOIN users u ON u.id = k.user_id
		WHERE k.fingerprint = ?`, strings.ToUpper(strings.TrimSpace(fingerprint)))
	return scanKey(row)
}

func isUnique(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") || strings.Contains(msg, "constraint failed")
}
