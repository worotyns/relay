package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Event is a persisted realtime event. Payload never contains Vault content.
type Event struct {
	ID        int64           `json:"event_id"`
	Type      string          `json:"type"`
	SpaceID   *string         `json:"space_id,omitempty"`
	ActorID   *string         `json:"actor_id,omitempty"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt string          `json:"created_at"`
}

// EmitEvent persists an event for replay.
func (s *Store) EmitEvent(ctx context.Context, eventType, spaceID, actorID string, payload any) (*Event, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	now := Now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO events
		(event_type,space_id,actor_id,payload_json,created_at) VALUES (?,?,?,?,?)`,
		eventType, nullString(spaceID), nullString(actorID), string(raw), now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &Event{
		ID:        id,
		Type:      eventType,
		SpaceID:   optString(spaceID),
		ActorID:   optString(actorID),
		Payload:   raw,
		CreatedAt: now,
	}, nil
}

// EventsAfter returns up to limit events with id greater than afterID.
func (s *Store) EventsAfter(ctx context.Context, afterID int64, limit int) ([]Event, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,event_type,space_id,actor_id,payload_json,created_at
		FROM events WHERE id > ? ORDER BY id ASC LIMIT ?`, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		var space, actor sql.NullString
		var payload string
		if err := rows.Scan(&e.ID, &e.Type, &space, &actor, &payload, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.SpaceID = nullableString(space)
		e.ActorID = nullableString(actor)
		e.Payload = []byte(payload)
		out = append(out, e)
	}
	return out, rows.Err()
}

// CleanupEvents trims the event log.
func (s *Store) CleanupEvents(ctx context.Context, olderThanHours int) (int64, error) {
	if olderThanHours <= 0 {
		olderThanHours = 24 * 7
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM events WHERE created_at < ?`,
		FormatTime(time.Now().Add(-time.Duration(olderThanHours)*time.Hour)))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Idempotency ---------------------------------------------------------------

// IdempotentResponse is a stored response for replay.
type IdempotentResponse struct {
	Status int
	Body   string
}

// GetIdempotent returns a stored response for a key.
func (s *Store) GetIdempotent(ctx context.Context, key, userID, method, path string) (*IdempotentResponse, error) {
	var r IdempotentResponse
	err := s.db.QueryRowContext(ctx, `SELECT response_status,response_json FROM idempotency_keys
		WHERE key = ? AND user_id = ? AND method = ? AND path = ?`,
		key, userID, method, path).Scan(&r.Status, &r.Body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// SaveIdempotent stores a response for later replay.
func (s *Store) SaveIdempotent(ctx context.Context, key, userID, method, path string, status int, body string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO idempotency_keys
		(key,user_id,method,path,response_status,response_json,created_at)
		VALUES (?,?,?,?,?,?,?) ON CONFLICT(key) DO NOTHING`,
		key, userID, method, path, status, body, Now())
	return err
}

// CleanupIdempotency removes old keys.
func (s *Store) CleanupIdempotency(ctx context.Context, olderThanHours int) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM idempotency_keys
		WHERE created_at < ?`, FormatTime(time.Now().Add(-time.Duration(olderThanHours)*time.Hour)))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nullableString(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	return &ns.String
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := []byte{}
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}
