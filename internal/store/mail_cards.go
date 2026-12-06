package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// CreateMailCard stores the stream-visible metadata for an email sent from Relay.
func (s *Store) CreateMailCard(ctx context.Context, postID, commentID *string, userID string, to, cc []string, bccCount int, subject, body string) (*EmailCard, error) {
	if (postID == nil) == (commentID == nil) {
		return nil, invalid("exactly one of post_id/comment_id is required")
	}
	id := NewID()
	now := Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO mail_cards
		(id,post_id,comment_id,created_by,to_json,cc_json,bcc_count,subject,body_md,status,
		 outbox_ids_json,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?, 'queued', '[]', ?,?)`,
		id, postID, commentID, userID, jsonArray(to), jsonArray(cc), bccCount, subject, body, now, now)
	if err != nil {
		return nil, err
	}
	return s.GetMailCard(ctx, id)
}

// CreateMailDraftCard stores an agent-prepared draft. Bcc addresses stay
// server-side; only their count is exposed on the card.
func (s *Store) CreateMailDraftCard(ctx context.Context, postID, commentID *string, userID string,
	to, cc, bcc []string, subject, body string) (*EmailCard, error) {
	if (postID == nil) == (commentID == nil) {
		return nil, invalid("exactly one of post_id/comment_id is required")
	}
	id := NewID()
	now := Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO mail_cards
		(id,post_id,comment_id,created_by,to_json,cc_json,bcc_json,bcc_count,subject,body_md,status,
		 draft,outbox_ids_json,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?, 'queued', 1, '[]', ?,?)`,
		id, postID, commentID, userID, jsonArray(to), jsonArray(cc), jsonArray(bcc), len(bcc),
		subject, body, now, now)
	if err != nil {
		return nil, err
	}
	return s.GetMailCard(ctx, id)
}

// GetMailCard returns one card with author metadata.
func (s *Store) GetMailCard(ctx context.Context, id string) (*EmailCard, error) {
	row := s.db.QueryRowContext(ctx, mailCardSelect+` WHERE c.id = ?`, id)
	return scanMailCard(row)
}

const mailCardSelect = `SELECT c.id,c.post_id,c.comment_id,c.created_by,u.username,
	u.display_name,u.user_type,u.avatar_path,c.to_json,c.cc_json,c.bcc_count,
	c.subject,c.body_md,c.status,c.draft,c.created_at,c.updated_at
	FROM mail_cards c JOIN users u ON u.id = c.created_by`

func scanMailCard(row chainScanner) (*EmailCard, error) {
	var c EmailCard
	var postID, commentID, avatar sql.NullString
	var to, cc string
	var draft int
	if err := row.Scan(&c.ID, &postID, &commentID, &c.CreatedBy.ID, &c.CreatedBy.Username,
		&c.CreatedBy.DisplayName, &c.CreatedBy.UserType, &avatar, &to, &cc,
		&c.BccCount, &c.Subject, &c.BodyMD, &c.Status, &draft, &c.CreatedAt, &c.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	c.Draft = draft == 1
	if c.Draft {
		c.Status = "draft"
	}
	if postID.Valid {
		c.PostID = &postID.String
	}
	if commentID.Valid {
		c.CommentID = &commentID.String
	}
	if avatar.Valid && avatar.String != "" {
		url := "/api/v1/users/" + c.CreatedBy.Username + "/avatar"
		c.CreatedBy.AvatarURL = &url
	}
	_ = json.Unmarshal([]byte(to), &c.To)
	_ = json.Unmarshal([]byte(cc), &c.Cc)
	if c.To == nil {
		c.To = []string{}
	}
	if c.Cc == nil {
		c.Cc = []string{}
	}
	return &c, nil
}

// SetMailCardOutbox records the outbox rows belonging to a card.
func (s *Store) SetMailCardOutbox(ctx context.Context, cardID string, ids []string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mail_cards SET outbox_ids_json = ?, draft = 0,
		status = 'queued', updated_at = ? WHERE id = ?`, jsonArray(ids), Now(), cardID)
	return err
}

// UpdateMailDraftCard edits a draft's visible envelope and body. Bcc is passed
// only when the caller intends to replace it; nil preserves the stored value.
func (s *Store) UpdateMailDraftCard(ctx context.Context, cardID string, to, cc, bcc []string, subject, body string) (*EmailCard, error) {
	if bcc == nil {
		existing, err := s.MailCardBcc(ctx, cardID)
		if err != nil {
			return nil, err
		}
		bcc = existing
	}
	res, err := s.db.ExecContext(ctx, `UPDATE mail_cards SET to_json = ?, cc_json = ?, bcc_json = ?,
		bcc_count = ?, subject = ?, body_md = ?, updated_at = ?
		WHERE id = ? AND draft = 1`,
		jsonArray(to), jsonArray(cc), jsonArray(bcc), len(bcc), subject, body, Now(), cardID)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}
	return s.GetMailCard(ctx, cardID)
}

// MailCardBcc returns the server-side Bcc addresses for a draft.
func (s *Store) MailCardBcc(ctx context.Context, cardID string) ([]string, error) {
	var raw string
	if err := s.db.QueryRowContext(ctx, `SELECT bcc_json FROM mail_cards WHERE id = ?`, cardID).
		Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	out := []string{}
	_ = json.Unmarshal([]byte(raw), &out)
	return out, nil
}

// DeleteDraftComment removes an agent-created draft comment without leaving a
// [deleted] tombstone. Returns ErrConflict if someone has already replied.
func (s *Store) DeleteDraftComment(ctx context.Context, commentID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM comments WHERE id = ?
		AND NOT EXISTS (SELECT 1 FROM comments WHERE parent_id = ?)`, commentID, commentID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrConflict
	}
	return nil
}

// DeleteDraftPost removes an agent-created draft post if no comments exist.
func (s *Store) DeleteDraftPost(ctx context.Context, postID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM posts WHERE id = ?
		AND NOT EXISTS (SELECT 1 FROM comments WHERE post_id = ?)`, postID, postID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrConflict
	}
	return nil
}

// DeleteMailCard removes a draft card.
func (s *Store) DeleteMailCard(ctx context.Context, cardID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM mail_cards WHERE id = ? AND draft = 1`, cardID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// RefreshMailCardStatus recomputes queued/sent/failed from the outbox.
func (s *Store) RefreshMailCardStatus(ctx context.Context, cardID string) (*EmailCard, error) {
	var raw string
	var draft int
	if err := s.db.QueryRowContext(ctx, `SELECT outbox_ids_json, draft FROM mail_cards WHERE id = ?`,
		cardID).Scan(&raw, &draft); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if draft == 1 {
		return s.GetMailCard(ctx, cardID)
	}
	var ids []string
	_ = json.Unmarshal([]byte(raw), &ids)
	status := "queued"
	if len(ids) > 0 {
		queued, sent, failed := 0, 0, 0
		for _, id := range ids {
			var st string
			if err := s.db.QueryRowContext(ctx, `SELECT status FROM mail_outbox WHERE id = ?`, id).
				Scan(&st); err != nil {
				continue
			}
			switch st {
			case "sent":
				sent++
			case "failed", "dead":
				failed++
			default:
				queued++
			}
		}
		switch {
		case queued > 0:
			status = "queued"
		case failed > 0:
			status = "failed"
		case sent == len(ids):
			status = "sent"
		}
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE mail_cards SET status = ?, updated_at = ? WHERE id = ?`,
		status, Now(), cardID); err != nil {
		return nil, err
	}
	return s.GetMailCard(ctx, cardID)
}

// queryMailCards loads cards for a set of post/comment ids.
func (s *Store) queryMailCards(ctx context.Context, column, ph string, args []any) (map[string]*EmailCard, error) {
	rows, err := s.db.QueryContext(ctx, mailCardSelect+` WHERE c.`+column+` IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*EmailCard{}
	for rows.Next() {
		c, err := scanMailCard(rows)
		if err != nil {
			return nil, err
		}
		key := ""
		if c.PostID != nil {
			key = *c.PostID
		} else if c.CommentID != nil {
			key = *c.CommentID
		}
		if key != "" {
			out[key] = c
		}
	}
	return out, rows.Err()
}
