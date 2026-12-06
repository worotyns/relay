package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/worotyns/relay/internal/config"
)

func TestDefaultsRequireAllowlistOutsideDev(t *testing.T) {
	cfg := config.Defaults()
	cfg.DevMode = false
	cfg.Auth.AllowAll = false
	if err := cfg.Validate(); err == nil {
		t.Fatal("production defaults without an allowlist must fail validation")
	}
	cfg.DevMode = true
	if err := cfg.Validate(); err != nil {
		t.Fatalf("dev mode should allow an empty allowlist: %v", err)
	}
}

func TestEnvOverrides(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	t.Setenv("RELAY_BASE_URL", "https://relay.example.com")
	t.Setenv("AUTH_ALLOW_DOMAINS", "company.pl, example.com")
	t.Setenv("AUTH_ALLOW_EMAILS", "admin@other.dev")
	t.Setenv("AUTH_ALLOW_ALL", "false")
	t.Setenv("STORAGE_DRIVER", "local")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("MEDIA_MAX_BYTES", "1048576")
	t.Setenv("OPENROUTER_BASE_URL", "http://localhost:9999/v1")
	t.Setenv("OPENROUTER_MODEL", "test/model")

	cfg, err := config.Load(filepath.Join(dir, "does-not-exist.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database.Path != filepath.Join(dir, "relay.db") {
		t.Fatalf("DATA_DIR did not derive the database path: %s", cfg.Database.Path)
	}
	if cfg.Server.BaseURL != "https://relay.example.com" {
		t.Fatalf("base url override missing: %s", cfg.Server.BaseURL)
	}
	if len(cfg.Auth.Allow.Domains) != 2 || cfg.Auth.Allow.Domains[1] != "example.com" {
		t.Fatalf("domain allowlist not parsed: %#v", cfg.Auth.Allow.Domains)
	}
	if len(cfg.Auth.Allow.Emails) != 1 {
		t.Fatalf("email allowlist not parsed: %#v", cfg.Auth.Allow.Emails)
	}
	if cfg.Log.Level != "debug" || cfg.Media.MaxBytes != 1048576 {
		t.Fatalf("scalar overrides missing: %+v", cfg)
	}
	if cfg.Agents.BaseURL != "http://localhost:9999/v1" || cfg.Agents.DefaultModel != "test/model" {
		t.Fatalf("agent overrides missing: %+v", cfg.Agents)
	}
	if !cfg.EmailAllowed("someone@example.com") {
		t.Fatal("allowlisted domain should be accepted")
	}
	if cfg.EmailAllowed("someone@evil.dev") {
		t.Fatal("non-allowlisted domain should be rejected")
	}
}

func TestMailEnvOverridesAndValidation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("RELAY_DEV_MODE", "true")
	t.Setenv("MAIL_ENABLED", "true")
	t.Setenv("MAIL_ADDRESS", "Inbox@Example.com")
	t.Setenv("MAIL_DEFAULT_SPACE", "general")
	t.Setenv("MAIL_POLICY", "open")
	t.Setenv("MAIL_ALLOWED_DOMAINS", "example.com, partner.test")
	t.Setenv("IMAP_HOST", "imap.example.com")
	t.Setenv("IMAP_PORT", "993")
	t.Setenv("IMAP_USERNAME", "relay")
	t.Setenv("IMAP_PASSWORD", "secret")
	t.Setenv("IMAP_TLS", "true")
	t.Setenv("MAIL_OUTBOUND_FROM", "relay@example.com")
	t.Setenv("SMTP_HOST", "smtp.example.com")
	t.Setenv("MAIL_MAX_MESSAGE_BYTES", "2048")
	cfg, err := config.Load(filepath.Join(dir, "missing.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Mail.Enabled || cfg.Mail.Address != "inbox@example.com" {
		t.Fatalf("mail env not applied: %+v", cfg.Mail)
	}
	if cfg.Mail.Inbound.Driver != "imap" || cfg.Mail.Inbound.Host != "imap.example.com" ||
		cfg.Mail.Inbound.Port != 993 || cfg.Mail.Inbound.Username != "relay" {
		t.Fatalf("imap env not applied: %+v", cfg.Mail.Inbound)
	}
	if cfg.Mail.Outbound.From != "relay@example.com" || cfg.Mail.MaxMessageBytes != 2048 {
		t.Fatalf("outbound env not applied: %+v", cfg.Mail)
	}
	cfg.Mail.Enabled = true
	cfg.Mail.Inbound.Password = ""
	if err := cfg.Validate(); err == nil {
		t.Fatal("mail without a password must fail validation")
	}
}

func TestMissingConfigFallsBackToDefaults(t *testing.T) {
	dir := t.TempDir()
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
	t.Setenv("RELAY_DEV_MODE", "true")
	cfg, err := config.Load(filepath.Join(dir, "nope.yaml"))
	if err != nil {
		t.Fatalf("missing config should not be fatal: %v", err)
	}
	if cfg.Server.Port != 8080 {
		t.Fatalf("unexpected default port: %d", cfg.Server.Port)
	}
}
