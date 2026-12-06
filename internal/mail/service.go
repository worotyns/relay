package mail

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/worotyns/relay/internal/config"
	"github.com/worotyns/relay/internal/events"
	"github.com/worotyns/relay/internal/media"
	"github.com/worotyns/relay/internal/store"
)

// PushSender mirrors the server's web-push dependency without importing it.
type PushSender interface {
	Send(ctx context.Context, userID, title, body, url string) error
}

// Deps are explicit mail dependencies. Fetcher and Sender are replaced by
// fakes in tests; nil values use the configured IMAP/POP3 and SMTP transports.
type Deps struct {
	Config  *config.Config
	Store   *store.Store
	Events  *events.Service
	Media   *media.Service
	Push    PushSender
	Log     *slog.Logger
	Fetcher Fetcher
	Sender  Sender
}

// Service owns the durable inbound poll and outbound notification loops.
type Service struct {
	cfg     *config.Config
	store   *store.Store
	events  *events.Service
	media   *media.Service
	push    PushSender
	log     *slog.Logger
	fetcher Fetcher
	sender  Sender
}

// PollResult summarizes one poll.
type PollResult struct {
	Disabled   bool `json:"disabled"`
	Fetched    int  `json:"fetched"`
	Processed  int  `json:"processed"`
	Quarantine int  `json:"quarantined"`
	Failed     int  `json:"failed"`
}

// Status is safe for the admin API: no passwords or raw messages.
type Status struct {
	Enabled         bool               `json:"enabled"`
	Address         string             `json:"address"`
	Contact         string             `json:"contact"`
	DefaultSpace    string             `json:"default_space"`
	Policy          string             `json:"policy"`
	AllowedDomains  []string           `json:"allowed_domains"`
	RequireDKIM     bool               `json:"require_dkim"`
	MaxMessageBytes int64              `json:"max_message_bytes"`
	InboundDriver   string             `json:"inbound_driver"`
	Host            string             `json:"host"`
	Port            int                `json:"port"`
	Username        string             `json:"username"`
	Mailbox         string             `json:"mailbox"`
	TLS             bool               `json:"tls"`
	PollSeconds     int                `json:"poll_seconds"`
	OutboundEnabled bool               `json:"outbound_enabled"`
	OutboundFrom    string             `json:"outbound_from"`
	Account         *store.MailAccount `json:"account,omitempty"`
	Stats           *store.MailStats   `json:"stats,omitempty"`
}

// New wires the mail service.
func New(d Deps) *Service {
	s := &Service{
		cfg: d.Config, store: d.Store, events: d.Events, media: d.Media,
		push: d.Push, log: d.Log, fetcher: d.Fetcher, sender: d.Sender,
	}
	if s.fetcher == nil && s.cfg.Mail.Enabled {
		s.fetcher = newFetcher(s.cfg)
	}
	if s.sender == nil && s.cfg.Mail.Outbound.Enabled && s.cfg.SMTP.Host != "" {
		s.sender = newSMTPSender(s.cfg, s.log)
	}
	return s
}

// Enabled reports whether inbound mail is configured.
func (s *Service) Enabled() bool { return s != nil && s.cfg.Mail.Enabled }

// ManualEnabled reports whether users may send email from Relay.
func (s *Service) ManualEnabled() bool {
	return s != nil && s.cfg.Mail.Outbound.Enabled && s.cfg.Mail.Outbound.ManualSend && s.sender != nil
}

// PollOnce fetches and processes all currently visible messages.
func (s *Service) PollOnce(ctx context.Context) (PollResult, error) {
	var res PollResult
	if !s.Enabled() || s.fetcher == nil {
		res.Disabled = true
		return res, nil
	}
	acct, err := s.ensureAccount(ctx)
	if err != nil {
		return res, err
	}
	msgs, cursor, err := s.fetcher.Fetch(ctx, acct)
	if err != nil {
		_ = s.store.SetMailAccountError(ctx, acct.ID, err)
		return res, err
	}
	// A successful poll clears a previous transient error even when the
	// mailbox has no new messages.
	_ = s.store.ClearMailAccountError(ctx, acct.ID)
	res.Fetched = len(msgs)
	for _, msg := range msgs {
		if msg.TooLarge {
			if err := s.quarantineRaw(ctx, acct.ID, msg.UID, "", "", "too_large", msg.Raw); err != nil {
				res.Failed++
				s.warn("quarantine large message", "error", err)
			} else {
				res.Quarantine++
			}
			continue
		}
		outcome, perr := s.ProcessRaw(ctx, acct.ID, msg.UID, msg.Raw)
		switch outcome {
		case OutcomeQuarantined:
			res.Quarantine++
		case OutcomeProcessed:
			res.Processed++
		default:
			res.Failed++
		}
		if perr != nil {
			s.warn("process inbound mail", "uid", msg.UID, "error", perr)
		}
	}
	if cursor != nil {
		if res.Failed > 0 {
			// Do not advance the cursor past a message that could not even be
			// recorded in quarantine. Already-processed messages are idempotent
			// and will be skipped by Message-ID on the next poll.
			_ = s.store.SetMailAccountError(ctx, acct.ID,
				fmt.Errorf("%d message(s) could not be recorded", res.Failed))
			return res, fmt.Errorf("%d message(s) could not be recorded", res.Failed)
		}
		if err := s.store.SaveMailCursor(ctx, acct.ID, cursor.UIDValidity, cursor.UID, cursor.UIDL); err != nil {
			return res, err
		}
	}
	return res, nil
}

// Outcome describes one message's fate.
type Outcome string

const (
	OutcomeProcessed   Outcome = "processed"
	OutcomeQuarantined Outcome = "quarantined"
	OutcomeIgnored     Outcome = "ignored"
	OutcomeFailed      Outcome = "failed"
)

func (s *Service) ensureAccount(ctx context.Context) (*store.MailAccount, error) {
	return s.store.EnsureMailAccount(ctx, s.cfg.Mail.Inbound.Driver, s.cfg.Mail.Inbound.Host,
		s.cfg.Mail.Inbound.Port, s.cfg.Mail.Inbound.Username, s.cfg.Mail.Inbound.Mailbox)
}

// ProcessRaw parses and routes one message. Quarantine is an expected outcome,
// not a transport failure; errors are reserved for storage problems.
func (s *Service) ProcessRaw(ctx context.Context, accountID, uid string, raw []byte) (Outcome, error) {
	p, err := ParseMessage(raw, s.cfg.Mail.MaxMessageBytes)
	if err != nil {
		reason := "parse_error"
		if errors.Is(err, ErrTooLarge) {
			reason = "too_large"
		}
		qerr := s.quarantineRaw(ctx, accountID, uid, "", "", reason, raw)
		if qerr != nil {
			return OutcomeFailed, qerr
		}
		return OutcomeQuarantined, nil
	}
	if p.MessageID == "" {
		p.MessageID = generatedMessageID(raw)
	}
	p.MessageID = NormalizeMessageID(p.MessageID)
	if suppressed(p, s.cfg.Mail) {
		if _, err := s.store.CreateMailMessage(ctx, store.MailMessage{
			AccountID: &accountID, UID: uid, MessageID: p.MessageID, FromEmail: p.FromEmail,
			Subject: p.Subject, Status: "processed", Reason: "loop_suppressed",
		}); err != nil {
			return OutcomeFailed, err
		}
		return OutcomeIgnored, nil
	}
	exists, err := s.store.MailMessageExists(ctx, p.MessageID)
	if err != nil {
		return OutcomeFailed, err
	}
	if exists {
		return OutcomeIgnored, nil
	}
	if s.cfg.Mail.RequireDKIM && !strings.Contains(strings.ToLower(p.AuthResults), "dkim=pass") {
		return s.quarantineParsed(ctx, accountID, uid, p, raw, "dkim_required")
	}

	requestedSlug, addressed := ResolveRecipient(s.cfg.Mail.Address, p.Recipients)
	if !addressed {
		return s.quarantineParsed(ctx, accountID, uid, p, raw, "not_addressed")
	}
	if requestedSlug == "" {
		requestedSlug = s.cfg.Mail.DefaultSpace
	}
	space, err := s.store.SpaceBySlug(ctx, requestedSlug, "")
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return s.quarantineParsed(ctx, accountID, uid, p, raw, "unknown_space")
		}
		return OutcomeFailed, err
	}
	if space.ArchivedAt != nil {
		return s.quarantineParsed(ctx, accountID, uid, p, raw, "space_archived")
	}

	target, qreason, err := s.resolveTarget(ctx, p, space)
	if err != nil {
		return OutcomeFailed, err
	}
	if qreason != "" {
		return s.quarantineParsed(ctx, accountID, uid, p, raw, qreason)
	}
	effectiveSpace := space
	if target.PostID != "" {
		post, perr := s.store.GetPost(ctx, target.PostID, "")
		if perr != nil {
			if errors.Is(perr, store.ErrNotFound) {
				return s.quarantineParsed(ctx, accountID, uid, p, raw, "unknown_post")
			}
			return OutcomeFailed, perr
		}
		target.Post = post
		if post.DeletedAt != nil {
			return s.quarantineParsed(ctx, accountID, uid, p, raw, "unknown_post")
		}
		effectiveSpace = &store.Space{
			ID: post.Space.ID, Slug: post.Space.Slug, Name: post.Space.Name,
		}
		// The role on the actual thread Space wins over the plus address.
		full, serr := s.store.SpaceBySlug(ctx, post.Space.Slug, "")
		if serr != nil {
			return OutcomeFailed, serr
		}
		effectiveSpace = full
	}

	author, _, qreason, err := s.resolveSender(ctx, p, effectiveSpace)
	if err != nil {
		return OutcomeFailed, err
	}
	if qreason != "" {
		return s.quarantineParsed(ctx, accountID, uid, p, raw, qreason)
	}

	attachmentIDs := s.uploadAttachments(ctx, author.ID, p.Attachments)
	if target.Comment {
		body := truncateRunes(StripQuoted(p.Text), 9800)
		if strings.TrimSpace(body) == "" && len(attachmentIDs) == 0 {
			return s.quarantineParsed(ctx, accountID, uid, p, raw, "empty_message")
		}
		comment, cerr := s.store.CreateComment(ctx, store.CreateCommentInput{
			PostID:         target.PostID,
			AuthorID:       author.ID,
			ParentID:       target.ParentID,
			Content:        body,
			AttachmentIDs:  attachmentIDs,
			IdempotencyKey: "mail:" + p.MessageID,
			MaxAgentDepth:  s.cfg.Agents.MaxAgentDepth,
		})
		if cerr != nil {
			return s.failProcessing(ctx, accountID, uid, p, raw, cerr)
		}
		if err := s.store.AddMailThreadWithReferences(ctx, p.MessageID, &target.PostID, &comment.ID, threadReferences(p)); err != nil {
			return OutcomeFailed, err
		}
		if _, err := s.store.CreateMailMessage(ctx, store.MailMessage{
			AccountID: &accountID, UID: uid, MessageID: p.MessageID, FromEmail: p.FromEmail,
			Subject: p.Subject, SpaceID: &effectiveSpace.ID, PostID: &target.PostID,
			CommentID: &comment.ID, Status: "processed",
		}); err != nil {
			return OutcomeFailed, err
		}
		s.emitComment(ctx, author, comment, target.Post, effectiveSpace)
		s.notifyComment(ctx, author, comment, target.Post, effectiveSpace)
		return OutcomeProcessed, nil
	}

	heading, tags := SubjectTags(p.Subject)
	_, heading = SubjectToken(heading)
	heading = strings.TrimSpace(heading)
	if heading == "" {
		heading = "(no subject)"
	}
	body := truncateRunes(p.Text, 19000)
	if body == "" && len(attachmentIDs) == 0 {
		return s.quarantineParsed(ctx, accountID, uid, p, raw, "empty_message")
	}
	content := "## " + truncatePlain(heading, 180)
	if strings.TrimSpace(body) != "" {
		content += "\n\n" + body
	}
	content = truncateRunes(content, 19900)
	post, perr := s.store.CreatePost(ctx, store.CreatePostInput{
		SpaceID:        effectiveSpace.ID,
		AuthorID:       author.ID,
		Content:        content,
		AttachmentIDs:  attachmentIDs,
		TagSlugs:       tags,
		IdempotencyKey: "mail:" + p.MessageID,
		MaxAgentDepth:  s.cfg.Agents.MaxAgentDepth,
	})
	if perr != nil {
		return s.failProcessing(ctx, accountID, uid, p, raw, perr)
	}
	if err := s.store.AddMailThreadWithReferences(ctx, p.MessageID, &post.ID, nil, threadReferences(p)); err != nil {
		return OutcomeFailed, err
	}
	if _, err := s.store.CreateMailMessage(ctx, store.MailMessage{
		AccountID: &accountID, UID: uid, MessageID: p.MessageID, FromEmail: p.FromEmail,
		Subject: p.Subject, SpaceID: &effectiveSpace.ID, PostID: &post.ID, Status: "processed",
	}); err != nil {
		return OutcomeFailed, err
	}
	s.emitPost(ctx, author, post, effectiveSpace)
	s.notifyPost(ctx, author, post, effectiveSpace)
	return OutcomeProcessed, nil
}

func threadReferences(p *Parsed) []string {
	refs := append([]string{}, p.References...)
	refs = append(refs, p.InReplyTo...)
	return refs
}

func (s *Service) resolveTarget(ctx context.Context, p *Parsed, space *store.Space) (target, string, error) {
	ids := append([]string{}, p.InReplyTo...)
	ids = append(ids, p.References...)
	for i := len(ids) - 1; i >= 0; i-- {
		th, err := s.store.MailThreadByMessageID(ctx, ids[i])
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return target{}, "", err
		}
		if th.PostID == nil {
			continue
		}
		t := target{PostID: *th.PostID, Comment: true}
		if th.CommentID != nil {
			parent, perr := s.topLevelParent(ctx, *th.CommentID)
			if perr != nil {
				if errors.Is(perr, store.ErrNotFound) {
					continue
				}
				return target{}, "", perr
			}
			t.ParentID = parent
		}
		return t, "", nil
	}
	if postID, cleanSubject := SubjectToken(p.Subject); postID != "" {
		p.Subject = cleanSubject
		if _, err := s.store.GetPost(ctx, postID, ""); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return target{}, "unknown_post", nil
			}
			return target{}, "", err
		}
		return target{PostID: postID, Comment: true}, "", nil
	}
	_ = space
	return target{}, "", nil
}

func (s *Service) topLevelParent(ctx context.Context, commentID string) (*string, error) {
	c, err := s.store.GetComment(ctx, commentID, "")
	if err != nil {
		return nil, err
	}
	if c.ParentID != nil {
		return c.ParentID, nil
	}
	id := c.ID
	return &id, nil
}

func (s *Service) resolveSender(ctx context.Context, p *Parsed, space *store.Space) (*store.User, bool, string, error) {
	if p.FromEmail == "" {
		return nil, false, "unknown_sender", nil
	}
	u, err := s.store.UserByEmail(ctx, p.FromEmail)
	if err == nil {
		if u.Status != "active" {
			return nil, false, "suspended_sender", nil
		}
		if u.UserType == "agent" {
			return nil, false, "unknown_sender", nil
		}
		if u.IsEmailGuest || u.UserType == "guest" {
			return u, true, "", nil
		}
		// Human senders must have write access to the resolved Space.
		if !u.IsInstanceAdmin {
			sp, serr := s.store.SpaceBySlug(ctx, space.Slug, u.ID)
			if serr != nil {
				return nil, false, "", serr
			}
			if sp.Role != "admin" && sp.Role != "member" {
				return nil, false, "not_a_member", nil
			}
		}
		return u, false, "", nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return nil, false, "", err
	}
	if !s.senderPolicyAllows(p.FromEmail) {
		return nil, false, "unknown_sender", nil
	}
	guest, gerr := s.store.CreateGuestUser(ctx, p.FromEmail, p.FromName)
	if gerr != nil {
		if errors.Is(gerr, store.ErrConflict) {
			return nil, false, "unknown_sender", nil
		}
		return nil, false, "", gerr
	}
	return guest, true, "", nil
}

func (s *Service) senderPolicyAllows(email string) bool {
	switch s.cfg.Mail.Policy {
	case "open":
		return true
	case "domain":
		domain := emailDomain(email)
		for _, allowed := range s.cfg.Mail.AllowedDomains {
			allowed = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(allowed)), "@")
			if domain != "" && domain == allowed {
				return true
			}
		}
	}
	return false
}

func (s *Service) uploadAttachments(ctx context.Context, authorID string, attachments []AttachmentData) []string {
	if s.media == nil {
		return nil
	}
	var ids []string
	for i, a := range attachments {
		if i >= 10 {
			break
		}
		att, err := s.media.Upload(ctx, authorID, a.Filename, a.ContentType,
			bytes.NewReader(a.Data), int64(len(a.Data)))
		if err != nil {
			if s.log != nil {
				s.log.Info("skipping email attachment", "filename", a.Filename, "error", err)
			}
			continue
		}
		ids = append(ids, att.ID)
	}
	return ids
}

func (s *Service) failProcessing(ctx context.Context, accountID, uid string, p *Parsed, raw []byte, cause error) (Outcome, error) {
	if errors.Is(cause, store.ErrInvalid) || errors.Is(cause, store.ErrForbidden) {
		return s.quarantineParsed(ctx, accountID, uid, p, raw, "invalid_post")
	}
	// Storage/database failures are quarantined so the message is never lost.
	outcome, qerr := s.quarantineParsed(ctx, accountID, uid, p, raw, "processing_error")
	return outcome, qerr
}

func (s *Service) quarantineParsed(ctx context.Context, accountID, uid string, p *Parsed, raw []byte, reason string) (Outcome, error) {
	if err := s.quarantineRaw(ctx, accountID, uid, p.FromEmail, p.Subject, reason, raw); err != nil {
		return OutcomeFailed, err
	}
	if p != nil && p.MessageID != "" {
		if _, err := s.store.CreateMailMessage(ctx, store.MailMessage{
			AccountID: &accountID, UID: uid, MessageID: p.MessageID, FromEmail: p.FromEmail,
			Subject: p.Subject, Status: "quarantined", Reason: reason,
		}); err != nil {
			return OutcomeFailed, err
		}
	}
	return OutcomeQuarantined, nil
}

func (s *Service) quarantineRaw(ctx context.Context, accountID, uid, from, subject, reason string, raw []byte) error {
	messageID := fallbackMessageID(raw)
	if messageID == "" && len(raw) > 0 {
		messageID = "unknown-" + hashBytes(raw)
	}
	if messageID == "" {
		messageID = "unknown-uid-" + uid
	}
	if messageID == "unknown-uid-" {
		messageID = "unknown-" + store.NewID()
	}
	_, err := s.store.AddMailQuarantine(ctx, store.MailQuarantine{
		MessageID: messageID,
		FromEmail: from,
		Subject:   truncateRunes(subject, 200),
		Reason:    reason,
		RawRef:    string(raw),
	})
	return err
}

// RetryQuarantine re-parses a stored raw message. The admin is expected to have
// fixed the configuration (allowlist, Space, DKIM) first.
func (s *Service) RetryQuarantine(ctx context.Context, id string) error {
	if !s.Enabled() {
		return fmt.Errorf("%w: mail is disabled", store.ErrInvalid)
	}
	q, err := s.store.MailQuarantineByID(ctx, id)
	if err != nil {
		return err
	}
	_ = s.store.DeleteMailMessage(ctx, q.MessageID)
	acct, aerr := s.ensureAccount(ctx)
	accountID := ""
	if aerr == nil {
		accountID = acct.ID
	}
	outcome, perr := s.ProcessRaw(ctx, accountID, "", []byte(q.RawRef))
	if perr != nil {
		return perr
	}
	if outcome == OutcomeQuarantined {
		return fmt.Errorf("%w: message is still rejected", store.ErrInvalid)
	}
	return s.store.DeleteMailQuarantine(ctx, q.ID)
}

// DiscardQuarantine deletes a quarantined message.
func (s *Service) DiscardQuarantine(ctx context.Context, id string) error {
	return s.store.DeleteMailQuarantine(ctx, id)
}

// Test checks the inbound connection without changing the cursor.
func (s *Service) Test(ctx context.Context) error {
	if !s.Enabled() {
		return fmt.Errorf("%w: mail is disabled", store.ErrInvalid)
	}
	if s.fetcher == nil {
		return fmt.Errorf("%w: inbound is not configured", store.ErrInvalid)
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if err := s.fetcher.Test(ctx); err != nil {
		return err
	}
	if acct, err := s.ensureAccount(ctx); err == nil {
		_ = s.store.ClearMailAccountError(ctx, acct.ID)
	}
	return nil
}

// EnqueueTest enqueues a test outbound message.
func (s *Service) EnqueueTest(ctx context.Context, to string) error {
	if !s.cfg.Mail.Outbound.Enabled || s.sender == nil {
		return fmt.Errorf("%w: outbound mail is disabled", store.ErrInvalid)
	}
	if _, err := s.store.EnqueueMailOutbox(ctx, store.MailOutbox{
		ToEmail:  to,
		Subject:  "Relay mail test",
		BodyText: "This is a test message from Relay. If you can read it, outbound SMTP works.",
		BodyHTML: renderHTMLNotification("This is a test message from Relay. If you can read it, outbound SMTP works."),
	}); err != nil {
		return err
	}
	return nil
}

// Status returns the admin view without secrets.
func (s *Service) Status(ctx context.Context) (*Status, error) {
	st := &Status{
		Enabled:         s.cfg.Mail.Enabled,
		Address:         s.cfg.Mail.Address,
		Contact:         s.cfg.Mail.Contact,
		DefaultSpace:    s.cfg.Mail.DefaultSpace,
		Policy:          s.cfg.Mail.Policy,
		AllowedDomains:  s.cfg.Mail.AllowedDomains,
		RequireDKIM:     s.cfg.Mail.RequireDKIM,
		MaxMessageBytes: s.cfg.Mail.MaxMessageBytes,
		InboundDriver:   s.cfg.Mail.Inbound.Driver,
		Host:            s.cfg.Mail.Inbound.Host,
		Port:            s.cfg.Mail.Inbound.Port,
		Username:        s.cfg.Mail.Inbound.Username,
		Mailbox:         s.cfg.Mail.Inbound.Mailbox,
		TLS:             s.cfg.Mail.Inbound.TLS,
		PollSeconds:     s.cfg.Mail.Inbound.PollSeconds,
		OutboundEnabled: s.cfg.Mail.Outbound.Enabled,
		OutboundFrom:    s.cfg.Mail.Outbound.From,
	}
	if !s.cfg.Mail.Enabled {
		return st, nil
	}
	if acct, err := s.ensureAccount(ctx); err == nil {
		st.Account = acct
	} else {
		return st, err
	}
	if stats, err := s.store.MailMessageCounts(ctx); err == nil {
		st.Stats = stats
	}
	return st, nil
}

// Run polls forever until the context is cancelled.
func (s *Service) Run(ctx context.Context) {
	if !s.Enabled() || s.fetcher == nil {
		return
	}
	s.poll(ctx)
	interval := time.Duration(s.cfg.Mail.Inbound.PollSeconds) * time.Second
	if interval < 5*time.Second {
		interval = 5 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.poll(ctx)
		}
	}
}

func (s *Service) poll(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	res, err := s.PollOnce(ctx)
	if err != nil {
		s.warn("mail poll failed", "error", err)
		return
	}
	if res.Fetched > 0 || res.Quarantine > 0 {
		if s.log != nil {
			s.log.Info("mail poll", "fetched", res.Fetched, "processed", res.Processed,
				"quarantined", res.Quarantine, "failed", res.Failed)
		}
	}
}

// RunOutbox retries queued notifications until cancelled.
func (s *Service) RunOutbox(ctx context.Context) {
	if !s.cfg.Mail.Outbound.Enabled || s.sender == nil {
		return
	}
	s.drainOutbox(ctx)
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.drainOutbox(ctx)
		}
	}
}

func (s *Service) drainOutbox(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if n, err := s.SendOnce(ctx); err != nil {
		s.warn("mail outbox", "error", err)
	} else if n > 0 && s.log != nil {
		s.log.Info("mail outbox", "sent", n)
	}
}

func (s *Service) warn(msg string, args ...any) {
	if s.log != nil {
		s.log.Warn(msg, args...)
	}
}

func generatedMessageID(raw []byte) string {
	return "generated." + hashBytes(raw) + "@relay.local"
}

func fallbackMessageID(raw []byte) string {
	// A tiny header scan keeps parse failures attributable without importing a
	// second MIME parser.
	rawText := string(raw)
	if i := strings.Index(strings.ToLower(rawText), "\nmessage-id:"); i >= 0 {
		rest := rawText[i+len("\nmessage-id:"):]
		if j := strings.IndexByte(rest, '\n'); j >= 0 {
			return NormalizeMessageID(rest[:j])
		}
	}
	if strings.HasPrefix(strings.ToLower(rawText), "message-id:") {
		rest := rawText[len("message-id:"):]
		if j := strings.IndexByte(rest, '\n'); j >= 0 {
			return NormalizeMessageID(rest[:j])
		}
	}
	return ""
}

func hashBytes(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

type target struct {
	PostID   string
	ParentID *string
	Comment  bool
	Post     *store.Post
}

func suppressed(p *Parsed, cfg config.MailConfig) bool {
	if p.AutoReply {
		return true
	}
	switch p.Precedence {
	case "bulk", "junk", "list":
		return true
	}
	from := strings.ToLower(strings.TrimSpace(p.FromEmail))
	if from == "" {
		return false
	}
	for _, own := range []string{cfg.Address, cfg.Contact, cfg.Outbound.From} {
		if own != "" && from == strings.ToLower(strings.TrimSpace(own)) {
			return true
		}
	}
	return false
}
