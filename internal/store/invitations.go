package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// Invitation is a pending email invite with optional Space memberships.
type Invitation struct {
	ID         string   `json:"id"`
	Email      string   `json:"email"`
	InviterID  string   `json:"inviter_id"`
	SpaceSlugs []string `json:"space_slugs"`
	CreatedAt  string   `json:"created_at"`
	ExpiresAt  string   `json:"expires_at"`
	AcceptedAt *string  `json:"accepted_at,omitempty"`
}

// CreateInvitation records a pending invite.
func (s *Store) CreateInvitation(ctx context.Context, email, inviterID string, spaceSlugs []string, expiresAt string) (*Invitation, error) {
	if email == "" || inviterID == "" {
		return nil, invalid("email and inviter are required")
	}
	encoded, _ := json.Marshal(spaceSlugs)
	id := NewID()
	now := Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO invitations
		(id,email,inviter_id,space_slugs_json,created_at,expires_at)
		VALUES (?,?,?,?,?,?)`, id, email, inviterID, string(encoded), now, expiresAt)
	if err != nil {
		return nil, err
	}
	return &Invitation{ID: id, Email: email, InviterID: inviterID, SpaceSlugs: spaceSlugs, CreatedAt: now, ExpiresAt: expiresAt}, nil
}

// AcceptPendingInvitations applies all live invites for an email and marks them
// accepted. Existing memberships are preserved.
func (s *Store) AcceptPendingInvitations(ctx context.Context, userID, email string) (int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,space_slugs_json FROM invitations
		WHERE email = ? AND accepted_at IS NULL AND expires_at > ?`, email, Now())
	if err != nil {
		return 0, err
	}
	type pending struct {
		id  string
		raw string
	}
	items := []pending{}
	for rows.Next() {
		var item pending
		if err := rows.Scan(&item.id, &item.raw); err != nil {
			rows.Close()
			return 0, err
		}
		items = append(items, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(items) == 0 {
		return 0, nil
	}
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		now := Now()
		for _, item := range items {
			var slugs []string
			_ = json.Unmarshal([]byte(item.raw), &slugs)
			for _, slug := range slugs {
				var spaceID string
				err := tx.QueryRowContext(ctx, `SELECT id FROM spaces
					WHERE slug = ? AND archived_at IS NULL`, slug).Scan(&spaceID)
				if errors.Is(err, sql.ErrNoRows) {
					continue
				}
				if err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO space_members
					(space_id,user_id,role,created_at) VALUES (?,?, 'member', ?)`,
					spaceID, userID, now); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `UPDATE invitations SET accepted_at = ? WHERE id = ?`,
				now, item.id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return len(items), nil
}
