package server_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worotyns/relay/internal/auth"
	"github.com/worotyns/relay/internal/config"
	"github.com/worotyns/relay/internal/database"
	"github.com/worotyns/relay/internal/events"
	"github.com/worotyns/relay/internal/media"
	"github.com/worotyns/relay/internal/server"
	"github.com/worotyns/relay/internal/storage"
	"github.com/worotyns/relay/internal/store"
)

type harness struct {
	t      *testing.T
	url    string
	cfg    *config.Config
	store  *store.Store
	server *httptest.Server
}

func newHarness(t *testing.T) *harness {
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

	db, err := database.Open(cfg.Database.Path, true, 5000)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := database.Migrate(context.Background(), db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	st := store.New(db)
	objects, err := storage.NewLocal(cfg.Storage.LocalPath)
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := events.NewHub()
	ev := events.NewService(st, hub, log)
	med := media.New(cfg, st, objects, log)
	authSvc := auth.New(cfg, st, log, nil)
	srv := server.New(server.Deps{
		Config: cfg, DB: db, Store: st, Auth: authSvc, Events: ev,
		Media: med, Objects: objects, Log: log,
	})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &harness{t: t, url: ts.URL, cfg: cfg, store: st, server: ts}
}

type client struct {
	t    *testing.T
	base string
	http *http.Client
	jar  *cookiejar.Jar
}

func (h *harness) user(email string) *client {
	h.t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &client{t: h.t, base: h.url, http: &http.Client{Jar: jar}, jar: jar}
	resp, body := c.do(http.MethodPost, "/api/v1/auth/dev-login", map[string]any{"email": email})
	if resp.StatusCode != http.StatusOK {
		h.t.Fatalf("dev login %s: %d %s", email, resp.StatusCode, body)
	}
	return c
}

func (c *client) csrf() string {
	u, _ := http.NewRequest(http.MethodGet, c.base, nil)
	for _, ck := range c.jar.Cookies(u.URL) {
		if ck.Name == "relay_csrf" {
			return ck.Value
		}
	}
	return ""
}

func (c *client) do(method, path string, payload any) (*http.Response, []byte) {
	c.t.Helper()
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			c.t.Fatalf("marshal: %v", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		c.t.Fatalf("request: %v", err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("X-CSRF-Token", c.csrf())
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp, out
}

func decode[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return v
}

func TestFirstUserIsInstanceAdmin(t *testing.T) {
	h := newHarness(t)
	c := h.user("admin@example.com")
	resp, body := c.do(http.MethodGet, "/api/v1/auth/me", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("me: %d %s", resp.StatusCode, body)
	}
	me := decode[struct {
		User struct {
			Username        string `json:"username"`
			IsInstanceAdmin bool   `json:"is_instance_admin"`
		} `json:"user"`
		Spaces []struct {
			Slug string `json:"slug"`
		} `json:"spaces"`
	}](t, body)
	if !me.User.IsInstanceAdmin {
		t.Fatal("first user should be instance admin")
	}
	if len(me.Spaces) != 2 {
		t.Fatalf("expected default Spaces, got %d", len(me.Spaces))
	}
}

func TestSpaceVisibilityAndWriteRoles(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	bob := h.user("bob@example.com")

	resp, body := alice.do(http.MethodPost, "/api/v1/spaces", map[string]any{
		"slug": "project-alpha", "name": "Project Alpha",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create space: %d %s", resp.StatusCode, body)
	}

	// Shared visibility: Bob can read without membership.
	resp, body = bob.do(http.MethodGet, "/api/v1/spaces/project-alpha/posts", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("read as non-member: %d %s", resp.StatusCode, body)
	}
	// But not write.
	resp, body = bob.do(http.MethodPost, "/api/v1/spaces/project-alpha/posts", map[string]any{"content": "hi"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-member write: got %d %s", resp.StatusCode, body)
	}

	resp, body = alice.do(http.MethodPost, "/api/v1/spaces/project-alpha/members", map[string]any{
		"username": "bob", "role": "member",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add member: %d %s", resp.StatusCode, body)
	}
	resp, body = bob.do(http.MethodPost, "/api/v1/spaces/project-alpha/posts", map[string]any{"content": "hello alpha"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("member write: %d %s", resp.StatusCode, body)
	}
	post := decode[struct {
		ID     string `json:"id"`
		Author struct {
			Username string `json:"username"`
		} `json:"author"`
	}](t, body)
	if post.Author.Username != "bob" {
		t.Fatalf("unexpected author %q", post.Author.Username)
	}

	// Read-only member cannot write.
	resp, body = alice.do(http.MethodPatch, "/api/v1/spaces/project-alpha/members/bob", map[string]any{"role": "readonly"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("demote: %d %s", resp.StatusCode, body)
	}
	resp, body = bob.do(http.MethodPost, "/api/v1/spaces/project-alpha/posts", map[string]any{"content": "nope"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("readonly write: got %d %s", resp.StatusCode, body)
	}
}

func TestCommentsSupportDeepReplies(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	resp, body := alice.do(http.MethodPost, "/api/v1/spaces/general/posts", map[string]any{"content": "root post"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	post := decode[struct {
		ID string `json:"id"`
	}](t, body)

	resp, body = alice.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/comments", map[string]any{"content": "top"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("comment: %d %s", resp.StatusCode, body)
	}
	top := decode[struct {
		ID string `json:"id"`
	}](t, body)

	resp, body = alice.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/comments", map[string]any{
		"content": "reply", "parent_id": top.ID,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("reply: %d %s", resp.StatusCode, body)
	}
	reply := decode[struct {
		ID string `json:"id"`
	}](t, body)

	resp, body = alice.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/comments", map[string]any{
		"content": "reply to reply", "parent_id": reply.ID,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("nested reply: %d %s", resp.StatusCode, body)
	}

	resp, body = alice.do(http.MethodGet, "/api/v1/posts/"+post.ID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("thread: %d %s", resp.StatusCode, body)
	}
	thread := decode[struct {
		Comments []struct {
			ID      string `json:"id"`
			Replies []struct {
				ID      string `json:"id"`
				Replies []struct {
					ID string `json:"id"`
				} `json:"replies"`
			} `json:"replies"`
		} `json:"comments"`
	}](t, body)
	if len(thread.Comments) != 1 || len(thread.Comments[0].Replies) != 1 ||
		len(thread.Comments[0].Replies[0].Replies) != 1 {
		t.Fatalf("unexpected thread shape: %s", body)
	}
	if thread.Comments[0].Replies[0].Replies[0].ID == "" {
		t.Fatalf("deep reply missing: %s", body)
	}
}

func TestVaultRequiresMembershipAndRegisteredRecipients(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	bob := h.user("bob@example.com")

	fp := strings.Repeat("A", 40)
	resp, body := alice.do(http.MethodPost, "/api/v1/keys", map[string]any{
		"fingerprint":        fp,
		"public_key_armored": "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\n" + strings.Repeat("x", 80) + "\n-----END PGP PUBLIC KEY BLOCK-----",
		"label":              "test",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register key: %d %s", resp.StatusCode, body)
	}

	resp, body = alice.do(http.MethodPost, "/api/v1/spaces/general/vault/notes", map[string]any{
		"encrypted_payload": "-----BEGIN PGP MESSAGE-----\n\nciphertext",
		"recipients":        []string{fp},
		"metadata":          map[string]any{"recipients": 1},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create note: %d %s", resp.StatusCode, body)
	}
	note := decode[struct {
		ID               string `json:"id"`
		EncryptedPayload string `json:"encrypted_payload"`
	}](t, body)
	if !strings.Contains(note.EncryptedPayload, "PGP MESSAGE") {
		t.Fatal("note payload was not stored")
	}

	// Unregistered recipient is rejected.
	resp, body = alice.do(http.MethodPost, "/api/v1/spaces/general/vault/notes", map[string]any{
		"encrypted_payload": "-----BEGIN PGP MESSAGE-----\n\nx",
		"recipients":        []string{strings.Repeat("B", 40)},
		"metadata":          map[string]any{},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unregistered recipient: got %d %s", resp.StatusCode, body)
	}

	// Non-member cannot read the Vault.
	resp, body = bob.do(http.MethodGet, "/api/v1/spaces/general/vault/notes", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-member vault read: got %d %s", resp.StatusCode, body)
	}
}

func TestUnauthenticatedAndCSRF(t *testing.T) {
	h := newHarness(t)
	jar, _ := cookiejar.New(nil)
	c := &client{t: t, base: h.url, http: &http.Client{Jar: jar}, jar: jar}

	resp, _ := c.do(http.MethodGet, "/api/v1/spaces", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list: got %d", resp.StatusCode)
	}

	// Log in, then omit the CSRF header on a mutation.
	resp, body := c.do(http.MethodPost, "/api/v1/auth/dev-login", map[string]any{"email": "csrf@example.com"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login: %d %s", resp.StatusCode, body)
	}
	req, _ := http.NewRequest(http.MethodPost, h.url+"/api/v1/spaces/general/posts",
		strings.NewReader(`{"content":"no csrf"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("missing CSRF: got %d", resp.StatusCode)
	}
}

func TestIdempotentPostCreate(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	body := mustJSON(t, map[string]any{"content": "exactly once"})
	send := func() int {
		req, _ := http.NewRequest(http.MethodPost, h.url+"/api/v1/spaces/general/posts", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "idem-1")
		req.Header.Set("X-CSRF-Token", alice.csrf())
		resp, err := alice.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			raw, _ := io.ReadAll(resp.Body)
			t.Fatalf("create: %d %s", resp.StatusCode, raw)
		}
		return resp.StatusCode
	}
	send()
	send()

	_, listBody := alice.do(http.MethodGet, "/api/v1/spaces/general/posts", nil)
	var page struct {
		Items []struct {
			Content string `json:"content"`
		} `json:"items"`
	}
	if err := json.Unmarshal(listBody, &page); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, p := range page.Items {
		if p.Content == "exactly once" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected one post after replay, got %d", count)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCommentMentionsAndReactions(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	bob := h.user("bob@example.com")
	if resp, body := bob.do(http.MethodGet, "/api/v1/spaces/general/posts", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("bob read: %d %s", resp.StatusCode, body)
	}

	resp, body := alice.do(http.MethodPost, "/api/v1/spaces/general/posts", map[string]any{"content": "post"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	post := decode[struct {
		ID string `json:"id"`
	}](t, body)

	resp, body = alice.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/comments",
		map[string]any{"content": "@bob take a look"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("comment with mention: %d %s", resp.StatusCode, body)
	}
	comment := decode[struct {
		ID       string `json:"id"`
		Mentions []struct {
			Username string `json:"username"`
		} `json:"mentions"`
	}](t, body)
	if len(comment.Mentions) != 1 || comment.Mentions[0].Username != "bob" {
		t.Fatalf("mention not resolved: %s", body)
	}

	resp, body = alice.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/reactions", map[string]any{"emoji": "fire"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("post reaction: %d %s", resp.StatusCode, body)
	}
	reaction := decode[struct {
		ID      string `json:"reaction_id"`
		Count   int    `json:"count"`
		Reacted bool   `json:"reacted"`
	}](t, body)
	if reaction.Count != 1 || !reaction.Reacted || reaction.ID == "" {
		t.Fatalf("unexpected reaction: %s", body)
	}
	// Idempotent toggle.
	resp, body = alice.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/reactions", map[string]any{"emoji": "fire"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reaction replay: %d %s", resp.StatusCode, body)
	}
	replay := decode[struct {
		Count int `json:"count"`
	}](t, body)
	if replay.Count != 1 {
		t.Fatalf("reaction should be idempotent, got %d", replay.Count)
	}

	resp, body = alice.do(http.MethodPost, "/api/v1/comments/"+comment.ID+"/reactions", map[string]any{"emoji": "fire"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("comment reaction: %d %s", resp.StatusCode, body)
	}
}

func TestAPITokenScopesAndBearerAuth(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")

	makeToken := func(scopes []string) string {
		resp, body := alice.do(http.MethodPost, "/api/v1/tokens", map[string]any{
			"name": "test", "scopes": scopes, "expires_days": 1,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create token: %d %s", resp.StatusCode, body)
		}
		out := decode[struct {
			Token string `json:"token"`
		}](t, body)
		if out.Token == "" {
			t.Fatal("raw token must be returned once")
		}
		return out.Token
	}

	readToken := makeToken([]string{"posts:read"})
	postBearer := func(token string) int {
		req, _ := http.NewRequest(http.MethodPost, h.url+"/api/v1/spaces/general/posts",
			strings.NewReader(`{"content":"bearer post"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		// No CSRF header: bearer tokens are exempt.
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	if got := postBearer(readToken); got != http.StatusForbidden {
		t.Fatalf("read-only token write: got %d", got)
	}
	writeToken := makeToken([]string{"posts:write"})
	if got := postBearer(writeToken); got != http.StatusCreated {
		t.Fatalf("write token post: got %d", got)
	}
}

func TestSSEReplayAndVaultFiltering(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	bob := h.user("bob@example.com")

	resp, body := alice.do(http.MethodPost, "/api/v1/spaces/general/posts", map[string]any{"content": "sse post"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	fp := strings.Repeat("C", 40)
	resp, body = alice.do(http.MethodPost, "/api/v1/keys", map[string]any{
		"fingerprint":        fp,
		"public_key_armored": "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\n" + strings.Repeat("x", 80) + "\n-----END PGP PUBLIC KEY BLOCK-----",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("key: %d %s", resp.StatusCode, body)
	}
	resp, body = alice.do(http.MethodPost, "/api/v1/spaces/general/vault/notes", map[string]any{
		"encrypted_payload": "-----BEGIN PGP MESSAGE-----\n\nsecret",
		"recipients":        []string{fp},
		"metadata":          map[string]any{},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("note: %d %s", resp.StatusCode, body)
	}

	// Member (alice) replays both events.
	lines, cancel := alice.stream(t, "0")
	defer cancel()
	if !waitForLine(lines, "event: vault.updated", 2*time.Second) {
		t.Fatal("member should receive vault.updated")
	}

	// Non-member (bob) must not receive vault.updated.
	lines, cancel = bob.stream(t, "0")
	defer cancel()
	if waitForLine(lines, "event: vault.updated", 400*time.Millisecond) {
		t.Fatal("non-member must not receive vault.updated")
	}
}

func (c *client) stream(t *testing.T, lastID string) (<-chan string, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/api/v1/events/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Last-Event-ID", lastID)
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("sse status: %d", resp.StatusCode)
	}
	ch := make(chan string, 32)
	go func() {
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			select {
			case ch <- sc.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch, cancel
}

func waitForLine(ch <-chan string, want string, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case line, ok := <-ch:
			if !ok {
				return false
			}
			if line == want {
				return true
			}
		case <-timer.C:
			return false
		}
	}
}

func TestAgentMentionCreatesDurableRunAndJob(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")

	resp, body := alice.do(http.MethodPost, "/api/v1/agents", map[string]any{
		"username": "research-agent", "display_name": "Research Agent",
		"provider": "openrouter", "model": "test/model",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create agent: %d %s", resp.StatusCode, body)
	}
	agent := decode[struct {
		ID string `json:"id"`
	}](t, body)

	resp, body = alice.do(http.MethodPost, "/api/v1/spaces/general/agents", map[string]any{
		"agent_id": agent.ID, "enabled": true,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("assign agent: %d %s", resp.StatusCode, body)
	}

	resp, body = alice.do(http.MethodPost, "/api/v1/spaces/general/posts", map[string]any{
		"content": "@research-agent please summarise the stream",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post mention: %d %s", resp.StatusCode, body)
	}
	post := decode[struct {
		ID string `json:"id"`
	}](t, body)

	var runCount, jobCount int
	if err := h.store.DB().QueryRow(`SELECT COUNT(*) FROM agent_runs WHERE trigger_post_id = ? AND status = 'queued'`, post.ID).Scan(&runCount); err != nil {
		t.Fatal(err)
	}
	if err := h.store.DB().QueryRow(`SELECT COUNT(*) FROM jobs WHERE type = 'agent.run' AND status = 'queued'`).Scan(&jobCount); err != nil {
		t.Fatal(err)
	}
	if runCount != 1 || jobCount != 1 {
		t.Fatalf("expected one queued run and job, got run=%d job=%d", runCount, jobCount)
	}
}

func TestVaultRevisionConcurrency(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	fp := strings.Repeat("D", 40)
	resp, body := alice.do(http.MethodPost, "/api/v1/keys", map[string]any{
		"fingerprint":        fp,
		"public_key_armored": "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\n" + strings.Repeat("x", 80) + "\n-----END PGP PUBLIC KEY BLOCK-----",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("key: %d %s", resp.StatusCode, body)
	}
	resp, body = alice.do(http.MethodPost, "/api/v1/spaces/general/vault/notes", map[string]any{
		"encrypted_payload": "-----BEGIN PGP MESSAGE-----\n\nv1",
		"recipients":        []string{fp},
		"metadata":          map[string]any{"version": 1},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	note := decode[struct {
		ID              string `json:"id"`
		CurrentRevision int    `json:"current_revision"`
	}](t, body)
	if note.CurrentRevision != 1 {
		t.Fatalf("expected revision 1, got %d", note.CurrentRevision)
	}

	update := map[string]any{
		"encrypted_payload": "-----BEGIN PGP MESSAGE-----\n\nv2",
		"recipients":        []string{fp},
		"base_revision":     99,
	}
	resp, body = alice.do(http.MethodPut, "/api/v1/vault/notes/"+note.ID, update)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("stale revision: got %d %s", resp.StatusCode, body)
	}

	update["base_revision"] = 1
	resp, body = alice.do(http.MethodPut, "/api/v1/vault/notes/"+note.ID, update)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update: %d %s", resp.StatusCode, body)
	}
	updated := decode[struct {
		CurrentRevision int `json:"current_revision"`
	}](t, body)
	if updated.CurrentRevision != 2 {
		t.Fatalf("expected revision 2, got %d", updated.CurrentRevision)
	}
}

func TestPinWatchAndTaskToggle(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")

	resp, body := alice.do(http.MethodPost, "/api/v1/spaces/general/posts", map[string]any{
		"content": "- [ ] first\n- [ ] second",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	post := decode[struct {
		ID string `json:"id"`
	}](t, body)

	// Toggle the second task item.
	resp, body = alice.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/tasks/1/toggle", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("toggle: %d %s", resp.StatusCode, body)
	}
	updated := decode[struct {
		Content string `json:"content"`
	}](t, body)
	if updated.Content != "- [ ] first\n- [x] second" {
		t.Fatalf("unexpected content: %q", updated.Content)
	}

	// Pin and list pinned posts.
	resp, body = alice.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/pin", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pin: %d %s", resp.StatusCode, body)
	}
	resp, body = alice.do(http.MethodGet, "/api/v1/spaces/general/pinned", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pinned list: %d %s", resp.StatusCode, body)
	}
	page := decode[struct {
		Items []struct {
			ID       string `json:"id"`
			PinnedAt string `json:"pinned_at"`
		} `json:"items"`
	}](t, body)
	if len(page.Items) != 1 || page.Items[0].ID != post.ID || page.Items[0].PinnedAt == "" {
		t.Fatalf("unexpected pinned page: %s", body)
	}

	// Watch the thread; GET /posts/:id exposes the watching flag.
	resp, body = alice.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/watch", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("watch: %d %s", resp.StatusCode, body)
	}
	resp, body = alice.do(http.MethodGet, "/api/v1/posts/"+post.ID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("thread: %d %s", resp.StatusCode, body)
	}
	thread := decode[struct {
		Watching bool `json:"watching"`
	}](t, body)
	if !thread.Watching {
		t.Fatal("thread should be watched")
	}

	resp, body = alice.do(http.MethodDelete, "/api/v1/posts/"+post.ID+"/pin", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unpin: %d %s", resp.StatusCode, body)
	}
	resp, body = alice.do(http.MethodDelete, "/api/v1/posts/"+post.ID+"/watch", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unwatch: %d %s", resp.StatusCode, body)
	}
}

func TestAgentMentionAutoAssignsOnFirstMention(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	resp, body := alice.do(http.MethodPost, "/api/v1/agents", map[string]any{
		"username": "helper-agent", "display_name": "Helper", "model": "test/model",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("agent: %d %s", resp.StatusCode, body)
	}
	// No POST /spaces/general/agents on purpose.
	resp, body = alice.do(http.MethodPost, "/api/v1/spaces/general/posts", map[string]any{
		"content": "@helper-agent ping",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	post := decode[struct {
		ID string `json:"id"`
	}](t, body)
	var runs, assigned int
	if err := h.store.DB().QueryRow(`SELECT COUNT(*) FROM agent_runs WHERE trigger_post_id = ?`, post.ID).Scan(&runs); err != nil {
		t.Fatal(err)
	}
	if err := h.store.DB().QueryRow(`SELECT COUNT(*) FROM space_agents WHERE space_id = (SELECT id FROM spaces WHERE slug='general')`).Scan(&assigned); err != nil {
		t.Fatal(err)
	}
	if runs != 1 || assigned != 1 {
		t.Fatalf("expected auto-assignment and one run, got runs=%d assigned=%d", runs, assigned)
	}
}

func TestRetryFailedAgentRun(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	resp, body := alice.do(http.MethodPost, "/api/v1/agents", map[string]any{
		"username": "retry-agent", "display_name": "Retry", "model": "test/model",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("agent: %d %s", resp.StatusCode, body)
	}
	agent := decode[struct {
		ID string `json:"id"`
	}](t, body)
	space, err := h.store.SpaceBySlug(context.Background(), "general", aliceUserID(t, h, alice))
	if err != nil {
		t.Fatal(err)
	}
	run, err := h.store.CreateRun(context.Background(), agent.ID, space.ID, nil, nil, "try again", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.FinishRun(context.Background(), run.ID, "failed", "", "", "provider error", 1, 0, 0); err != nil {
		t.Fatal(err)
	}
	resp, body = alice.do(http.MethodPost, "/api/v1/agent-runs/"+run.ID+"/retry", nil)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("retry: %d %s", resp.StatusCode, body)
	}
	retry := decode[struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}](t, body)
	if retry.ID == run.ID || retry.Status != "queued" {
		t.Fatalf("unexpected retry run: %+v", retry)
	}
}

func aliceUserID(t *testing.T, h *harness, c *client) string {
	t.Helper()
	resp, body := c.do(http.MethodGet, "/api/v1/auth/me", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("me: %d %s", resp.StatusCode, body)
	}
	me := decode[struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}](t, body)
	return me.User.ID
}

func TestEncryptedPostSecret(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	bob := h.user("bob@example.com")
	fp := strings.Repeat("E", 40)
	resp, body := alice.do(http.MethodPost, "/api/v1/keys", map[string]any{
		"fingerprint":        fp,
		"public_key_armored": "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\n" + strings.Repeat("x", 80) + "\n-----END PGP PUBLIC KEY BLOCK-----",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("key: %d %s", resp.StatusCode, body)
	}
	resp, body = alice.do(http.MethodPost, "/api/v1/spaces/general/posts", map[string]any{"content": "post with secret"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	post := decode[struct {
		ID string `json:"id"`
	}](t, body)

	resp, body = alice.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/secrets", map[string]any{
		"encrypted_payload": "-----BEGIN PGP MESSAGE-----\n\nciphertext",
		"recipients":        []string{fp},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("secret: %d %s", resp.StatusCode, body)
	}
	secret := decode[struct {
		ID      string `json:"id"`
		Payload string `json:"encrypted_payload"`
	}](t, body)
	if secret.ID == "" || !strings.Contains(secret.Payload, "PGP MESSAGE") {
		t.Fatalf("bad secret response: %s", body)
	}

	// Metadata is included in the post, ciphertext is not.
	resp, body = alice.do(http.MethodGet, "/api/v1/posts/"+post.ID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("thread: %d %s", resp.StatusCode, body)
	}
	thread := decode[struct {
		Post struct {
			Secrets []struct {
				ID             string `json:"id"`
				RecipientCount int    `json:"recipient_count"`
				Payload        string `json:"encrypted_payload"`
			} `json:"secrets"`
		} `json:"post"`
	}](t, body)
	if len(thread.Post.Secrets) != 1 || thread.Post.Secrets[0].ID != secret.ID ||
		thread.Post.Secrets[0].RecipientCount != 1 || thread.Post.Secrets[0].Payload != "" {
		t.Fatalf("unexpected secret metadata: %s", body)
	}

	// Non-members cannot fetch ciphertext.
	resp, _ = bob.do(http.MethodGet, "/api/v1/secrets/"+secret.ID, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-member secret read: got %d", resp.StatusCode)
	}

	resp, _ = alice.do(http.MethodGet, "/api/v1/secrets/"+secret.ID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("member secret read: got %d", resp.StatusCode)
	}
	resp, _ = alice.do(http.MethodDelete, "/api/v1/secrets/"+secret.ID, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete secret: got %d", resp.StatusCode)
	}
}

func TestAttachMediaToExistingPost(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	aliceID := aliceUserID(t, h, alice)
	resp, body := alice.do(http.MethodPost, "/api/v1/spaces/general/posts", map[string]any{"content": "attach later"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	post := decode[struct {
		ID string `json:"id"`
	}](t, body)

	att, err := h.store.CreateAttachment(context.Background(), aliceID, "media/test-attach.txt", "note.txt", "text/plain", 4, "{}")
	if err != nil {
		t.Fatal(err)
	}
	resp, body = alice.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/attachments", map[string]any{
		"attachment_ids": []string{att.ID},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("attach: %d %s", resp.StatusCode, body)
	}
	updated := decode[struct {
		Attachments []struct {
			ID string `json:"id"`
		} `json:"attachments"`
	}](t, body)
	if len(updated.Attachments) != 1 || updated.Attachments[0].ID != att.ID {
		t.Fatalf("attachment missing: %s", body)
	}

	resp, body = alice.do(http.MethodDelete, "/api/v1/posts/"+post.ID+"/attachments/"+att.ID, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("detach: %d %s", resp.StatusCode, body)
	}
}

func TestArchivePostHidesButKeepsThread(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	resp, body := alice.do(http.MethodPost, "/api/v1/spaces/general/posts", map[string]any{"content": "find me later"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	post := decode[struct {
		ID string `json:"id"`
	}](t, body)

	resp, body = alice.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/archive", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("archive: %d %s", resp.StatusCode, body)
	}
	archived := decode[struct {
		ArchivedAt string `json:"archived_at"`
	}](t, body)
	if archived.ArchivedAt == "" {
		t.Fatal("archived_at missing")
	}

	resp, body = alice.do(http.MethodGet, "/api/v1/spaces/general/posts", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("active list: %d %s", resp.StatusCode, body)
	}
	page := decode[struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}](t, body)
	if len(page.Items) != 0 {
		t.Fatalf("archived post leaked into active list: %s", body)
	}

	resp, body = alice.do(http.MethodGet, "/api/v1/spaces/general/posts?archived=1", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("archived list: %d %s", resp.StatusCode, body)
	}
	page = decode[struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}](t, body)
	if len(page.Items) != 1 || page.Items[0].ID != post.ID {
		t.Fatalf("archived list missing post: %s", body)
	}

	resp, _ = alice.do(http.MethodGet, "/api/v1/posts/"+post.ID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("archived thread should stay readable: %d", resp.StatusCode)
	}
	resp, _ = alice.do(http.MethodDelete, "/api/v1/posts/"+post.ID+"/archive", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("restore: %d", resp.StatusCode)
	}
}

func TestMovePostBetweenSpaces(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	bob := h.user("bob@example.com")
	bobID := aliceUserID(t, h, bob)

	for _, spec := range []struct{ slug, name string }{
		{"move-source", "Move Source"},
		{"move-target", "Move Target"},
	} {
		resp, body := alice.do(http.MethodPost, "/api/v1/spaces", map[string]any{
			"slug": spec.slug, "name": spec.name,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create %s: %d %s", spec.slug, resp.StatusCode, body)
		}
	}
	resp, body := alice.do(http.MethodPost, "/api/v1/spaces/move-source/members", map[string]any{
		"username": "bob", "role": "member",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add bob to source: %d %s", resp.StatusCode, body)
	}

	resp, body = bob.do(http.MethodPost, "/api/v1/spaces/move-source/posts", map[string]any{
		"content": "move this thread", "tag_slugs": []string{"alpha"},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	post := decode[struct {
		ID string `json:"id"`
	}](t, body)

	att, err := h.store.CreateAttachment(context.Background(), bobID, "media/move-test.txt",
		"move.txt", "text/plain", 4, "{}")
	if err != nil {
		t.Fatal(err)
	}
	resp, body = bob.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/attachments", map[string]any{
		"attachment_ids": []string{att.ID},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("attach: %d %s", resp.StatusCode, body)
	}
	resp, body = alice.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/comments", map[string]any{
		"content": "keep this comment",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("comment: %d %s", resp.StatusCode, body)
	}
	resp, body = alice.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/pin", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pin: %d %s", resp.StatusCode, body)
	}

	// The author needs write access in the target Space.
	resp, body = bob.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/move", map[string]any{
		"space_slug": "move-target",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-member target move: got %d %s", resp.StatusCode, body)
	}
	resp, body = alice.do(http.MethodPost, "/api/v1/spaces/move-target/members", map[string]any{
		"username": "bob", "role": "readonly",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add readonly target member: %d %s", resp.StatusCode, body)
	}
	resp, body = bob.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/move", map[string]any{
		"space_slug": "move-target",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("read-only target move: got %d %s", resp.StatusCode, body)
	}

	// Archived posts must be restored first.
	resp, body = bob.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/archive", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("archive: %d %s", resp.StatusCode, body)
	}
	resp, body = bob.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/move", map[string]any{
		"space_slug": "move-target",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("archived move: got %d %s", resp.StatusCode, body)
	}
	resp, body = bob.do(http.MethodDelete, "/api/v1/posts/"+post.ID+"/archive", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("restore: %d %s", resp.StatusCode, body)
	}

	resp, body = alice.do(http.MethodPatch, "/api/v1/spaces/move-target/members/bob", map[string]any{
		"role": "member",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("promote bob in target: %d %s", resp.StatusCode, body)
	}

	resp, body = bob.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/move", map[string]any{
		"space_slug": "move-target",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("move: %d %s", resp.StatusCode, body)
	}
	moved := decode[struct {
		ID    string `json:"id"`
		Space struct {
			Slug string `json:"slug"`
		} `json:"space"`
		PinnedAt     *string `json:"pinned_at"`
		CommentCount int     `json:"comment_count"`
		Tags         []struct {
			Slug string `json:"slug"`
		} `json:"tags"`
		Attachments []struct {
			ID string `json:"id"`
		} `json:"attachments"`
	}](t, body)
	if moved.ID != post.ID || moved.Space.Slug != "move-target" {
		t.Fatalf("unexpected moved post: %s", body)
	}
	if moved.PinnedAt != nil {
		t.Fatalf("pin should be cleared on move: %s", body)
	}
	if moved.CommentCount != 1 || len(moved.Tags) != 1 || moved.Tags[0].Slug != "alpha" ||
		len(moved.Attachments) != 1 || moved.Attachments[0].ID != att.ID {
		t.Fatalf("thread data did not survive the move: %s", body)
	}

	// The event is persisted for SSE replay.
	lines, cancel := alice.stream(t, "0")
	defer cancel()
	if !waitForLine(lines, "event: post.moved", 2*time.Second) {
		t.Fatal("post.moved event was not emitted")
	}

	resp, body = alice.do(http.MethodGet, "/api/v1/posts/"+post.ID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("thread: %d %s", resp.StatusCode, body)
	}
	thread := decode[struct {
		Post struct {
			Space struct {
				Slug string `json:"slug"`
			} `json:"space"`
		} `json:"post"`
		Comments []struct {
			ID string `json:"id"`
		} `json:"comments"`
	}](t, body)
	if thread.Post.Space.Slug != "move-target" || len(thread.Comments) != 1 {
		t.Fatalf("unexpected thread after move: %s", body)
	}

	resp, body = alice.do(http.MethodGet, "/api/v1/spaces/move-source/posts", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("source list: %d %s", resp.StatusCode, body)
	}
	if containsPostID(body, post.ID) {
		t.Fatalf("moved post still appears in source: %s", body)
	}
	resp, body = alice.do(http.MethodGet, "/api/v1/spaces/move-target/posts?tag=alpha", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("target tag list: %d %s", resp.StatusCode, body)
	}
	if !containsPostID(body, post.ID) {
		t.Fatalf("moved post missing from target: %s", body)
	}
}

func TestMovePostSpaceAdminOfBoth(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	bob := h.user("bob@example.com")
	carol := h.user("carol@example.com")
	dave := h.user("dave@example.com")

	for _, spec := range []struct{ slug, name string }{
		{"admin-source", "Admin Source"},
		{"admin-target", "Admin Target"},
	} {
		resp, body := alice.do(http.MethodPost, "/api/v1/spaces", map[string]any{
			"slug": spec.slug, "name": spec.name,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create %s: %d %s", spec.slug, resp.StatusCode, body)
		}
	}
	for _, slug := range []string{"admin-source", "admin-target"} {
		for _, username := range []string{"bob", "carol", "dave"} {
			role := "member"
			if username == "carol" || (username == "dave" && slug == "admin-source") {
				role = "admin"
			}
			resp, body := alice.do(http.MethodPost, "/api/v1/spaces/"+slug+"/members", map[string]any{
				"username": username, "role": role,
			})
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("add %s to %s: %d %s", username, slug, resp.StatusCode, body)
			}
		}
	}

	resp, body := bob.do(http.MethodPost, "/api/v1/spaces/admin-source/posts", map[string]any{
		"content": "carol can move this",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	post := decode[struct {
		ID string `json:"id"`
	}](t, body)

	resp, body = carol.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/move", map[string]any{
		"space_slug": "admin-target",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin of both move: %d %s", resp.StatusCode, body)
	}

	resp, body = dave.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/move", map[string]any{
		"space_slug": "admin-source",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("admin of one Space move: got %d %s", resp.StatusCode, body)
	}
}

func TestMovePostRejectsEncryptedSecret(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	bob := h.user("bob@example.com")
	fp := strings.Repeat("A", 40)

	resp, body := alice.do(http.MethodPost, "/api/v1/keys", map[string]any{
		"fingerprint":        fp,
		"public_key_armored": "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\n" + strings.Repeat("x", 80) + "\n-----END PGP PUBLIC KEY BLOCK-----",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("key: %d %s", resp.StatusCode, body)
	}
	for _, spec := range []struct{ slug, name string }{
		{"secret-source", "Secret Source"},
		{"secret-target", "Secret Target"},
	} {
		resp, body := alice.do(http.MethodPost, "/api/v1/spaces", map[string]any{
			"slug": spec.slug, "name": spec.name,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create %s: %d %s", spec.slug, resp.StatusCode, body)
		}
	}
	for _, slug := range []string{"secret-source", "secret-target"} {
		resp, body = alice.do(http.MethodPost, "/api/v1/spaces/"+slug+"/members", map[string]any{
			"username": "bob", "role": "member",
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("add bob to %s: %d %s", slug, resp.StatusCode, body)
		}
	}

	resp, body = bob.do(http.MethodPost, "/api/v1/spaces/secret-source/posts", map[string]any{
		"content": "secret thread",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	post := decode[struct {
		ID string `json:"id"`
	}](t, body)
	resp, body = alice.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/secrets", map[string]any{
		"encrypted_payload": "-----BEGIN PGP MESSAGE-----\n\nciphertext",
		"recipients":        []string{fp},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("secret: %d %s", resp.StatusCode, body)
	}

	resp, body = bob.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/move", map[string]any{
		"space_slug": "secret-target",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("move with secret: got %d %s", resp.StatusCode, body)
	}
	resp, body = bob.do(http.MethodGet, "/api/v1/posts/"+post.ID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("thread: %d %s", resp.StatusCode, body)
	}
	thread := decode[struct {
		Post struct {
			Space struct {
				Slug string `json:"slug"`
			} `json:"space"`
		} `json:"post"`
	}](t, body)
	if thread.Post.Space.Slug != "secret-source" {
		t.Fatalf("post moved despite secret: %s", body)
	}
}

func containsPostID(raw []byte, id string) bool {
	var page struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return false
	}
	for _, item := range page.Items {
		if item.ID == id {
			return true
		}
	}
	return false
}

func TestSpaceReactionPalette(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	resp, body := alice.do(http.MethodPatch, "/api/v1/spaces/general", map[string]any{
		"reaction_emojis": []string{"fire"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reactions patch: %d %s", resp.StatusCode, body)
	}
	space := decode[struct {
		Reactions []string `json:"reaction_emojis"`
	}](t, body)
	if len(space.Reactions) != 1 || space.Reactions[0] != "fire" {
		t.Fatalf("unexpected reactions: %s", body)
	}

	resp, body = alice.do(http.MethodPost, "/api/v1/spaces/general/posts", map[string]any{"content": "react"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	post := decode[struct {
		ID string `json:"id"`
	}](t, body)

	resp, body = alice.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/reactions", map[string]any{"emoji": "heart"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("disallowed reaction: got %d %s", resp.StatusCode, body)
	}
	resp, body = alice.do(http.MethodPost, "/api/v1/posts/"+post.ID+"/reactions", map[string]any{"emoji": "fire"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("allowed reaction: %d %s", resp.StatusCode, body)
	}
}

func TestAgentMCPSelectionAPI(t *testing.T) {
	h := newHarness(t)
	h.cfg.Agents.MCPServers = []config.MCPServerConfig{{
		ID: "search", Name: "Search", URL: "https://search.example/mcp",
	}}
	alice := h.user("alice@example.com")
	resp, body := alice.do(http.MethodGet, "/api/v1/mcp-servers", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mcp servers: %d %s", resp.StatusCode, body)
	}
	servers := decode[struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}](t, body)
	if len(servers.Items) != 1 || servers.Items[0].ID != "search" {
		t.Fatalf("unexpected servers: %s", body)
	}
	resp, body = alice.do(http.MethodPost, "/api/v1/agents", map[string]any{
		"username": "mcp-agent", "display_name": "MCP Agent", "model": "test/model",
		"mcp_servers": []string{"search"},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create agent: %d %s", resp.StatusCode, body)
	}
	agent := decode[struct {
		MCPServers []string `json:"mcp_servers"`
	}](t, body)
	if len(agent.MCPServers) != 1 || agent.MCPServers[0] != "search" {
		t.Fatalf("mcp selection missing: %s", body)
	}
	resp, body = alice.do(http.MethodPost, "/api/v1/agents", map[string]any{
		"username": "bad-mcp", "display_name": "Bad", "model": "test/model",
		"mcp_servers": []string{"nope"},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown mcp server: got %d %s", resp.StatusCode, body)
	}
}

func TestArtifactAPIRevisionBacklinksAndPermissions(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	bob := h.user("bob@example.com")

	resp, body := bob.do(http.MethodPost, "/api/v1/spaces/general/artifacts", map[string]any{
		"slug": "guide", "title": "Guide", "description": "How to", "content_md": "v1",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-member create: got %d %s", resp.StatusCode, body)
	}

	resp, body = alice.do(http.MethodPost, "/api/v1/spaces/general/artifacts", map[string]any{
		"slug": "guide", "title": "Guide", "description": "How to", "content_md": "v1",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	artifact := decode[struct {
		ID              string `json:"id"`
		Slug            string `json:"slug"`
		CurrentRevision int    `json:"current_revision"`
		ContentMD       string `json:"content_md"`
	}](t, body)
	if artifact.CurrentRevision != 1 || artifact.Slug != "guide" || artifact.ContentMD != "v1" {
		t.Fatalf("unexpected artifact: %s", body)
	}

	// Any authenticated user may read.
	resp, body = bob.do(http.MethodGet, "/api/v1/artifacts/"+artifact.ID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("read: %d %s", resp.StatusCode, body)
	}
	resp, body = bob.do(http.MethodGet, "/api/v1/spaces/general/artifacts", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}
	list := decode[struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}](t, body)
	if len(list.Items) != 1 || list.Items[0].ID != artifact.ID {
		t.Fatalf("unexpected list: %s", body)
	}

	// Non-members cannot update.
	resp, body = bob.do(http.MethodPut, "/api/v1/artifacts/"+artifact.ID, map[string]any{
		"title": "Hacked", "content_md": "nope", "base_revision": 1,
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-member update: got %d %s", resp.StatusCode, body)
	}

	// Stale revisions conflict.
	resp, body = alice.do(http.MethodPut, "/api/v1/artifacts/"+artifact.ID, map[string]any{
		"title": "Guide v2", "description": "How to", "content_md": "v2", "base_revision": 99,
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("stale update: got %d %s", resp.StatusCode, body)
	}
	resp, body = alice.do(http.MethodPut, "/api/v1/artifacts/"+artifact.ID, map[string]any{
		"title": "Guide v2", "description": "How to", "content_md": "v2", "base_revision": 1,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update: %d %s", resp.StatusCode, body)
	}
	updated := decode[struct {
		CurrentRevision int `json:"current_revision"`
	}](t, body)
	if updated.CurrentRevision != 2 {
		t.Fatalf("expected revision 2, got %d", updated.CurrentRevision)
	}

	resp, body = alice.do(http.MethodGet, "/api/v1/artifacts/"+artifact.ID+"/revisions", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revisions: %d %s", resp.StatusCode, body)
	}
	revisions := decode[struct {
		Items []struct {
			Revision int `json:"revision"`
		} `json:"items"`
	}](t, body)
	if len(revisions.Items) != 2 || revisions.Items[0].Revision != 2 {
		t.Fatalf("unexpected revisions: %s", body)
	}

	// A post reference is hydrated and produces a backlink.
	resp, body = alice.do(http.MethodPost, "/api/v1/spaces/general/posts", map[string]any{
		"content": "read $guide.md please",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	post := decode[struct {
		ID        string `json:"id"`
		Artifacts []struct {
			ID    string `json:"id"`
			Slug  string `json:"slug"`
			Title string `json:"title"`
		} `json:"artifacts"`
	}](t, body)
	if len(post.Artifacts) != 1 || post.Artifacts[0].ID != artifact.ID {
		t.Fatalf("post artifact metadata missing: %s", body)
	}
	resp, body = alice.do(http.MethodGet, "/api/v1/artifacts/"+artifact.ID+"/backlinks", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("backlinks: %d %s", resp.StatusCode, body)
	}
	backlinks := decode[struct {
		Items []struct {
			SourceType string `json:"source_type"`
			SourceID   string `json:"source_id"`
			PostID     string `json:"post_id"`
		} `json:"items"`
	}](t, body)
	if len(backlinks.Items) != 1 || backlinks.Items[0].SourceType != "post" ||
		backlinks.Items[0].PostID != post.ID {
		t.Fatalf("unexpected backlinks: %s", body)
	}

	// Only the author or Space admin may delete.
	resp, body = bob.do(http.MethodDelete, "/api/v1/artifacts/"+artifact.ID, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-member delete: got %d %s", resp.StatusCode, body)
	}
	resp, body = alice.do(http.MethodDelete, "/api/v1/artifacts/"+artifact.ID, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %d %s", resp.StatusCode, body)
	}
	resp, _ = alice.do(http.MethodGet, "/api/v1/artifacts/"+artifact.ID, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("deleted artifact read: got %d", resp.StatusCode)
	}
}

func TestArtifactAttachmentAPI(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	aliceID := aliceUserID(t, h, alice)

	resp, body := alice.do(http.MethodPost, "/api/v1/spaces/general/artifacts", map[string]any{
		"slug": "attachments", "title": "Attachments", "content_md": "body",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	artifact := decode[struct {
		ID string `json:"id"`
	}](t, body)

	att, err := h.store.CreateAttachment(context.Background(), aliceID, "media/artifact.txt", "artifact.txt", "text/plain", 4, "{}")
	if err != nil {
		t.Fatal(err)
	}
	resp, body = alice.do(http.MethodPost, "/api/v1/artifacts/"+artifact.ID+"/attachments", map[string]any{
		"attachment_ids": []string{att.ID},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("attach: %d %s", resp.StatusCode, body)
	}
	withAttachment := decode[struct {
		Attachments []struct {
			ID string `json:"id"`
		} `json:"attachments"`
	}](t, body)
	if len(withAttachment.Attachments) != 1 || withAttachment.Attachments[0].ID != att.ID {
		t.Fatalf("attachment missing: %s", body)
	}

	resp, body = alice.do(http.MethodDelete,
		"/api/v1/artifacts/"+artifact.ID+"/attachments/"+att.ID, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("detach: %d %s", resp.StatusCode, body)
	}
	resp, body = alice.do(http.MethodGet, "/api/v1/artifacts/"+artifact.ID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get: %d %s", resp.StatusCode, body)
	}
	after := decode[struct {
		Attachments []struct {
			ID string `json:"id"`
		} `json:"attachments"`
	}](t, body)
	if len(after.Attachments) != 0 {
		t.Fatalf("attachment was not removed: %s", body)
	}
}

func TestArtifactTokenScopesAreAccepted(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	makeToken := func(scopes []string) string {
		resp, body := alice.do(http.MethodPost, "/api/v1/tokens", map[string]any{
			"name": "artifacts", "scopes": scopes, "expires_days": 1,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create token: %d %s", resp.StatusCode, body)
		}
		return decode[struct {
			Token string `json:"token"`
		}](t, body).Token
	}
	createArtifact := func(token, slug string) int {
		req, _ := http.NewRequest(http.MethodPost, h.url+"/api/v1/spaces/general/artifacts",
			strings.NewReader(`{"slug":"`+slug+`","title":"Token","content_md":"body"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}

	readToken := makeToken([]string{"artifacts:read"})
	if got := createArtifact(readToken, "read-only"); got != http.StatusForbidden {
		t.Fatalf("artifacts:read should not write, got %d", got)
	}
	writeToken := makeToken([]string{"artifacts:write"})
	if got := createArtifact(writeToken, "writer"); got != http.StatusCreated {
		t.Fatalf("artifacts:write should create, got %d", got)
	}
}

func TestEmailNotificationPrefsMerge(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	resp, body := alice.do(http.MethodGet, "/api/v1/notifications/email", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get email prefs: %d %s", resp.StatusCode, body)
	}
	prefs := decode[struct {
		Email    bool `json:"email"`
		Mentions bool `json:"mentions"`
		Replies  bool `json:"replies"`
		Watch    bool `json:"watch"`
	}](t, body)
	if prefs.Email || !prefs.Watch {
		t.Fatalf("unexpected defaults: %+v", prefs)
	}
	resp, body = alice.do(http.MethodPatch, "/api/v1/notifications/email", map[string]any{"email": true})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch email prefs: %d %s", resp.StatusCode, body)
	}
	// The general prefs endpoint must not reset fields it did not mention.
	resp, body = alice.do(http.MethodPatch, "/api/v1/notifications/preferences", map[string]any{"mentions": false})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch prefs: %d %s", resp.StatusCode, body)
	}
	resp, body = alice.do(http.MethodGet, "/api/v1/notifications/email", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get email prefs: %d %s", resp.StatusCode, body)
	}
	prefs = decode[struct {
		Email    bool `json:"email"`
		Mentions bool `json:"mentions"`
		Replies  bool `json:"replies"`
		Watch    bool `json:"watch"`
	}](t, body)
	if !prefs.Email || prefs.Mentions {
		t.Fatalf("prefs did not merge: %+v", prefs)
	}
}

func TestAgentToolPermissionsAPI(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice@example.com")
	resp, body := alice.do(http.MethodGet, "/api/v1/agent-tools", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("agent tools: %d %s", resp.StatusCode, body)
	}
	tools := decode[struct {
		Items []struct {
			Name string `json:"name"`
		} `json:"items"`
		Default []string `json:"default"`
	}](t, body)
	if len(tools.Items) == 0 || len(tools.Default) == 0 {
		t.Fatalf("empty tool catalog: %s", body)
	}
	resp, body = alice.do(http.MethodPost, "/api/v1/agents", map[string]any{
		"username": "perm-agent", "display_name": "Perm", "model": "test/model",
		"tool_permissions": map[string]any{"allow": []string{"relay.post.get", "relay.post.create"}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	agent := decode[struct {
		ToolPermissions struct {
			Allow []string `json:"allow"`
		} `json:"tool_permissions"`
	}](t, body)
	if len(agent.ToolPermissions.Allow) != 2 {
		t.Fatalf("permissions not stored: %s", body)
	}
	resp, body = alice.do(http.MethodPatch, "/api/v1/agents/"+decode[struct {
		ID string `json:"id"`
	}](t, body).ID, map[string]any{
		"tool_permissions": map[string]any{"allow": []string{"relay.not-a-tool"}},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid permission: got %d %s", resp.StatusCode, body)
	}
}
