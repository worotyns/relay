package mail

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"log/slog"
	"mime"
	"net"
	netmail "net/mail"
	"net/smtp"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/worotyns/relay/internal/config"
	"github.com/worotyns/relay/internal/store"
)

// Sender delivers one raw RFC 5322 message. Tests replace it with a fake.
type Sender interface {
	Send(ctx context.Context, from, to string, msg []byte) error
}

type smtpSender struct {
	cfg config.SMTPConfig
	log *slog.Logger
}

func newSMTPSender(cfg *config.Config, log *slog.Logger) Sender {
	return &smtpSender{cfg: cfg.SMTP, log: log}
}

func (s *smtpSender) Send(ctx context.Context, from, to string, msg []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.cfg.Host == "" {
		return fmt.Errorf("smtp is not configured")
	}
	from = bareAddress(from)
	to = bareAddress(to)
	addr := net.JoinHostPort(s.cfg.Host, fmt.Sprintf("%d", s.cfg.Port))
	var auth smtp.Auth
	if s.cfg.Username != "" {
		auth = smtp.PlainAuth("", s.cfg.Username, s.cfg.Password, s.cfg.Host)
	}
	if s.cfg.Port == 465 {
		return sendImplicitTLS(addr, s.cfg.Host, auth, from, to, msg)
	}
	// net/smtp upgrades to STARTTLS when the server advertises it; a custom
	// DialContext-less SendMail cannot be cancelled, so the worker also bounds
	// retries with its own scheduling.
	return smtp.SendMail(addr, auth, from, []string{to}, msg)
}

func sendImplicitTLS(addr, host string, auth smtp.Auth, from, to string, msg []byte) error {
	conn, err := tls.Dial("tcp", addr, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	if err != nil {
		return err
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if auth != nil {
		if err := c.Auth(auth); err != nil {
			return err
		}
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// NotifyKind selects the user preference that gates a notification.
type NotifyKind string

const (
	NotifyMention NotifyKind = "mention"
	NotifyReply   NotifyKind = "reply"
	NotifyWatch   NotifyKind = "watch"
)

func (s *Service) shouldEmail(ctx context.Context, user *store.User, kind NotifyKind, spaceSlug string) bool {
	if user == nil || user.Status != "active" || user.UserType == "agent" {
		return false
	}
	if user.IsEmailGuest {
		return true
	}
	raw, err := s.store.NotifyPrefs(ctx, user.ID)
	if err != nil {
		return false
	}
	p := store.ReadNotificationPrefs(raw)
	if !p.Email {
		return false
	}
	for _, muted := range p.MutedSpaces {
		if strings.EqualFold(muted, spaceSlug) {
			return false
		}
	}
	switch kind {
	case NotifyMention:
		return p.Mentions
	case NotifyReply:
		return p.Replies
	case NotifyWatch:
		return p.Watch
	}
	return false
}

// notifyUser enqueues one email if the user's preferences allow it.
func (s *Service) notifyUser(ctx context.Context, user *store.User, kind NotifyKind, post *store.Post, comment *store.Comment) error {
	if !s.cfg.Mail.Outbound.Enabled || s.sender == nil {
		return nil
	}
	if user == nil || user.Email == "" || user.UserType == "agent" {
		return nil
	}
	if !s.shouldEmail(ctx, user, kind, post.Space.Slug) {
		return nil
	}
	msg, err := s.composeNotification(ctx, user, post, comment)
	if err != nil {
		return err
	}
	if _, err := s.store.EnqueueMailOutbox(ctx, msg); err != nil {
		return err
	}
	// Remember our own Message-ID so a guest reply resolves back to this
	// thread even when they answer the notification, not the original email.
	if id := messageIDFromHeaders(msg.HeadersJSON); id != "" {
		postID := post.ID
		var commentID *string
		if comment != nil && comment.ID != "" {
			commentID = &comment.ID
		}
		if err := s.store.AddMailThread(ctx, id, &postID, commentID); err != nil {
			s.warn("record outbound mail thread", "message_id", id, "error", err)
		}
	}
	return nil
}

func (s *Service) composeNotification(ctx context.Context, user *store.User, post *store.Post, comment *store.Comment) (store.MailOutbox, error) {
	domain := emailDomain(s.cfg.Mail.Outbound.From)
	if domain == "" {
		domain = emailDomain(s.cfg.Mail.Address)
	}
	if domain == "" {
		domain = "relay.local"
	}
	slug := post.Space.Slug
	subject := notificationSubject(ctx, s, post, comment)
	messageID := fmt.Sprintf("relay.%s.%s.%s@%s", post.ID, objectID(comment), randomID(), domain)
	replyTo := plusAddress(s.cfg.Mail.Contact, slug)
	if replyTo == "" {
		replyTo = plusAddress(s.cfg.Mail.Address, slug)
	}
	headers := map[string]string{
		"Message-ID":      "<" + messageID + ">",
		"Reply-To":        replyTo,
		"Auto-Submitted":  "auto-generated",
		"X-Relay-Post-Id": post.ID,
	}
	if comment != nil && comment.ID != "" {
		headers["X-Relay-Comment-Id"] = comment.ID
	}
	for key, value := range s.threadHeaders(ctx, post.ID, comment) {
		headers[key] = value
	}
	text := commentBodyForEmail(comment, post)
	htmlBody := renderHTMLNotification(text)
	headersJSON := store.MarshalHeaders(headers)
	return store.MailOutbox{
		UserID:      &user.ID,
		ToEmail:     user.Email,
		Subject:     subject,
		BodyText:    text,
		BodyHTML:    htmlBody,
		HeadersJSON: headersJSON,
	}, nil
}

func objectID(comment *store.Comment) string {
	if comment != nil && comment.ID != "" {
		return comment.ID
	}
	return "post"
}

func notificationSubject(ctx context.Context, s *Service, post *store.Post, comment *store.Comment) string {
	base := ""
	if comment != nil && comment.ParentID != nil {
		if subject, err := s.store.MailSubjectForComment(ctx, *comment.ParentID); err == nil {
			base = subject
		}
	}
	if base == "" {
		if subject, err := s.store.MailSubjectForPost(ctx, post.ID); err == nil {
			base = subject
		}
	}
	if base == "" {
		var prev *store.MailThread
		if comment != nil && comment.ParentID != nil {
			if thread, err := s.store.MailThreadForComment(ctx, *comment.ParentID); err == nil {
				prev = thread
			}
		}
		if prev == nil {
			if thread, err := s.store.LatestMailThreadForPost(ctx, post.ID); err == nil {
				prev = thread
			}
		}
		if prev != nil {
			if subject, err := s.store.MailOutboxSubjectForMessageID(ctx, prev.MessageID); err == nil {
				base = subject
			}
		}
	}
	if base != "" {
		base = strings.TrimSpace(base)
		if comment != nil {
			return replySubject(base)
		}
		return base
	}
	title := firstLine(post.Content)
	if utf8.RuneCountInString(title) > 90 {
		title = string([]rune(title)[:90])
	}
	if title == "" {
		title = "(no subject)"
	}
	if comment != nil {
		return "Re: " + title
	}
	return title
}

func replySubject(subject string) string {
	subject = strings.TrimSpace(subject)
	for {
		lower := strings.ToLower(subject)
		prefix := ""
		for _, candidate := range []string{"re:", "odp:", "aw:", "sv:"} {
			if strings.HasPrefix(lower, candidate) {
				prefix = candidate
				break
			}
		}
		if prefix == "" {
			break
		}
		subject = strings.TrimSpace(subject[len(prefix):])
	}
	if subject == "" {
		return "Re:"
	}
	return "Re: " + subject
}

func messageIDFromHeaders(raw string) string {
	var headers map[string]string
	if json.Unmarshal([]byte(raw), &headers) != nil {
		return ""
	}
	return headers["Message-ID"]
}

func firstLine(s string) string {
	s = strings.TrimSpace(stripMarkdownHeading(s))
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func stripMarkdownHeading(s string) string {
	s = strings.TrimSpace(s)
	for strings.HasPrefix(s, "#") {
		s = strings.TrimSpace(strings.TrimPrefix(s, "#"))
	}
	return s
}

func commentBodyForEmail(comment *store.Comment, post *store.Post) string {
	author := post.Author.DisplayName
	body := post.Content
	if comment != nil {
		author = comment.Author.DisplayName
		body = comment.Content
	}
	_ = author
	return strings.TrimSpace(stripGuestMentions(body))
}

var guestMentionPattern = regexp.MustCompile(`(?i)@mail-[0-9a-f]+\b`)

// Guest usernames are an internal routing detail; never expose them to the
// recipient of a notification.
func stripGuestMentions(body string) string {
	return strings.TrimSpace(guestMentionPattern.ReplaceAllString(body, ""))
}

func renderHTMLNotification(text string) string {
	escaped := html.EscapeString(text)
	escaped = strings.ReplaceAll(escaped, "\n", "<br>")
	return `<div style="font:14px/1.5 system-ui,sans-serif;color:#111">` + escaped + `</div>`
}

// threadHeaders links an outbound message to the guest message being answered.
// Prefer the parent comment's inbound Message-ID so replies stay in the same
// mail thread instead of only sharing a post-level subject.
func (s *Service) threadHeaders(ctx context.Context, postID string, comment *store.Comment) map[string]string {
	var prev *store.MailThread
	if comment != nil && comment.ParentID != nil {
		if thread, err := s.store.MailThreadForComment(ctx, *comment.ParentID); err == nil {
			prev = thread
		}
	}
	if prev == nil {
		if thread, err := s.store.LatestMailThreadForPost(ctx, postID); err == nil {
			prev = thread
		}
	}
	if prev == nil || prev.MessageID == "" {
		return nil
	}
	refs := append([]string{}, prev.References...)
	refs = append(refs, prev.MessageID)
	refs = uniqueMessageIDs(refs)
	parts := make([]string, 0, len(refs))
	for _, id := range refs {
		if id = strings.TrimSpace(id); id != "" {
			parts = append(parts, "<"+id+">")
		}
	}
	headers := map[string]string{"In-Reply-To": "<" + prev.MessageID + ">"}
	if len(parts) > 0 {
		headers["References"] = strings.Join(parts, " ")
	}
	return headers
}

func uniqueMessageIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(strings.Trim(id, "<>"))
		if id == "" || seen[strings.ToLower(id)] {
			continue
		}
		seen[strings.ToLower(id)] = true
		out = append(out, id)
	}
	return out
}

var messageIDHeaderRe = regexp.MustCompile(`<([^>]+)>`)

func headerMessageIDs(value string) []string {
	matches := messageIDHeaderRe.FindAllStringSubmatch(value, -1)
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		if len(match) == 2 {
			out = append(out, match[1])
		}
	}
	return out
}

// buildRawMessage renders a multipart/alternative RFC 5322 message.
func buildRawMessage(from, to, subject, replyTo string, headers map[string]string, text, htmlBody string) []byte {
	boundary := "relay-" + randomID()
	var b strings.Builder
	writeHeader := func(key, value string) {
		value = sanitizeHeader(value)
		if value != "" {
			b.WriteString(key)
			b.WriteString(": ")
			b.WriteString(value)
			b.WriteString("\r\n")
		}
	}
	writeHeader("From", from)
	writeHeader("To", to)
	writeHeader("Subject", encodeSubject(subject))
	writeHeader("Date", time.Now().UTC().Format(time.RFC1123Z))
	writeHeader("MIME-Version", "1.0")
	if headers["X-Relay-Manual"] != "1" {
		writeHeader("Auto-Submitted", "auto-generated")
		writeHeader("Precedence", "bulk")
	}
	writeHeader("Reply-To", replyTo)
	for key, value := range headers {
		switch strings.ToLower(key) {
		case "from", "to", "subject", "date", "mime-version", "auto-submitted", "precedence", "reply-to":
			continue
		}
		writeHeader(key, value)
	}
	writeHeader("Content-Type", `multipart/alternative; boundary="`+boundary+`"`)
	b.WriteString("\r\n")
	b.WriteString("--" + boundary + "\r\n")
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
	b.WriteString(strings.ReplaceAll(text, "\n", "\r\n"))
	b.WriteString("\r\n--" + boundary + "\r\n")
	b.WriteString("Content-Type: text/html; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
	b.WriteString(strings.ReplaceAll(htmlBody, "\n", "\r\n"))
	b.WriteString("\r\n--" + boundary + "--\r\n")
	return []byte(b.String())
}

func encodeSubject(subject string) string {
	for _, r := range subject {
		if r > 127 {
			return mime.QEncoding.Encode("utf-8", subject)
		}
	}
	return subject
}

func sanitizeHeader(value string) string {
	value = strings.ReplaceAll(value, "\r", " ")
	return strings.ReplaceAll(value, "\n", " ")
}

func randomID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func emailDomain(address string) string {
	address = bareAddress(address)
	at := strings.LastIndex(address, "@")
	if at < 0 || at == len(address)-1 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(address[at+1:]))
}

func bareAddress(address string) string {
	address = strings.TrimSpace(address)
	if parsed, err := netmail.ParseAddress(address); err == nil {
		return parsed.Address
	}
	return address
}

func plusAddress(address, slug string) string {
	address = strings.TrimSpace(address)
	at := strings.LastIndex(address, "@")
	if at < 0 || slug == "" {
		return address
	}
	local := address[:at]
	base, _, _ := strings.Cut(local, "+")
	return base + "+" + slug + address[at:]
}

// SendOnce drains the outbox once. Failures are retained with backoff.
func (s *Service) SendOnce(ctx context.Context) (int, error) {
	if !s.cfg.Mail.Outbound.Enabled || s.sender == nil {
		return 0, nil
	}
	if _, err := s.store.RequeueMailOutbox(ctx); err != nil && s.log != nil {
		s.log.Warn("mail outbox requeue", "error", err)
	}
	from := s.cfg.Mail.Outbound.From
	if from == "" {
		from = s.cfg.SMTP.From
	}
	sent := 0
	for {
		if err := ctx.Err(); err != nil {
			return sent, err
		}
		row, err := s.store.ClaimMailOutbox(ctx)
		if err != nil {
			if err == store.ErrNotFound {
				return sent, nil
			}
			return sent, err
		}
		headers := map[string]string{}
		_ = jsonUnmarshalMap(row.HeadersJSON, &headers)
		replyTo := headers["Reply-To"]
		raw := buildRawMessage(from, row.ToEmail, row.Subject, replyTo, headers, row.BodyText, row.BodyHTML)
		if messageID := headers["Message-ID"]; messageID != "" {
			postID, commentID := mailThreadTarget(headers)
			_ = s.store.AddMailThreadWithReferences(ctx, strings.Trim(messageID, "<>"),
				postID, commentID, headerMessageIDs(headers["References"]))
		}
		if err := s.sender.Send(ctx, from, row.ToEmail, raw); err != nil {
			if _, ferr := s.store.FailMailOutbox(ctx, row.ID, err); ferr != nil && s.log != nil {
				s.log.Warn("mail outbox failure record", "error", ferr)
			}
			s.refreshCard(ctx, headers["X-Relay-Mail-Card"])
			if s.log != nil {
				s.log.Warn("mail delivery failed", "to", row.ToEmail, "error", err)
			}
			continue
		}
		if err := s.store.CompleteMailOutbox(ctx, row.ID); err != nil {
			return sent, err
		}
		s.refreshCard(ctx, headers["X-Relay-Mail-Card"])
		sent++
	}
}

// mailThreadTarget extracts the internal post/comment ids from notification
// headers so replies to the sent Message-ID route back to the same thread.
func mailThreadTarget(headers map[string]string) (*string, *string) {
	var postID, commentID *string
	if v := headers["X-Relay-Post-Id"]; v != "" {
		postID = &v
	}
	if v := headers["X-Relay-Comment-Id"]; v != "" {
		commentID = &v
	}
	return postID, commentID
}

func jsonUnmarshalMap(raw string, dst *map[string]string) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return json.Unmarshal([]byte(raw), dst)
}

func (s *Service) refreshCard(ctx context.Context, cardID string) {
	if cardID == "" {
		return
	}
	card, err := s.store.RefreshMailCardStatus(ctx, cardID)
	if err != nil {
		if s.log != nil {
			s.log.Warn("refresh mail card", "card_id", cardID, "error", err)
		}
		return
	}
	if s.events != nil {
		_, _ = s.events.Emit(ctx, "mail.updated", "", "", map[string]any{
			"card_id": card.ID, "status": card.Status,
			"post_id": card.PostID, "comment_id": card.CommentID,
		})
	}
}
