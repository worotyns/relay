package mail

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worotyns/relay/internal/auth"
	"github.com/worotyns/relay/internal/config"
	"github.com/worotyns/relay/internal/database"
	"github.com/worotyns/relay/internal/events"
	"github.com/worotyns/relay/internal/media"
	"github.com/worotyns/relay/internal/storage"
	"github.com/worotyns/relay/internal/store"
)

type fakeFetcher struct {
	messages []FetchedMessage
	cursor   *Cursor
	err      error
	calls    int
}

func (f *fakeFetcher) Fetch(context.Context, *store.MailAccount) ([]FetchedMessage, *Cursor, error) {
	f.calls++
	if f.err != nil {
		return nil, nil, f.err
	}
	msgs := f.messages
	f.messages = nil
	return msgs, f.cursor, nil
}

func (f *fakeFetcher) Test(context.Context) error { return nil }

type sentMessage struct {
	from, to string
	raw      []byte
}

type fakeSender struct {
	sent []sentMessage
	err  error
}

func (f *fakeSender) Send(_ context.Context, from, to string, msg []byte) error {
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, sentMessage{from: from, to: to, raw: msg})
	return nil
}

type harness struct {
	t      *testing.T
	cfg    *config.Config
	store  *store.Store
	svc    *Service
	fetch  *fakeFetcher
	sender *fakeSender
	admin  *store.User
	space  *store.Space
}

func setup(t *testing.T) *harness {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.DevMode = true
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "relay.db")
	cfg.Storage.Driver = "local"
	cfg.Storage.LocalPath = filepath.Join(dir, "uploads")
	cfg.Media.LocalPath = cfg.Storage.LocalPath
	cfg.Server.BaseURL = "http://relay.test"
	cfg.Mail.Enabled = true
	cfg.Mail.Address = "inbox@example.com"
	cfg.Mail.Contact = "inbox@example.com"
	cfg.Mail.DefaultSpace = "general"
	cfg.Mail.Policy = "quarantine"
	cfg.Mail.Inbound = config.MailInboundConfig{Driver: "imap", Host: "imap.example.com", Port: 993, Username: "u", Password: "p", Mailbox: "INBOX", TLS: true, PollSeconds: 60}
	cfg.Mail.Outbound = config.MailOutboundConfig{Enabled: true, From: "relay@example.com"}
	cfg.Mail.MaxMessageBytes = 1 << 20
	cfg.SMTP.Host = "smtp.example.com"
	cfg.SMTP.Port = 587
	cfg.SMTP.From = "relay@example.com"

	db, err := database.Open(cfg.Database.Path, true, 5000)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := database.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	st := store.New(db)
	objects, err := storage.NewLocal(cfg.Storage.LocalPath)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewService(st, events.NewHub(), log)
	med := media.New(cfg, st, objects, log)
	admin, err := st.CreateUser(context.Background(), "admin@example.com", "admin", "Admin", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureDefaultSpaces(context.Background(), admin.ID); err != nil {
		t.Fatal(err)
	}
	space, err := st.SpaceBySlug(context.Background(), "general", admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	fetch := &fakeFetcher{}
	sender := &fakeSender{}
	svc := New(Deps{Config: cfg, Store: st, Events: ev, Media: med, Log: log, Fetcher: fetch, Sender: sender})
	return &harness{t: t, cfg: cfg, store: st, svc: svc, fetch: fetch, sender: sender, admin: admin, space: space}
}

func (h *harness) member(email, username string) *store.User {
	h.t.Helper()
	u, err := h.store.CreateUser(context.Background(), email, username, strings.Title(username), false)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.store.AddMember(context.Background(), h.space.ID, username, "member"); err != nil {
		h.t.Fatal(err)
	}
	return u
}

func (h *harness) process(raw string) (Outcome, error) {
	h.t.Helper()
	return h.svc.ProcessRaw(context.Background(), "", "", []byte(raw))
}

func basicEmail(id, from, to, subject, body string, extra map[string]string) string {
	var b strings.Builder
	b.WriteString("From: " + from + "\r\n")
	b.WriteString("To: " + to + "\r\n")
	b.WriteString("Subject: " + subject + "\r\n")
	b.WriteString("Message-ID: <" + id + ">\r\n")
	b.WriteString("Date: Mon, 01 Dec 2026 10:00:00 +0000\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	for k, v := range extra {
		b.WriteString(k + ": " + v + "\r\n")
	}
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n\r\n")
	b.WriteString(body)
	return b.String()
}

func TestResolveRecipientAndSubject(t *testing.T) {
	slug, ok := ResolveRecipient("inbox@example.com", []string{"someone@example.com", "inbox+client-acme@example.com"})
	if !ok || slug != "client-acme" {
		t.Fatalf("plus address: ok=%v slug=%q", ok, slug)
	}
	slug, ok = ResolveRecipient("inbox@example.com", []string{"inbox@example.com"})
	if !ok || slug != "" {
		t.Fatalf("base address: ok=%v slug=%q", ok, slug)
	}
	if _, ok := ResolveRecipient("inbox@example.com", []string{"other@example.com"}); ok {
		t.Fatal("unrelated recipient should not be addressed")
	}
	postID, clean := SubjectToken("Re: [relay:0193-abc] Quarterly #planning")
	if postID != "0193-abc" || strings.Contains(clean, "relay:") {
		t.Fatalf("subject token: id=%q clean=%q", postID, clean)
	}
	heading, tags := SubjectTags(clean)
	if heading != "Re: Quarterly" || len(tags) != 1 || tags[0] != "planning" {
		t.Fatalf("subject tags: heading=%q tags=%v", heading, tags)
	}
}

func TestHTMLOnlyAndQuotedReply(t *testing.T) {
	raw := strings.Join([]string{
		"From: Alice <alice@example.com>",
		"To: inbox@example.com",
		"Subject: HTML",
		"Message-ID: <html-1@example.com>",
		"MIME-Version: 1.0",
		"Content-Type: text/html; charset=utf-8",
		"",
		"<html><body><p>Hello <b>Relay</b></p><script>bad()</script><p>Line two</p></body></html>",
	}, "\r\n")
	p, err := ParseMessage([]byte(raw), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Text, "Hello Relay") || !strings.Contains(p.Text, "Line two") || strings.Contains(p.Text, "bad()") {
		t.Fatalf("html to text: %q", p.Text)
	}
	quoted := "My answer\n\nOn 1 Dec 2026, Bob <bob@example.com> wrote:\n> old text\n> more"
	if got := StripQuoted(quoted); got != "My answer" {
		t.Fatalf("strip quoted: %q", got)
	}
	sig := "Body\n\n-- \nAlice"
	if got := StripQuoted(sig); got != "Body" {
		t.Fatalf("strip signature: %q", got)
	}
}

func TestPollNewPostDedupeAndTags(t *testing.T) {
	h := setup(t)
	h.cfg.Mail.Policy = "allowlist" // known human sender; unaffected by guest policy
	raw := basicEmail("post-1@example.com", "admin@example.com", "inbox+general@example.com",
		"Planning #roadmap", "First line\nSecond line", nil)
	h.fetch.messages = []FetchedMessage{{UID: "1", Raw: []byte(raw)}}
	h.fetch.cursor = &Cursor{UIDValidity: 9, UID: 1}
	res, err := h.svc.PollOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Processed != 1 {
		t.Fatalf("expected one processed, got %+v", res)
	}
	posts, _, err := h.store.ListPosts(context.Background(), h.admin.ID, &h.space.ID, "", 10, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(posts) != 1 {
		t.Fatalf("expected one post, got %d", len(posts))
	}
	post := posts[0]
	if !strings.HasPrefix(post.Content, "## Planning") || !strings.Contains(post.Content, "First line") {
		t.Fatalf("unexpected content: %q", post.Content)
	}
	if len(post.Tags) != 1 || post.Tags[0].Slug != "roadmap" {
		t.Fatalf("tags: %+v", post.Tags)
	}
	// Same Message-ID must be ignored even from a fresh raw copy.
	outcome, err := h.process(raw)
	if err != nil || outcome != OutcomeIgnored {
		t.Fatalf("dedupe: outcome=%v err=%v", outcome, err)
	}
}

func TestThreadRoutingAndReplyParent(t *testing.T) {
	h := setup(t)
	h.member("bob@example.com", "bob")
	raw := basicEmail("root-1@example.com", "admin@example.com", "inbox+general@example.com",
		"Root post", "body", nil)
	if _, err := h.process(raw); err != nil {
		t.Fatal(err)
	}
	posts, _, _ := h.store.ListPosts(context.Background(), h.admin.ID, &h.space.ID, "", 10, nil, false)
	if len(posts) != 1 {
		t.Fatal("post not created")
	}
	post := posts[0]
	if err := h.store.AddMailThread(context.Background(), "outbound-1@relay.test", &post.ID, nil); err != nil {
		t.Fatal(err)
	}
	reply := basicEmail("reply-1@example.com", "bob@example.com", "inbox+general@example.com",
		"Re: Root post", "A reply\n\nOn Monday, Admin wrote:\n> root", map[string]string{
			"In-Reply-To": "<outbound-1@relay.test>",
			"References":  "<outbound-1@relay.test>",
		})
	outcome, err := h.process(reply)
	if err != nil || outcome != OutcomeProcessed {
		t.Fatalf("reply: outcome=%v err=%v", outcome, err)
	}
	comments, err := h.store.ListComments(context.Background(), post.ID, h.admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 1 || comments[0].Content != "A reply" {
		t.Fatalf("comments: %+v", comments)
	}
	parent := comments[0].ID
	if err := h.store.AddMailThread(context.Background(), "outbound-2@relay.test", &post.ID, &parent); err != nil {
		t.Fatal(err)
	}
	replyReply := basicEmail("reply-2@example.com", "bob@example.com", "inbox+general@example.com",
		"Re: Root post", "Nested reply", map[string]string{"In-Reply-To": "<outbound-2@relay.test>"})
	if _, err := h.process(replyReply); err != nil {
		t.Fatal(err)
	}
	thread, err := h.store.GetThread(context.Background(), post.ID, h.admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(thread.Comments) != 1 || len(thread.Comments[0].Replies) != 1 {
		t.Fatalf("reply should attach to the top-level comment: %+v", thread.Comments)
	}
}

func TestQuarantineUnknownSenderAndRetryAsGuest(t *testing.T) {
	h := setup(t)
	raw := basicEmail("spam-1@example.com", "stranger@elsewhere.test", "inbox@example.com",
		"Hello", "Can I join?", nil)
	outcome, err := h.process(raw)
	if err != nil || outcome != OutcomeQuarantined {
		t.Fatalf("expected quarantine, got %v %v", outcome, err)
	}
	items, err := h.store.ListMailQuarantine(context.Background(), 10)
	if err != nil || len(items) != 1 {
		t.Fatalf("quarantine: %v %v", items, err)
	}
	if items[0].Reason != "unknown_sender" {
		t.Fatalf("reason: %s", items[0].Reason)
	}
	// Admin opens the inbox and retries.
	h.cfg.Mail.Policy = "open"
	if err := h.svc.RetryQuarantine(context.Background(), items[0].ID); err != nil {
		t.Fatal(err)
	}
	guest, err := h.store.UserByEmail(context.Background(), "stranger@elsewhere.test")
	if err != nil {
		t.Fatal(err)
	}
	if !guest.IsEmailGuest || guest.UserType != "guest" {
		t.Fatalf("expected guest user, got %+v", guest)
	}
	posts, _, _ := h.store.ListPosts(context.Background(), h.admin.ID, &h.space.ID, "", 10, nil, false)
	if len(posts) != 1 || posts[0].Author.ID != guest.ID {
		t.Fatalf("guest post missing: %+v", posts)
	}
	if posts[0].Author.Email != "stranger@elsewhere.test" {
		t.Fatalf("guest email missing from author: %+v", posts[0].Author)
	}
}

func TestGuestAuthRejected(t *testing.T) {
	h := setup(t)
	h.cfg.Mail.Policy = "open"
	raw := basicEmail("guest-1@example.com", "outside@example.com", "inbox@example.com",
		"Guest hello", "body", nil)
	if _, err := h.process(raw); err != nil {
		t.Fatal(err)
	}
	guest, err := h.store.UserByEmail(context.Background(), "outside@example.com")
	if err != nil {
		t.Fatal(err)
	}
	sessionRaw := "guest-session-token"
	if err := h.store.CreateSession(context.Background(), guest.ID, auth.HashToken(sessionRaw),
		time.Now().Add(time.Hour).UTC().Format(database.TimeFormat), "test", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	authSvc := auth.New(h.cfg, h.store, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	if _, _, err := authSvc.Authenticate(context.Background(), sessionRaw, ""); err == nil {
		t.Fatal("guest session must be rejected")
	}
	rawToken, prefix, hash, err := auth.NewAPIToken()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.CreateAPIToken(context.Background(), guest.ID, "test", prefix, hash, []string{"*"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := authSvc.Authenticate(context.Background(), "", rawToken); err == nil {
		t.Fatal("guest API token must be rejected")
	}
}

func TestAutoReplyAndLoopSuppression(t *testing.T) {
	h := setup(t)
	auto := basicEmail("auto-1@example.com", "admin@example.com", "inbox@example.com",
		"Out of office", "I am away", map[string]string{"Auto-Submitted": "auto-replied"})
	outcome, err := h.process(auto)
	if err != nil || outcome != OutcomeIgnored {
		t.Fatalf("auto reply: %v %v", outcome, err)
	}
	loop := basicEmail("loop-1@example.com", "relay@example.com", "inbox@example.com",
		"Loop", "body", nil)
	outcome, err = h.process(loop)
	if err != nil || outcome != OutcomeIgnored {
		t.Fatalf("from relay: %v %v", outcome, err)
	}
	posts, _, _ := h.store.ListPosts(context.Background(), h.admin.ID, &h.space.ID, "", 10, nil, false)
	if len(posts) != 0 {
		t.Fatalf("suppressed mail must not create posts: %+v", posts)
	}
}

func TestUnknownSpaceQuarantines(t *testing.T) {
	h := setup(t)
	raw := basicEmail("space-1@example.com", "admin@example.com", "inbox+missing@example.com",
		"Hello", "body", nil)
	outcome, err := h.process(raw)
	if err != nil || outcome != OutcomeQuarantined {
		t.Fatalf("outcome=%v err=%v", outcome, err)
	}
	items, _ := h.store.ListMailQuarantine(context.Background(), 10)
	if len(items) != 1 || items[0].Reason != "unknown_space" {
		t.Fatalf("quarantine: %+v", items)
	}
}

func TestAttachmentIsStored(t *testing.T) {
	h := setup(t)
	png := "\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 64)
	raw := strings.Join([]string{
		"From: admin@example.com",
		"To: inbox@example.com",
		"Subject: With attachment",
		"Message-ID: <attach-1@example.com>",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="b1"`,
		"",
		"--b1",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"See attached",
		"--b1",
		`Content-Type: image/png; name="pic.png"`,
		`Content-Disposition: attachment; filename="pic.png"`,
		"Content-Transfer-Encoding: 8bit",
		"",
		png,
		"--b1--",
		"",
	}, "\r\n")
	if _, err := h.process(raw); err != nil {
		t.Fatal(err)
	}
	posts, _, _ := h.store.ListPosts(context.Background(), h.admin.ID, &h.space.ID, "", 10, nil, false)
	if len(posts) != 1 || len(posts[0].Attachments) != 1 {
		t.Fatalf("attachment missing: %+v", posts)
	}
	if posts[0].Attachments[0].MimeType != "image/png" {
		t.Fatalf("mime: %s", posts[0].Attachments[0].MimeType)
	}
}

func TestOutboundNotificationAndReplyLoop(t *testing.T) {
	h := setup(t)
	bob := h.member("bob@example.com", "bob")
	prefs := `{"mentions":true,"replies":true,"agent_responses":true,"email":true,"watch":true}`
	if err := h.store.SetNotifyPrefs(context.Background(), bob.ID, prefs); err != nil {
		t.Fatal(err)
	}
	post, err := h.store.CreatePost(context.Background(), store.CreatePostInput{
		SpaceID: h.space.ID, AuthorID: bob.ID, Content: "Bob's post", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	comment, err := h.store.CreateComment(context.Background(), store.CreateCommentInput{
		PostID: post.ID, AuthorID: h.admin.ID, Content: "Admin reply", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.NotifyComment(context.Background(), h.admin, comment, post, h.space)
	if n, err := h.svc.SendOnce(context.Background()); err != nil || n != 1 {
		t.Fatalf("send: n=%d err=%v", n, err)
	}
	if len(h.sender.sent) != 1 {
		t.Fatalf("expected one email, got %d", len(h.sender.sent))
	}
	raw := string(h.sender.sent[0].raw)
	for _, want := range []string{"To: bob@example.com", "Auto-Submitted: auto-generated", "Reply-To: inbox+general@example.com", "Message-ID: <relay."} {
		if !strings.Contains(raw, want) {
			t.Fatalf("missing %q in outbound:\n%s", want, raw)
		}
	}
	messageID := between(raw, "Message-ID: <", ">")
	if messageID == "" {
		t.Fatal("no message id")
	}
	thread, err := h.store.MailThreadByMessageID(context.Background(), messageID)
	if err != nil || thread.PostID == nil || *thread.PostID != post.ID {
		t.Fatalf("outbound thread mapping: %+v %v", thread, err)
	}
	// The notification itself must be suppressed if it ever comes back.
	outcome, err := h.process(raw)
	if err != nil || outcome != OutcomeIgnored {
		t.Fatalf("loop suppression: %v %v", outcome, err)
	}
	// A real reply routes back to the mapped comment's post.
	reply := basicEmail("bob-reply@example.com", "bob@example.com", "inbox+general@example.com",
		"Re: Bob's post", "Thanks", map[string]string{"In-Reply-To": "<" + messageID + ">"})
	outcome, err = h.process(reply)
	if err != nil || outcome != OutcomeProcessed {
		t.Fatalf("inbound reply: %v %v", outcome, err)
	}
	comments, _ := h.store.ListComments(context.Background(), post.ID, h.admin.ID)
	found := false
	for _, c := range comments {
		for _, r := range c.Replies {
			if r.Content == "Thanks" {
				found = true
			}
		}
		if c.Content == "Thanks" {
			found = true
		}
	}
	if !found {
		t.Fatalf("reply comment missing: %+v", comments)
	}
}

func TestSubjectTokenFallback(t *testing.T) {
	h := setup(t)
	post, err := h.store.CreatePost(context.Background(), store.CreatePostInput{
		SpaceID: h.space.ID, AuthorID: h.admin.ID, Content: "Token post", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw := basicEmail("token-reply@example.com", "admin@example.com", "inbox@example.com",
		"Re: [id:"+post.ID+"] Token post", "Reply body", nil)
	outcome, err := h.process(raw)
	if err != nil || outcome != OutcomeProcessed {
		t.Fatalf("subject token reply: %v %v", outcome, err)
	}
	comments, err := h.store.ListComments(context.Background(), post.ID, h.admin.ID)
	if err != nil || len(comments) != 1 {
		t.Fatalf("comments: %+v %v", comments, err)
	}
}

func TestDomainGuestPolicy(t *testing.T) {
	h := setup(t)
	h.cfg.Mail.Policy = "domain"
	h.cfg.Mail.AllowedDomains = []string{"friend.test"}
	friend := basicEmail("friend-1@example.com", "person@friend.test", "inbox@example.com",
		"Hi from a friend", "body", nil)
	if outcome, err := h.process(friend); err != nil || outcome != OutcomeProcessed {
		t.Fatalf("allowed domain: %v %v", outcome, err)
	}
	other := basicEmail("other-1@example.com", "person@other.test", "inbox@example.com",
		"Hi from elsewhere", "body", nil)
	if outcome, err := h.process(other); err != nil || outcome != OutcomeQuarantined {
		t.Fatalf("other domain: %v %v", outcome, err)
	}
	guest, err := h.store.UserByEmail(context.Background(), "person@friend.test")
	if err != nil || !guest.IsEmailGuest {
		t.Fatalf("domain guest missing: %+v %v", guest, err)
	}
}

func TestOutboxRetryBackoff(t *testing.T) {
	h := setup(t)
	if err := h.svc.EnqueueTest(context.Background(), "ops@example.com"); err != nil {
		t.Fatal(err)
	}
	h.sender.err = context.DeadlineExceeded
	if n, err := h.svc.SendOnce(context.Background()); err != nil || n != 0 {
		t.Fatalf("failed send: n=%d err=%v", n, err)
	}
	queued, _, failed, err := h.store.MailOutboxStats(context.Background())
	if err != nil || queued != 1 || failed != 0 {
		t.Fatalf("outbox after failure: queued=%d failed=%d err=%v", queued, failed, err)
	}
	// Simulate the backoff elapsing.
	if _, err := h.store.DB().ExecContext(context.Background(),
		`UPDATE mail_outbox SET available_at = ?`, database.Now()); err != nil {
		t.Fatal(err)
	}
	h.sender.err = nil
	if n, err := h.svc.SendOnce(context.Background()); err != nil || n != 1 {
		t.Fatalf("retry send: n=%d err=%v", n, err)
	}
	queued, sent, failed, err := h.store.MailOutboxStats(context.Background())
	if err != nil || queued != 0 || sent != 1 || failed != 0 {
		t.Fatalf("outbox after success: queued=%d sent=%d failed=%d err=%v", queued, sent, failed, err)
	}
}

func TestRequireDKIM(t *testing.T) {
	h := setup(t)
	h.cfg.Mail.RequireDKIM = true
	raw := basicEmail("dkim-1@example.com", "admin@example.com", "inbox@example.com", "Hello", "body", nil)
	outcome, err := h.process(raw)
	if err != nil || outcome != OutcomeQuarantined {
		t.Fatalf("missing dkim: %v %v", outcome, err)
	}
	raw = basicEmail("dkim-2@example.com", "admin@example.com", "inbox@example.com", "Hello", "body",
		map[string]string{"Authentication-Results": "mx.example.com; dkim=pass header.d=example.com"})
	outcome, err = h.process(raw)
	if err != nil || outcome != OutcomeProcessed {
		t.Fatalf("dkim pass: %v %v", outcome, err)
	}
}

func between(s, open, close string) string {
	i := strings.Index(s, open)
	if i < 0 {
		return ""
	}
	rest := s[i+len(open):]
	j := strings.Index(rest, close)
	if j < 0 {
		return ""
	}
	return rest[:j]
}

func TestManualSendQueuesCcAndBccWithoutLeakingBcc(t *testing.T) {
	h := setup(t)
	h.cfg.Mail.Outbound.ManualSend = true
	ids, err := h.svc.SendManual(context.Background(), ManualMessage{
		User: h.admin, Space: h.space,
		To:      []string{"to@example.com"},
		Cc:      []string{"cc@example.com"},
		Bcc:     []string{"bcc@example.com"},
		Subject: "Hello",
		Body:    "Body text",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 3 {
		t.Fatalf("expected 3 outbox rows, got %d", len(ids))
	}
	if _, err := h.svc.SendOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(h.sender.sent) != 3 {
		t.Fatalf("expected 3 sends, got %d", len(h.sender.sent))
	}
	for _, sent := range h.sender.sent {
		raw := string(sent.raw)
		if strings.Contains(strings.ToLower(raw), "auto-submitted") {
			t.Fatal("manual mail must not be marked auto-generated")
		}
		if strings.Contains(strings.ToLower(raw), "bcc:") {
			t.Fatal("bcc header leaked")
		}
	}
}

func TestNotificationThreadsHeadersAndHidesGuestHandles(t *testing.T) {
	h := setup(t)
	ctx := context.Background()
	post, err := h.store.CreatePost(ctx, store.CreatePostInput{
		SpaceID: h.space.ID, AuthorID: h.admin.ID, Content: "Propozycja publikowania", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	guest, err := h.store.CreateGuestUser(ctx, "guest@example.com", "Guest")
	if err != nil {
		t.Fatal(err)
	}
	original, err := h.store.CreateComment(ctx, store.CreateCommentInput{
		PostID: post.ID, AuthorID: guest.ID, Content: "Nie jestem zainteresowany.", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.AddMailThreadWithReferences(ctx, "inbound-guest@example.com", &post.ID, &original.ID,
		[]string{"root-mail@example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.CreateMailMessage(ctx, store.MailMessage{
		MessageID: "inbound-guest@example.com", FromEmail: "guest@example.com",
		Subject: "Odp: Inny temat", PostID: &post.ID, CommentID: &original.ID, Status: "processed",
	}); err != nil {
		t.Fatal(err)
	}
	reply, err := h.store.CreateComment(ctx, store.CreateCommentInput{
		PostID: post.ID, AuthorID: h.admin.ID, ParentID: &original.ID,
		Content: "@" + guest.Username + "\n\nCześć, rozumiem wątpliwości.", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.NotifyComment(ctx, h.admin, reply, post, h.space)
	if n, err := h.svc.SendOnce(ctx); err != nil || n != 1 {
		t.Fatalf("send: n=%d err=%v", n, err)
	}
	raw := string(h.sender.sent[0].raw)
	for _, want := range []string{
		"Subject: Re: Inny temat",
		"In-Reply-To: <inbound-guest@example.com>",
		"References: <root-mail@example.com> <inbound-guest@example.com>",
		"X-Relay-Post-Id: " + post.ID,
	} {
		if !strings.Contains(raw, want) {
			t.Fatalf("missing %q in outbound:\n%s", want, raw)
		}
	}
	for _, unwanted := range []string{"[relay:", "Open in Relay", "Reply to this email", "@" + guest.Username, "\n\n— "} {
		if strings.Contains(raw, unwanted) {
			t.Fatalf("unwanted %q leaked into outbound:\n%s", unwanted, raw)
		}
	}
	messageID := between(raw, "Message-ID: <", ">")
	thread, err := h.store.MailThreadByMessageID(ctx, messageID)
	if err != nil || thread.CommentID == nil || *thread.CommentID != reply.ID {
		t.Fatalf("outbound thread mapping: %+v %v", thread, err)
	}
	// A reply to the notification must land under the original guest comment.
	h.cfg.Mail.Policy = "open"
	outcome, err := h.process(basicEmail("guest-reply-2@example.com", "guest@example.com",
		"inbox+general@example.com", "Re: Propozycja publikowania", "Dziękuję",
		map[string]string{"In-Reply-To": "<" + messageID + ">"}))
	if err != nil || outcome != OutcomeProcessed {
		t.Fatalf("guest reply: %v %v", outcome, err)
	}
	comments, err := h.store.ListComments(ctx, post.ID, h.admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range comments {
		for _, r := range c.Replies {
			if r.Content == "Dziękuję" && r.ParentID != nil && *r.ParentID == original.ID {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("guest reply did not thread under original: %+v", comments)
	}
}

func TestManualReplySetsThreadHeaders(t *testing.T) {
	h := setup(t)
	h.cfg.Mail.Outbound.ManualSend = true
	ctx := context.Background()
	post, err := h.store.CreatePost(ctx, store.CreatePostInput{
		SpaceID: h.space.ID, AuthorID: h.admin.ID, Content: "Thread root", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	guest, err := h.store.CreateGuestUser(ctx, "lead@example.com", "Lead")
	if err != nil {
		t.Fatal(err)
	}
	original, err := h.store.CreateComment(ctx, store.CreateCommentInput{
		PostID: post.ID, AuthorID: guest.ID, Content: "Original email", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.AddMailThread(ctx, "lead-original@example.com", &post.ID, &original.ID); err != nil {
		t.Fatal(err)
	}
	reply, err := h.store.CreateComment(ctx, store.CreateCommentInput{
		PostID: post.ID, AuthorID: h.admin.ID, ParentID: &original.ID,
		Content: "Manual reply body", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.SendManual(ctx, ManualMessage{
		User: h.admin, Space: h.space, PostID: &post.ID, CommentID: &reply.ID,
		To: []string{"lead@example.com"}, Subject: "Re: Thread root", Body: "Manual reply body",
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := h.svc.SendOnce(ctx); err != nil || n != 1 {
		t.Fatalf("send: n=%d err=%v", n, err)
	}
	raw := string(h.sender.sent[0].raw)
	for _, want := range []string{
		"In-Reply-To: <lead-original@example.com>",
		"References: <lead-original@example.com>",
		"X-Relay-Post-Id: " + post.ID,
		"X-Relay-Comment-Id: " + reply.ID,
	} {
		if !strings.Contains(raw, want) {
			t.Fatalf("missing %q in manual outbound:\n%s", want, raw)
		}
	}
}
