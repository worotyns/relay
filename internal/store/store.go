// Package store contains all SQLite queries and domain records. It is the only
// package that talks SQL, which keeps transactions and permission checks coherent.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// Sentinel errors mapped to HTTP status codes by the server.
var (
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("forbidden")
	ErrConflict  = errors.New("conflict")
	ErrInvalid   = errors.New("invalid")
)

// Store is a thin repository over the shared database handle.
type Store struct {
	db *sql.DB
}

// New returns a Store. Caller owns the database handle.
func New(db *sql.DB) *Store { return &Store{db: db} }

// DB exposes the handle for diagnostics and workers.
func (s *Store) DB() *sql.DB { return s.db }

// Tx runs fn in a transaction, rolling back on error.
func (s *Store) Tx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Scan helpers ---------------------------------------------------------------

type chainScanner interface {
	Scan(dest ...any) error
}

func scanUser(row chainScanner) (*User, error) {
	var u User
	var admin, guest int
	err := row.Scan(&u.ID, &u.Email, &u.Username, &u.DisplayName, &u.AvatarPath,
		&u.UserType, &u.Status, &admin, &guest, &u.CreatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	u.IsInstanceAdmin = admin == 1
	u.IsEmailGuest = guest == 1
	if u.IsEmailGuest {
		// Expose a distinct author type without changing the users table CHECK
		// constraint. Guests can never authenticate regardless of this value.
		u.UserType = "guest"
	}
	return &u, nil
}

func (u *User) Author() *Author {
	if u == nil {
		return nil
	}
	a := &Author{
		ID:          u.ID,
		Username:    u.Username,
		DisplayName: u.DisplayName,
		UserType:    u.UserType,
	}
	if u.AvatarPath != nil && *u.AvatarPath != "" {
		url := "/api/v1/users/" + u.Username + "/avatar"
		a.AvatarURL = &url
	}
	return a
}

func scanAuthor(row chainScanner) (*Author, error) {
	var a Author
	var avatar sql.NullString
	if err := row.Scan(&a.ID, &a.Username, &a.DisplayName, &a.UserType, &avatar); err != nil {
		return nil, err
	}
	if avatar.Valid && avatar.String != "" {
		url := "/api/v1/users/" + a.Username + "/avatar"
		a.AvatarURL = &url
	}
	return &a, nil
}

func (s *Store) userByID(ctx context.Context, id string) (*User, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,email,username,display_name,avatar_path,
		user_type,status,is_instance_admin,is_email_guest,created_at FROM users WHERE id = ?`, id)
	return scanUser(row)
}

func validRole(role string) bool {
	switch role {
	case "admin", "member", "readonly":
		return true
	}
	return false
}

func jsonArray(values []string) string {
	if values == nil {
		values = []string{}
	}
	b, _ := json.Marshal(values)
	return string(b)
}

func jsonObject(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}
