package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// MailAccount is the durable IMAP/POP3 cursor for one configured mailbox.
type MailAccount struct {
	ID              string  `json:"id"`
	Kind            string  `json:"kind"`
	Host            string  `json:"host"`
	Port            int     `json:"port"`
	Username        string  `json:"username"`
	Mailbox         string  `json:"mailbox"`
	LastUIDValidity uint32  `json:"last_uidvalidity"`
	LastUID         uint32  `json:"last_uid"`
	LastUIDL        string  `json:"-"`
	LastPollAt      *string `json:"last_poll_at,omitempty"`
	LastError       *string `json:"last_error,omitempty"`
	CreatedAt       string  `json:"created_at"`
}

// MailMessage records one inbound message and what it produced.
type MailMessage struct {
	ID          string  `json:"id"`
	MessageID   string  `json:"message_id"`
	AccountID   *string `json:"account_id,omitempty"`
	UID         string  `json:"uid"`
	FromEmail   string  `json:"from_email"`
	Subject     string  `json:"subject"`
	SpaceID     *string `json:"space_id,omitempty"`
	PostID      *string `json:"post_id,omitempty"`
	CommentID   *string `json:"comment_id,omitempty"`
	Status      string  `json:"status"`
	Reason      string  `json:"reason"`
	ReceivedAt  string  `json:"received_at"`
	ProcessedAt *string `json:"processed_at,omitempty"`
}

// MailThread maps an outbound (or inbound) Message-ID to a thread target.
type MailThread struct {
	MessageID  string   `json:"message_id"`
	PostID     *string  `json:"post_id,omitempty"`
	CommentID  *string  `json:"comment_id,omitempty"`
	References []string `json:"references,omitempty"`
	CreatedAt  string   `json:"created_at"`
}

// MailOutbox is a durable notification email.
type MailOutbox struct {
	ID          string  `json:"id"`
	UserID      *string `json:"user_id,omitempty"`
	ToEmail     string  `json:"to_email"`
	Subject     string  `json:"subject"`
	BodyText    string  `json:"body_text"`
	BodyHTML    string  `json:"body_html"`
	HeadersJSON string  `json:"headers_json"`
	Status      string  `json:"status"`
	Attempts    int     `json:"attempts"`
	AvailableAt string  `json:"available_at"`
	LastError   *string `json:"last_error,omitempty"`
	CreatedAt   string  `json:"created_at"`
}

// MailQuarantine is a message that was deliberately not posted.
type MailQuarantine struct {
	ID        string `json:"id"`
	MessageID string `json:"message_id"`
	FromEmail string `json:"from_email"`
	Subject   string `json:"subject"`
	Reason    string `json:"reason"`
	RawRef    string `json:"-"`
	CreatedAt string `json:"created_at"`
}

// MailStats summarizes queues for diagnostics.
type MailStats struct {
	Processed   int `json:"processed"`
	Failed      int `json:"failed"`
	Quarantined int `json:"quarantined"`
	Outbox      int `json:"outbox"`
	OutboxSent  int `json:"outbox_sent"`
	OutboxDead  int `json:"outbox_failed"`
}

// EnsureMailAccount returns the cursor row for a configured mailbox.
func (s *Store) EnsureMailAccount(ctx context.Context, kind, host string, port int, username, mailbox string) (*MailAccount, error) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	mailbox = strings.TrimSpace(mailbox)
	if mailbox == "" {
		mailbox = "INBOX"
	}
	if kind != "imap" && kind != "pop3" {
		return nil, invalid("mail account kind must be imap or pop3")
	}
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM mail_accounts
		WHERE kind = ? AND host = ? AND username = ? AND mailbox = ?`,
		kind, host, username, mailbox).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		id = NewID()
		_, err = s.db.ExecContext(ctx, `INSERT INTO mail_accounts
			(id,kind,host,port,username,mailbox,created_at) VALUES (?,?,?,?,?,?,?)`,
			id, kind, host, port, username, mailbox, Now())
		if err != nil && !isUnique(err) {
			return nil, err
		}
		if err != nil {
			if err := s.db.QueryRowContext(ctx, `SELECT id FROM mail_accounts
				WHERE kind = ? AND host = ? AND username = ? AND mailbox = ?`,
				kind, host, username, mailbox).Scan(&id); err != nil {
				return nil, err
			}
		}
	} else if err != nil {
		return nil, err
	}
	return s.MailAccountByID(ctx, id)
}

// MailAccountByID returns one cursor row.
func (s *Store) MailAccountByID(ctx context.Context, id string) (*MailAccount, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,kind,host,port,username,mailbox,
		last_uidvalidity,last_uid,last_uidl,last_poll_at,last_error,created_at
		FROM mail_accounts WHERE id = ?`, id)
	var a MailAccount
	var pollAt, lastErr sql.NullString
	if err := row.Scan(&a.ID, &a.Kind, &a.Host, &a.Port, &a.Username, &a.Mailbox,
		&a.LastUIDValidity, &a.LastUID, &a.LastUIDL, &pollAt, &lastErr, &a.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if pollAt.Valid {
		a.LastPollAt = &pollAt.String
	}
	if lastErr.Valid {
		a.LastError = &lastErr.String
	}
	return &a, nil
}

// SaveMailCursor advances the mailbox cursor after a successful poll.
func (s *Store) SaveMailCursor(ctx context.Context, id string, uidvalidity, uid uint32, lastUIDL string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mail_accounts SET last_uidvalidity = ?,
		last_uid = ?, last_uidl = ?, last_poll_at = ?, last_error = NULL WHERE id = ?`,
		uidvalidity, uid, lastUIDL, Now(), id)
	return err
}

// ClearMailAccountError forgets a stale inbound poll error after a successful
// fetch or connection test.
func (s *Store) ClearMailAccountError(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mail_accounts SET last_error = NULL WHERE id = ?`, id)
	return err
}

// SetMailAccountError records poll failure details for diagnostics.
func (s *Store) SetMailAccountError(ctx context.Context, id string, cause error) error {
	msg := ""
	if cause != nil {
		msg = cause.Error()
		if len(msg) > 2000 {
			msg = msg[:2000]
		}
	}
	_, err := s.db.ExecContext(ctx, `UPDATE mail_accounts SET last_poll_at = ?,
		last_error = ? WHERE id = ?`, Now(), nullString(msg), id)
	return err
}

// MailMessageExists reports whether a Message-ID was already handled.
func (s *Store) MailMessageExists(ctx context.Context, messageID string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mail_messages WHERE message_id = ?`,
		normalizeStoreMessageID(messageID)).Scan(&n)
	return n > 0, err
}

// CreateMailMessage inserts the processed marker. A duplicate is a no-op.
func (s *Store) CreateMailMessage(ctx context.Context, in MailMessage) (bool, error) {
	in.MessageID = normalizeStoreMessageID(in.MessageID)
	if in.MessageID == "" || in.FromEmail == "" {
		return false, invalid("message_id and from_email are required")
	}
	if in.ID == "" {
		in.ID = NewID()
	}
	if in.AccountID != nil && *in.AccountID == "" {
		in.AccountID = nil
	}
	if in.Status == "" {
		in.Status = "processed"
	}
	now := Now()
	if in.ReceivedAt == "" {
		in.ReceivedAt = now
	}
	if in.ProcessedAt == nil && in.Status == "processed" {
		in.ProcessedAt = &now
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO mail_messages
		(id,message_id,account_id,uid,from_email,subject,space_id,post_id,comment_id,
		 status,reason,received_at,processed_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(message_id) DO NOTHING`,
		in.ID, in.MessageID, in.AccountID, in.UID, strings.ToLower(in.FromEmail), in.Subject,
		in.SpaceID, in.PostID, in.CommentID, in.Status, in.Reason, in.ReceivedAt, in.ProcessedAt)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// MarkMailMessage records a processing failure without losing the message row.
func (s *Store) MarkMailMessage(ctx context.Context, messageID, status, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mail_messages SET status = ?, reason = ?,
		processed_at = ? WHERE message_id = ?`,
		status, reason, Now(), normalizeStoreMessageID(messageID))
	return err
}

// DeleteMailMessage removes a marker so a quarantined message can be retried.
func (s *Store) DeleteMailMessage(ctx context.Context, messageID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM mail_messages WHERE message_id = ?`,
		normalizeStoreMessageID(messageID))
	return err
}

// AddMailThread maps a Message-ID to a post/comment.
func (s *Store) AddMailThread(ctx context.Context, messageID string, postID, commentID *string) error {
	return s.AddMailThreadWithReferences(ctx, messageID, postID, commentID, nil)
}

// AddMailThreadWithReferences also stores the ancestor Message-IDs so outbound
// replies can carry a full References chain.
func (s *Store) AddMailThreadWithReferences(ctx context.Context, messageID string, postID, commentID *string, references []string) error {
	messageID = normalizeStoreMessageID(messageID)
	if messageID == "" {
		return nil
	}
	refs := normalizeMessageIDs(references)
	encoded, _ := json.Marshal(refs)
	_, err := s.db.ExecContext(ctx, `INSERT INTO mail_threads
		(message_id,post_id,comment_id,references_json,created_at) VALUES (?,?,?,?,?)
		ON CONFLICT(message_id) DO UPDATE SET post_id = excluded.post_id,
		comment_id = excluded.comment_id,
		references_json = CASE WHEN excluded.references_json <> '[]'
			THEN excluded.references_json ELSE mail_threads.references_json END`,
		messageID, postID, commentID, string(encoded), Now())
	return err
}

func normalizeMessageIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		id = normalizeStoreMessageID(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// MailThreadByMessageID resolves a reply target.
func (s *Store) MailThreadByMessageID(ctx context.Context, messageID string) (*MailThread, error) {
	row := s.db.QueryRowContext(ctx, `SELECT message_id,post_id,comment_id,references_json,created_at
		FROM mail_threads WHERE message_id = ?`, normalizeStoreMessageID(messageID))
	var t MailThread
	var post, comment sql.NullString
	var refs string
	if err := row.Scan(&t.MessageID, &post, &comment, &refs, &t.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if post.Valid {
		t.PostID = &post.String
	}
	if comment.Valid {
		t.CommentID = &comment.String
	}
	_ = json.Unmarshal([]byte(refs), &t.References)
	return &t, nil
}

// MailSubjectForPost returns the subject of the inbound message that created a post.
func (s *Store) MailSubjectForPost(ctx context.Context, postID string) (string, error) {
	var subject string
	err := s.db.QueryRowContext(ctx, `SELECT subject FROM mail_messages
		WHERE post_id = ? AND status = 'processed'
		ORDER BY received_at DESC, rowid DESC LIMIT 1`, postID).Scan(&subject)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return subject, err
}

// MailSubjectForComment returns the subject of the inbound message that created a comment.
func (s *Store) MailSubjectForComment(ctx context.Context, commentID string) (string, error) {
	var subject string
	err := s.db.QueryRowContext(ctx, `SELECT subject FROM mail_messages
		WHERE comment_id = ? AND status = 'processed'
		ORDER BY received_at DESC, rowid DESC LIMIT 1`, commentID).Scan(&subject)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return subject, err
}

// MailOutboxSubjectForMessageID returns the subject used for an outbound message.
func (s *Store) MailOutboxSubjectForMessageID(ctx context.Context, messageID string) (string, error) {
	messageID = normalizeStoreMessageID(messageID)
	var subject string
	err := s.db.QueryRowContext(ctx, `SELECT subject FROM mail_outbox
		WHERE lower(replace(replace(json_extract(headers_json, '$.Message-ID'), '<', ''), '>', '')) = ?
		ORDER BY created_at DESC LIMIT 1`, messageID).Scan(&subject)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return subject, err
}

// MailThreadForComment returns the newest Message-ID mapped to a comment.
func (s *Store) MailThreadForComment(ctx context.Context, commentID string) (*MailThread, error) {
	row := s.db.QueryRowContext(ctx, `SELECT message_id,post_id,comment_id,references_json,created_at
		FROM mail_threads WHERE comment_id = ? ORDER BY created_at DESC, rowid DESC LIMIT 1`, commentID)
	var t MailThread
	var post, comment sql.NullString
	var refs string
	if err := row.Scan(&t.MessageID, &post, &comment, &refs, &t.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if post.Valid {
		t.PostID = &post.String
	}
	if comment.Valid {
		t.CommentID = &comment.String
	}
	_ = json.Unmarshal([]byte(refs), &t.References)
	return &t, nil
}

// LatestMailThreadForPost returns the newest Message-ID mapped to a post.
func (s *Store) LatestMailThreadForPost(ctx context.Context, postID string) (*MailThread, error) {
	row := s.db.QueryRowContext(ctx, `SELECT message_id,post_id,comment_id,references_json,created_at
		FROM mail_threads WHERE post_id = ? ORDER BY created_at DESC, rowid DESC LIMIT 1`, postID)
	var t MailThread
	var post, comment sql.NullString
	var refs string
	if err := row.Scan(&t.MessageID, &post, &comment, &refs, &t.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if post.Valid {
		t.PostID = &post.String
	}
	if comment.Valid {
		t.CommentID = &comment.String
	}
	_ = json.Unmarshal([]byte(refs), &t.References)
	return &t, nil
}

// ListMailOutbox returns recent outbound rows for admin diagnostics.
func (s *Store) ListMailOutbox(ctx context.Context, status string, limit int) ([]MailOutbox, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,user_id,to_email,subject,status,attempts,
		last_error,created_at FROM mail_outbox
		WHERE (? = '' OR status = ?) ORDER BY created_at DESC LIMIT ?`, status, status, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MailOutbox{}
	for rows.Next() {
		var m MailOutbox
		var userID, lastErr sql.NullString
		if err := rows.Scan(&m.ID, &userID, &m.ToEmail, &m.Subject, &m.Status, &m.Attempts,
			&lastErr, &m.CreatedAt); err != nil {
			return nil, err
		}
		if userID.Valid {
			m.UserID = &userID.String
		}
		if lastErr.Valid {
			m.LastError = &lastErr.String
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// EnqueueMailOutbox appends a durable notification email.
func (s *Store) EnqueueMailOutbox(ctx context.Context, in MailOutbox) (*MailOutbox, error) {
	if strings.TrimSpace(in.ToEmail) == "" || strings.TrimSpace(in.Subject) == "" {
		return nil, invalid("to_email and subject are required")
	}
	if in.HeadersJSON == "" {
		in.HeadersJSON = "{}"
	}
	if in.AvailableAt == "" {
		in.AvailableAt = Now()
	}
	if in.ID == "" {
		in.ID = NewID()
	}
	if in.CreatedAt == "" {
		in.CreatedAt = Now()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO mail_outbox
		(id,user_id,to_email,subject,body_text,body_html,headers_json,status,attempts,
		 available_at,created_at)
		VALUES (?,?,?,?,?,?,?, 'queued',0,?,?)`,
		in.ID, in.UserID, strings.ToLower(strings.TrimSpace(in.ToEmail)), in.Subject,
		in.BodyText, in.BodyHTML, in.HeadersJSON, in.AvailableAt, in.CreatedAt)
	if err != nil {
		return nil, err
	}
	return s.MailOutboxByID(ctx, in.ID)
}

// MailOutboxByID returns one queued/sent email.
func (s *Store) MailOutboxByID(ctx context.Context, id string) (*MailOutbox, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,user_id,to_email,subject,body_text,body_html,
		headers_json,status,attempts,available_at,last_error,created_at
		FROM mail_outbox WHERE id = ?`, id)
	return scanMailOutbox(row)
}

func scanMailOutbox(row chainScanner) (*MailOutbox, error) {
	var m MailOutbox
	var userID, lastErr sql.NullString
	if err := row.Scan(&m.ID, &userID, &m.ToEmail, &m.Subject, &m.BodyText, &m.BodyHTML,
		&m.HeadersJSON, &m.Status, &m.Attempts, &m.AvailableAt, &lastErr, &m.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if userID.Valid {
		m.UserID = &userID.String
	}
	if lastErr.Valid {
		m.LastError = &lastErr.String
	}
	return &m, nil
}

// ClaimMailOutbox leases the oldest due email. Only one worker is expected.
func (s *Store) ClaimMailOutbox(ctx context.Context) (*MailOutbox, error) {
	row := s.db.QueryRowContext(ctx, `UPDATE mail_outbox SET status = 'sending',
		attempts = attempts + 1 WHERE id = (SELECT id FROM mail_outbox
		WHERE status = 'queued' AND available_at <= ? ORDER BY created_at ASC LIMIT 1)
		AND status = 'queued'
		RETURNING id,user_id,to_email,subject,body_text,body_html,headers_json,status,
		attempts,available_at,last_error,created_at`, Now())
	m, err := scanMailOutbox(row)
	if errors.Is(err, ErrNotFound) {
		return nil, ErrNotFound
	}
	return m, err
}

// CompleteMailOutbox marks a delivered email.
func (s *Store) CompleteMailOutbox(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mail_outbox SET status = 'sent',
		last_error = NULL WHERE id = ?`, id)
	return err
}

// FailMailOutbox retries with backoff or marks the row failed.
func (s *Store) FailMailOutbox(ctx context.Context, id string, cause error) (bool, error) {
	var attempts int
	if err := s.db.QueryRowContext(ctx, `SELECT attempts FROM mail_outbox WHERE id = ?`,
		id).Scan(&attempts); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, ErrNotFound
		}
		return false, err
	}
	msg := ""
	if cause != nil {
		msg = cause.Error()
		if len(msg) > 2000 {
			msg = msg[:2000]
		}
	}
	if attempts >= 5 {
		_, err := s.db.ExecContext(ctx, `UPDATE mail_outbox SET status = 'failed',
			last_error = ? WHERE id = ?`, nullString(msg), id)
		return false, err
	}
	backoff := time.Duration(1<<min(attempts, 6)) * time.Minute
	_, err := s.db.ExecContext(ctx, `UPDATE mail_outbox SET status = 'queued',
		available_at = ?, last_error = ? WHERE id = ?`,
		FormatTime(time.Now().Add(backoff)), nullString(msg), id)
	return true, err
}

// RequeueMailOutbox recovers rows interrupted by a crash.
func (s *Store) RequeueMailOutbox(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE mail_outbox SET status = 'queued',
		last_error = 'worker restarted' WHERE status = 'sending'`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// MailOutboxStats returns queue depth for diagnostics.
func (s *Store) MailOutboxStats(ctx context.Context) (queued, sent, failed int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN status IN ('queued','sending') THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status = 'sent' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END),0)
		FROM mail_outbox`).Scan(&queued, &sent, &failed)
	return
}

// AddMailQuarantine stores a failed message and a bounded raw copy.
func (s *Store) AddMailQuarantine(ctx context.Context, in MailQuarantine) (*MailQuarantine, error) {
	in.MessageID = normalizeStoreMessageID(in.MessageID)
	if in.MessageID == "" {
		in.MessageID = "unknown-" + NewID()
	}
	if in.Reason == "" {
		in.Reason = "unknown"
	}
	if in.ID == "" {
		in.ID = NewID()
	}
	if in.CreatedAt == "" {
		in.CreatedAt = Now()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO mail_quarantine
		(id,message_id,from_email,subject,reason,raw_ref,created_at)
		VALUES (?,?,?,?,?,?,?)
		ON CONFLICT(message_id) DO UPDATE SET from_email = excluded.from_email,
		subject = excluded.subject, reason = excluded.reason, raw_ref = excluded.raw_ref`,
		in.ID, in.MessageID, strings.ToLower(in.FromEmail), in.Subject, in.Reason,
		in.RawRef, in.CreatedAt)
	if err != nil {
		return nil, err
	}
	return s.MailQuarantineByMessageID(ctx, in.MessageID)
}

// MailQuarantineByMessageID returns one quarantine item.
func (s *Store) MailQuarantineByMessageID(ctx context.Context, messageID string) (*MailQuarantine, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,message_id,from_email,subject,reason,raw_ref,created_at
		FROM mail_quarantine WHERE message_id = ?`, normalizeStoreMessageID(messageID))
	return scanMailQuarantine(row)
}

// MailQuarantineByID returns one quarantine item.
func (s *Store) MailQuarantineByID(ctx context.Context, id string) (*MailQuarantine, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,message_id,from_email,subject,reason,raw_ref,created_at
		FROM mail_quarantine WHERE id = ?`, id)
	return scanMailQuarantine(row)
}

func scanMailQuarantine(row chainScanner) (*MailQuarantine, error) {
	var q MailQuarantine
	if err := row.Scan(&q.ID, &q.MessageID, &q.FromEmail, &q.Subject, &q.Reason,
		&q.RawRef, &q.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &q, nil
}

// ListMailQuarantine returns newest first.
func (s *Store) ListMailQuarantine(ctx context.Context, limit int) ([]MailQuarantine, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,message_id,from_email,subject,reason,raw_ref,created_at
		FROM mail_quarantine ORDER BY created_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MailQuarantine{}
	for rows.Next() {
		q, err := scanMailQuarantine(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *q)
	}
	return out, rows.Err()
}

// DeleteMailQuarantine removes an item by id or message id.
func (s *Store) DeleteMailQuarantine(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM mail_quarantine WHERE id = ? OR message_id = ?`,
		id, normalizeStoreMessageID(id))
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// MailMessageCounts summarizes inbound processing state.
func (s *Store) MailMessageCounts(ctx context.Context) (*MailStats, error) {
	var st MailStats
	err := s.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN status = 'processed' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END),0)
		FROM mail_messages`).Scan(&st.Processed, &st.Failed)
	if err != nil {
		return nil, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mail_quarantine`).
		Scan(&st.Quarantined); err != nil {
		return nil, err
	}
	st.Outbox, st.OutboxSent, st.OutboxDead, err = s.MailOutboxStats(ctx)
	if err != nil {
		return nil, err
	}
	return &st, nil
}

func normalizeStoreMessageID(id string) string {
	id = strings.TrimSpace(id)
	id = strings.TrimPrefix(id, "<")
	id = strings.TrimSuffix(id, ">")
	return strings.ToLower(id)
}

// MarshalHeaders is a small helper for outbound headers_json callers.
func MarshalHeaders(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
