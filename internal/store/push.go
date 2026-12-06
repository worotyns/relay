package store

import (
	"context"
	"encoding/json"
	"strings"
)

// PushSubscription is a Web Push endpoint registration.
type PushSubscription struct {
	ID         string  `json:"id"`
	UserID     string  `json:"user_id"`
	Endpoint   string  `json:"endpoint"`
	P256DH     string  `json:"p256dh"`
	Auth       string  `json:"auth"`
	UserAgent  string  `json:"user_agent"`
	CreatedAt  string  `json:"created_at"`
	LastUsedAt *string `json:"last_used_at,omitempty"`
}

// SavePushSubscription upserts by endpoint.
func (s *Store) SavePushSubscription(ctx context.Context, userID, endpoint, p256dh, auth, ua string) error {
	if strings.TrimSpace(endpoint) == "" || p256dh == "" || auth == "" {
		return invalid("endpoint, p256dh and auth are required")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO push_subscriptions
		(id,user_id,endpoint,p256dh,auth,user_agent,created_at)
		VALUES (?,?,?,?,?,?,?)
		ON CONFLICT(endpoint) DO UPDATE SET user_id = excluded.user_id,
		p256dh = excluded.p256dh, auth = excluded.auth, user_agent = excluded.user_agent`,
		NewID(), userID, endpoint, p256dh, auth, ua, Now())
	return err
}

// DeletePushSubscription removes an endpoint owned by the caller.
func (s *Store) DeletePushSubscription(ctx context.Context, userID, endpoint string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM push_subscriptions
		WHERE endpoint = ? AND user_id = ?`, endpoint, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListPushSubscriptions returns all endpoints for a user.
func (s *Store) ListPushSubscriptions(ctx context.Context, userID string) ([]PushSubscription, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,user_id,endpoint,p256dh,auth,user_agent,
		created_at,last_used_at FROM push_subscriptions WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PushSubscription{}
	for rows.Next() {
		var p PushSubscription
		if err := rows.Scan(&p.ID, &p.UserID, &p.Endpoint, &p.P256DH, &p.Auth,
			&p.UserAgent, &p.CreatedAt, &p.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeletePushSubscriptionByEndpoint is used when a push service reports 404/410.
func (s *Store) DeletePushSubscriptionByEndpoint(ctx context.Context, endpoint string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE endpoint = ?`, endpoint)
	return err
}

// MarkPushUsed records a successful delivery.
func (s *Store) MarkPushUsed(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE push_subscriptions SET last_used_at = ? WHERE id = ?`,
		Now(), id)
	return err
}

// NotificationPrefs is per-user push policy.
type NotificationPrefs struct {
	Mentions       bool     `json:"mentions"`
	Replies        bool     `json:"replies"`
	AgentResponses bool     `json:"agent_responses"`
	Email          bool     `json:"email"`
	Watch          bool     `json:"watch"`
	MutedSpaces    []string `json:"muted_spaces,omitempty"`
}

// DefaultNotificationPrefs enables mentions, replies and agent responses. Email
// is opt-in so an existing instance never starts sending mail unexpectedly.
func DefaultNotificationPrefs() NotificationPrefs {
	return NotificationPrefs{Mentions: true, Replies: true, AgentResponses: true, Watch: true}
}

// ReadNotificationPrefs parses a user's preferences.
func ReadNotificationPrefs(raw string) NotificationPrefs {
	p := DefaultNotificationPrefs()
	if raw == "" || raw == "{}" {
		return p
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return p
	}
	if v, ok := m["mentions"].(bool); ok {
		p.Mentions = v
	}
	if v, ok := m["replies"].(bool); ok {
		p.Replies = v
	}
	if v, ok := m["agent_responses"].(bool); ok {
		p.AgentResponses = v
	}
	if v, ok := m["email"].(bool); ok {
		p.Email = v
	}
	if v, ok := m["watch"].(bool); ok {
		p.Watch = v
	}
	if v, ok := m["muted_spaces"].([]any); ok {
		for _, s := range v {
			if str, ok := s.(string); ok {
				p.MutedSpaces = append(p.MutedSpaces, str)
			}
		}
	}
	return p
}
