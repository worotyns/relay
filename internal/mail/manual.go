package mail

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/mail"
	"strings"

	"github.com/worotyns/relay/internal/store"
)

// ManualMessage is an email explicitly sent by a Relay user.
type ManualMessage struct {
	User      *store.User
	Space     *store.Space
	PostID    *string
	CommentID *string
	CardID    string
	To        []string
	Cc        []string
	Bcc       []string
	Subject   string
	Body      string
}

// SendManual validates and enqueues one durable outbox row per recipient.
// Cc/Bcc are fan-out copies; Bcc addresses never appear in headers.
func (s *Service) SendManual(ctx context.Context, in ManualMessage) ([]string, error) {
	if !s.cfg.Mail.Outbound.Enabled || !s.cfg.Mail.Outbound.ManualSend || s.sender == nil {
		return nil, fmt.Errorf("%w: manual email is disabled", store.ErrForbidden)
	}
	if s.sender == nil {
		return nil, fmt.Errorf("%w: SMTP is not configured", store.ErrForbidden)
	}
	if in.User == nil || in.Space == nil {
		return nil, store.ErrForbidden
	}
	to, err := normalizeAddresses(in.To, true)
	if err != nil {
		return nil, err
	}
	cc, err := normalizeAddresses(in.Cc, false)
	if err != nil {
		return nil, err
	}
	bcc, err := normalizeAddresses(in.Bcc, false)
	if err != nil {
		return nil, err
	}
	if len(to)+len(cc)+len(bcc) > 20 {
		return nil, fmt.Errorf("%w: at most 20 recipients", store.ErrInvalid)
	}
	subject := strings.TrimSpace(in.Subject)
	if subject == "" || len(subject) > 200 {
		return nil, fmt.Errorf("%w: subject must be 1-200 characters", store.ErrInvalid)
	}
	body := strings.TrimSpace(in.Body)
	if body == "" || len(body) > 30000 {
		return nil, fmt.Errorf("%w: body must be 1-30000 characters", store.ErrInvalid)
	}
	from := s.cfg.Mail.Outbound.From
	if from == "" {
		from = s.cfg.SMTP.From
	}
	replyTo := plusAddress(firstNonEmpty(s.cfg.Mail.Contact, s.cfg.Mail.Address), in.Space.Slug)
	domain := emailDomain(from)
	if domain == "" {
		domain = "relay.local"
	}

	var threadHeaders map[string]string
	if in.PostID != nil {
		var threadComment *store.Comment
		if in.CommentID != nil {
			threadComment, _ = s.store.GetComment(ctx, *in.CommentID, "")
		}
		threadHeaders = s.threadHeaders(ctx, *in.PostID, threadComment)
	}

	var ids []string
	recipients := append(append([]string{}, to...), cc...)
	recipients = append(recipients, bcc...)
	for _, rcpt := range recipients {
		headers := map[string]string{
			"Message-ID":     "<relay.manual." + randomID() + "@" + domain + ">",
			"Reply-To":       replyTo,
			"X-Relay-Manual": "1",
		}
		if len(cc) > 0 && !containsFold(bcc, rcpt) {
			headers["Cc"] = strings.Join(cc, ", ")
		}
		if in.PostID != nil {
			headers["X-Relay-Post-Id"] = *in.PostID
		}
		if in.CommentID != nil {
			headers["X-Relay-Comment-Id"] = *in.CommentID
		}
		if in.CardID != "" {
			headers["X-Relay-Mail-Card"] = in.CardID
		}
		for key, value := range threadHeaders {
			headers[key] = value
		}
		rawHeaders, _ := json.Marshal(headers)
		row, err := s.store.EnqueueMailOutbox(ctx, store.MailOutbox{
			UserID:      &in.User.ID,
			ToEmail:     rcpt,
			Subject:     subject,
			BodyText:    body,
			BodyHTML:    "<div style=\"font-family:monospace;font-size:13px\"><pre style=\"white-space:pre-wrap\">" + html.EscapeString(body) + "</pre></div>",
			HeadersJSON: string(rawHeaders),
		})
		if err != nil {
			return ids, err
		}
		if err := s.store.AddMailThread(ctx, headers["Message-ID"], in.PostID, in.CommentID); err != nil {
			return ids, err
		}
		ids = append(ids, row.ID)
	}
	if in.CardID != "" {
		if err := s.store.SetMailCardOutbox(ctx, in.CardID, ids); err != nil {
			return ids, err
		}
	}
	return ids, nil
}

func normalizeAddresses(raw []string, required bool) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		addr, err := mail.ParseAddress(item)
		if err != nil || !strings.Contains(addr.Address, "@") {
			return nil, fmt.Errorf("%w: invalid email address", store.ErrInvalid)
		}
		key := strings.ToLower(addr.Address)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, addr.Address)
	}
	if required && len(out) == 0 {
		return nil, fmt.Errorf("%w: at least one recipient is required", store.ErrInvalid)
	}
	return out, nil
}

func containsFold(items []string, value string) bool {
	for _, item := range items {
		if strings.EqualFold(item, value) {
			return true
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
