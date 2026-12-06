package auth_test

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/worotyns/relay/internal/auth"
	"github.com/worotyns/relay/internal/config"
	"github.com/worotyns/relay/internal/database"
	"github.com/worotyns/relay/internal/store"
)

func setup(t *testing.T) (*auth.Service, *store.Store, *config.Config) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.DevMode = true
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "relay.db")
	cfg.Storage.LocalPath = filepath.Join(dir, "uploads")
	db, err := database.Open(cfg.Database.Path, true, 5000)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := database.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st := store.New(db)
	return auth.New(cfg, st, log, nil), st, cfg
}

func TestMagicLinkExpiryAndSingleUse(t *testing.T) {
	svc, st, _ := setup(t)
	ctx := context.Background()

	expired := "expired-token"
	if err := st.CreateLoginToken(ctx, "a@example.com", auth.HashToken(expired),
		time.Now().Add(-time.Minute).UTC().Format(database.TimeFormat), "test"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := svc.Verify(ctx, expired, "ua", "ip"); err == nil {
		t.Fatal("expired token should fail")
	}

	raw := "valid-token"
	if err := st.CreateLoginToken(ctx, "a@example.com", auth.HashToken(raw),
		time.Now().Add(time.Minute).UTC().Format(database.TimeFormat), "test"); err != nil {
		t.Fatal(err)
	}
	user, session, csrf, err := svc.Verify(ctx, raw, "ua", "ip")
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !user.IsInstanceAdmin {
		t.Fatal("first user should be admin")
	}
	if session == "" || csrf == "" {
		t.Fatal("session and CSRF tokens are required")
	}
	if _, _, _, err := svc.Verify(ctx, raw, "ua", "ip"); err == nil {
		t.Fatal("token must be single use")
	}
}

func TestAllowlist(t *testing.T) {
	cfg := config.Defaults()
	cfg.Auth.Allow.Domains = []string{"company.pl"}
	cfg.Auth.Allow.Emails = []string{"admin@other.dev"}
	cases := map[string]bool{
		"a@company.pl":     true,
		"a@sub.company.pl": false,
		"admin@other.dev":  true,
		"x@evil.dev":       false,
	}
	for email, want := range cases {
		if got := cfg.EmailAllowed(email); got != want {
			t.Errorf("EmailAllowed(%q) = %v, want %v", email, got, want)
		}
	}
}

func TestCSRFAndScopes(t *testing.T) {
	if !auth.CSRFValid("abc", "abc") {
		t.Fatal("matching CSRF tokens should validate")
	}
	if auth.CSRFValid("abc", "abd") || auth.CSRFValid("", "") {
		t.Fatal("mismatched or empty CSRF tokens must fail")
	}
	tok := &store.APIToken{Scopes: []string{"posts:read"}}
	if !auth.HasScope(tok, "posts:read") || auth.HasScope(tok, "posts:write") {
		t.Fatal("scope checks are wrong")
	}
	if auth.HasScope(nil, "posts:read") {
		t.Fatal("nil token has no scopes")
	}
}
