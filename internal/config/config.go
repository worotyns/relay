// Package config loads and validates Relay's YAML configuration with
// environment-variable overrides.
package config

import (
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server   ServerConfig   `yaml:"server"`
	Database DatabaseConfig `yaml:"database"`
	Storage  StorageConfig  `yaml:"storage"`
	Auth     AuthConfig     `yaml:"auth"`
	SMTP     SMTPConfig     `yaml:"smtp"`
	Agents   AgentsConfig   `yaml:"agents"`
	Workers  WorkersConfig  `yaml:"workers"`
	Push     PushConfig     `yaml:"push"`
	Vault    VaultConfig    `yaml:"vault"`
	Spaces   SpacesConfig   `yaml:"spaces"`
	Media    MediaConfig    `yaml:"media"`
	Mail     MailConfig     `yaml:"mail"`
	Backups  BackupsConfig  `yaml:"backups"`
	Log      LogConfig      `yaml:"log"`
	DevMode  bool           `yaml:"dev_mode"`
	DataDir  string         `yaml:"data_dir"`
}

type ServerConfig struct {
	Host    string `yaml:"host"`
	Port    int    `yaml:"port"`
	BaseURL string `yaml:"base_url"`
}

type DatabaseConfig struct {
	Driver        string `yaml:"driver"`
	Path          string `yaml:"path"`
	WAL           bool   `yaml:"wal"`
	BusyTimeoutMS int    `yaml:"busy_timeout_ms"`
}

type StorageConfig struct {
	Driver    string `yaml:"driver"`
	LocalPath string `yaml:"local_path"`
	Bucket    string `yaml:"bucket"`
	Endpoint  string `yaml:"endpoint"`
	Region    string `yaml:"region"`
}

type AuthConfig struct {
	Method   string      `yaml:"method"`
	AllowAll bool        `yaml:"allow_all"`
	Allow    AllowConfig `yaml:"allow"`
}

type AllowConfig struct {
	Domains []string `yaml:"domains"`
	Emails  []string `yaml:"emails"`
}

type SMTPConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	From     string `yaml:"from"`
	TLS      bool   `yaml:"tls"`
}

type AgentsConfig struct {
	Provider          string            `yaml:"provider"`
	APIKey            string            `yaml:"api_key"`
	BaseURL           string            `yaml:"base_url"`
	DefaultModel      string            `yaml:"default_model"`
	MaxIterations     int               `yaml:"max_iterations"`
	MaxRuntimeSeconds int               `yaml:"max_runtime_seconds"`
	MaxAgentDepth     int               `yaml:"max_agent_depth"`
	MaxCostUSDPerRun  float64           `yaml:"max_cost_usd_per_run"`
	MaxCostUSDPerDay  float64           `yaml:"max_cost_usd_per_day"`
	MCPServers        []MCPServerConfig `yaml:"mcp_servers"`
}

// MCPServerConfig is an outbound MCP server available to selected agents.
type MCPServerConfig struct {
	ID             string            `yaml:"id"`
	Name           string            `yaml:"name"`
	URL            string            `yaml:"url"`
	Headers        map[string]string `yaml:"headers"`
	TimeoutSeconds int               `yaml:"timeout_seconds"`
}

type WorkersConfig struct {
	AgentConcurrency       int `yaml:"agent_concurrency"`
	CleanupIntervalMinutes int `yaml:"cleanup_interval_minutes"`
}

type PushConfig struct {
	VAPIDPublicKey  string `yaml:"vapid_public_key"`
	VAPIDPrivateKey string `yaml:"vapid_private_key"`
	Subject         string `yaml:"subject"`
}

type VaultConfig struct {
	Encryption       string `yaml:"encryption"`
	ServerDecryption bool   `yaml:"server_decryption"`
}

type SpacesConfig struct {
	DefaultVisibility string `yaml:"default_visibility"`
}

type MediaConfig struct {
	MaxBytes  int64  `yaml:"max_bytes"`
	LocalPath string `yaml:"local_path"`
}

// MailConfig configures the inbound mailbox and outbound notification mail.
// Credentials may come from YAML or the environment; they are never exposed by
// the API or diagnostics.
type MailConfig struct {
	Enabled         bool               `yaml:"enabled"`
	Address         string             `yaml:"address"`
	Contact         string             `yaml:"contact"`
	DefaultSpace    string             `yaml:"default_space"`
	Policy          string             `yaml:"policy"`
	AllowedDomains  []string           `yaml:"allowed_domains"`
	Inbound         MailInboundConfig  `yaml:"inbound"`
	Outbound        MailOutboundConfig `yaml:"outbound"`
	RequireDKIM     bool               `yaml:"require_dkim"`
	MaxMessageBytes int64              `yaml:"max_message_bytes"`
}

// MailInboundConfig selects the IMAP or POP3 inbox.
type MailInboundConfig struct {
	Driver      string `yaml:"driver"`
	Host        string `yaml:"host"`
	Port        int    `yaml:"port"`
	Username    string `yaml:"username"`
	Password    string `yaml:"password"`
	Mailbox     string `yaml:"mailbox"`
	TLS         bool   `yaml:"tls"`
	PollSeconds int    `yaml:"poll_seconds"`
}

// MailOutboundConfig configures SMTP notification delivery.
type MailOutboundConfig struct {
	Enabled    bool   `yaml:"enabled"`
	From       string `yaml:"from"`
	ManualSend bool   `yaml:"manual_send"`
}

type BackupsConfig struct {
	Keep            int `yaml:"keep"`
	IntervalMinutes int `yaml:"interval_minutes"`
}

type LogConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

// Defaults returns a configuration that boots locally without external services.
func Defaults() *Config {
	dataDir := "./data"
	return &Config{
		Server: ServerConfig{
			Host:    "0.0.0.0",
			Port:    8080,
			BaseURL: "http://localhost:8080",
		},
		Database: DatabaseConfig{
			Driver:        "sqlite",
			Path:          filepath.Join(dataDir, "relay.db"),
			WAL:           true,
			BusyTimeoutMS: 5000,
		},
		Storage: StorageConfig{
			Driver:    "local",
			LocalPath: filepath.Join(dataDir, "uploads"),
			Region:    "auto",
		},
		Auth: AuthConfig{
			Method: "magic_link",
		},
		SMTP: SMTPConfig{Port: 587, From: "relay@localhost", TLS: true},
		Agents: AgentsConfig{
			Provider:          "openrouter",
			BaseURL:           "https://openrouter.ai/api/v1",
			DefaultModel:      "anthropic/claude-sonnet-4",
			MaxIterations:     8,
			MaxRuntimeSeconds: 120,
			MaxAgentDepth:     2,
			MaxCostUSDPerRun:  0.25,
			MaxCostUSDPerDay:  10,
		},
		Workers: WorkersConfig{
			AgentConcurrency:       2,
			CleanupIntervalMinutes: 60,
		},
		Push: PushConfig{
			Subject: "mailto:admin@example.com",
		},
		Vault: VaultConfig{
			Encryption:       "client_side_openpgp",
			ServerDecryption: false,
		},
		Spaces: SpacesConfig{DefaultVisibility: "instance"},
		Media:  MediaConfig{MaxBytes: 8 << 20},
		Mail: MailConfig{
			Enabled:         false,
			DefaultSpace:    "general",
			Policy:          "quarantine",
			Inbound:         MailInboundConfig{Driver: "imap", Port: 993, Mailbox: "INBOX", TLS: true, PollSeconds: 60},
			Outbound:        MailOutboundConfig{Enabled: true},
			MaxMessageBytes: 10 << 20,
		},
		Backups: BackupsConfig{Keep: 14, IntervalMinutes: 60},
		Log:     LogConfig{Level: "info", Format: "json"},
		DataDir: dataDir,
	}
}

// Load reads optional YAML, expands ${ENV}, applies overrides and validates.
func Load(path string) (*Config, error) {
	cfg := Defaults()

	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("read config %s: %w", path, err)
			}
		} else {
			expanded := os.Expand(string(raw), func(key string) string {
				return os.Getenv(key)
			})
			if err := yaml.Unmarshal([]byte(expanded), cfg); err != nil {
				return nil, fmt.Errorf("parse config %s: %w", path, err)
			}
		}
	}

	applyEnv(cfg)
	applyDerived(cfg)

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func applyEnv(c *Config) {
	if v := os.Getenv("PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Server.Port = n
		}
	}
	if v := os.Getenv("RELAY_BASE_URL"); v != "" {
		c.Server.BaseURL = v
	}
	if v := os.Getenv("DATA_DIR"); v != "" {
		c.DataDir = v
		if os.Getenv("DATABASE_PATH") == "" {
			c.Database.Path = filepath.Join(v, "relay.db")
		}
		if os.Getenv("STORAGE_LOCAL_PATH") == "" {
			c.Storage.LocalPath = filepath.Join(v, "uploads")
			c.Media.LocalPath = c.Storage.LocalPath
		}
	}
	if v := os.Getenv("DATABASE_PATH"); v != "" {
		c.Database.Path = v
	}
	if v := os.Getenv("STORAGE_LOCAL_PATH"); v != "" {
		c.Storage.LocalPath = v
		c.Media.LocalPath = v
	}
	if v := os.Getenv("STORAGE_DRIVER"); v != "" {
		c.Storage.Driver = v
	}
	if v := os.Getenv("BUCKET_NAME"); v != "" {
		c.Storage.Bucket = v
	}
	if v := os.Getenv("AWS_ENDPOINT_URL_S3"); v != "" {
		c.Storage.Endpoint = v
	}
	if v := os.Getenv("AWS_REGION"); v != "" {
		c.Storage.Region = v
	}
	if v := os.Getenv("SMTP_HOST"); v != "" {
		c.SMTP.Host = v
	}
	if v := os.Getenv("SMTP_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.SMTP.Port = n
		}
	}
	if v := os.Getenv("SMTP_USERNAME"); v != "" {
		c.SMTP.Username = v
	}
	if v := os.Getenv("SMTP_PASSWORD"); v != "" {
		c.SMTP.Password = v
	}
	if v := os.Getenv("SMTP_FROM"); v != "" {
		c.SMTP.From = v
	}
	if v := os.Getenv("OPENROUTER_API_KEY"); v != "" {
		c.Agents.APIKey = strings.Trim(strings.TrimSpace(v), `"'`)
	}
	if v := os.Getenv("OPENROUTER_BASE_URL"); v != "" {
		c.Agents.BaseURL = v
	}
	if v := os.Getenv("OPENROUTER_MODEL"); v != "" {
		c.Agents.DefaultModel = v
	}
	if v := os.Getenv("VAPID_PUBLIC_KEY"); v != "" {
		c.Push.VAPIDPublicKey = v
	}
	if v := os.Getenv("VAPID_PRIVATE_KEY"); v != "" {
		c.Push.VAPIDPrivateKey = v
	}
	if v := os.Getenv("LOG_LEVEL"); v != "" {
		c.Log.Level = v
	}
	if v := os.Getenv("LOG_FORMAT"); v != "" {
		c.Log.Format = v
	}
	if v := os.Getenv("MEDIA_MAX_BYTES"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			c.Media.MaxBytes = n
		}
	}
	if v := os.Getenv("AUTH_ALLOW_ALL"); v != "" {
		c.Auth.AllowAll = v == "1" || strings.EqualFold(v, "true")
	}
	if v := os.Getenv("AUTH_ALLOW_DOMAINS"); v != "" {
		c.Auth.Allow.Domains = splitCSV(v)
	}
	if v := os.Getenv("AUTH_ALLOW_EMAILS"); v != "" {
		c.Auth.Allow.Emails = splitCSV(v)
	}
	if v := os.Getenv("SMTP_TLS"); v != "" {
		c.SMTP.TLS = v == "1" || strings.EqualFold(v, "true")
	}
	applyMailEnv(c)
	if v := os.Getenv("VAPID_SUBJECT"); v != "" {
		c.Push.Subject = v
	}
	if v := os.Getenv("RELAY_DEV_MODE"); v != "" {
		c.DevMode = v == "1" || strings.EqualFold(v, "true")
	}
}

func applyMailEnv(c *Config) {
	if v := os.Getenv("MAIL_ENABLED"); v != "" {
		c.Mail.Enabled = boolValue(v)
	}
	if v := os.Getenv("MAIL_ADDRESS"); v != "" {
		c.Mail.Address = v
	}
	if v := os.Getenv("MAIL_CONTACT"); v != "" {
		c.Mail.Contact = v
	}
	if v := os.Getenv("MAIL_DEFAULT_SPACE"); v != "" {
		c.Mail.DefaultSpace = v
	}
	if v := os.Getenv("MAIL_POLICY"); v != "" {
		c.Mail.Policy = v
	}
	if v := os.Getenv("MAIL_ALLOWED_DOMAINS"); v != "" {
		c.Mail.AllowedDomains = splitCSV(v)
	}
	if v := os.Getenv("MAIL_INBOUND_DRIVER"); v != "" {
		c.Mail.Inbound.Driver = v
	}
	if v := os.Getenv("MAIL_OUTBOUND_FROM"); v != "" {
		c.Mail.Outbound.From = v
	}
	if v := os.Getenv("MAIL_OUTBOUND_ENABLED"); v != "" {
		c.Mail.Outbound.Enabled = boolValue(v)
	}
	if v := os.Getenv("MAIL_REQUIRE_DKIM"); v != "" {
		c.Mail.RequireDKIM = boolValue(v)
	}
	if v := os.Getenv("MAIL_MAX_MESSAGE_BYTES"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			c.Mail.MaxMessageBytes = n
		}
	}
	for _, prefix := range []string{"IMAP", "POP3"} {
		if os.Getenv(prefix+"_HOST") == "" && os.Getenv(prefix+"_USERNAME") == "" {
			continue
		}
		c.Mail.Inbound.Driver = strings.ToLower(prefix)
		if v := os.Getenv(prefix + "_HOST"); v != "" {
			c.Mail.Inbound.Host = v
		}
		if v := os.Getenv(prefix + "_PORT"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				c.Mail.Inbound.Port = n
			}
		}
		if v := os.Getenv(prefix + "_USERNAME"); v != "" {
			c.Mail.Inbound.Username = v
		}
		if v := os.Getenv(prefix + "_PASSWORD"); v != "" {
			c.Mail.Inbound.Password = v
		}
		if v := os.Getenv(prefix + "_MAILBOX"); v != "" {
			c.Mail.Inbound.Mailbox = v
		}
		if v := os.Getenv(prefix + "_TLS"); v != "" {
			c.Mail.Inbound.TLS = boolValue(v)
		}
		// POP3 defaults to its implicit-TLS port unless configured.
		if prefix == "POP3" && os.Getenv("POP3_PORT") == "" && c.Mail.Inbound.Port == 993 {
			c.Mail.Inbound.Port = 995
		}
	}
	if v := os.Getenv("MAIL_POLL_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			c.Mail.Inbound.PollSeconds = n
		}
	}
}

func boolValue(v string) bool {
	return v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
}

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func applyDerived(c *Config) {
	if c.DataDir == "" {
		c.DataDir = "./data"
	}
	if c.Database.Path == "" {
		c.Database.Path = filepath.Join(c.DataDir, "relay.db")
	}
	if c.Storage.LocalPath == "" {
		c.Storage.LocalPath = filepath.Join(c.DataDir, "uploads")
	}
	if c.Media.LocalPath == "" {
		c.Media.LocalPath = c.Storage.LocalPath
	}
	if c.Media.MaxBytes <= 0 {
		c.Media.MaxBytes = 8 << 20
	}
	if c.Workers.AgentConcurrency <= 0 {
		c.Workers.AgentConcurrency = 2
	}
	if c.Workers.CleanupIntervalMinutes <= 0 {
		c.Workers.CleanupIntervalMinutes = 60
	}
	if c.Agents.MaxIterations <= 0 {
		c.Agents.MaxIterations = 8
	}
	if c.Agents.MaxRuntimeSeconds <= 0 {
		c.Agents.MaxRuntimeSeconds = 120
	}
	if c.Agents.MaxAgentDepth <= 0 {
		c.Agents.MaxAgentDepth = 2
	}
	if c.Agents.MaxCostUSDPerRun <= 0 {
		c.Agents.MaxCostUSDPerRun = 0.25
	}
	if c.Agents.MaxCostUSDPerDay <= 0 {
		c.Agents.MaxCostUSDPerDay = 10
	}
	if c.Database.BusyTimeoutMS <= 0 {
		c.Database.BusyTimeoutMS = 5000
	}
	if c.Mail.Policy == "" {
		c.Mail.Policy = "quarantine"
	}
	if c.Mail.DefaultSpace == "" {
		c.Mail.DefaultSpace = "general"
	}
	if c.Mail.Inbound.Driver == "" {
		c.Mail.Inbound.Driver = "imap"
	}
	if c.Mail.Inbound.Port <= 0 {
		if c.Mail.Inbound.Driver == "pop3" {
			c.Mail.Inbound.Port = 995
		} else {
			c.Mail.Inbound.Port = 993
		}
	}
	if c.Mail.Inbound.Driver == "pop3" && c.Mail.Inbound.Port == 993 {
		c.Mail.Inbound.Port = 995
	}
	if c.Mail.Inbound.Mailbox == "" {
		c.Mail.Inbound.Mailbox = "INBOX"
	}
	if c.Mail.Inbound.PollSeconds <= 0 {
		c.Mail.Inbound.PollSeconds = 60
	}
	if c.Mail.MaxMessageBytes <= 0 {
		c.Mail.MaxMessageBytes = 10 << 20
	}
	if c.Mail.Outbound.From == "" {
		c.Mail.Outbound.From = c.SMTP.From
	}
	if c.Mail.Outbound.From == "" {
		c.Mail.Outbound.From = c.Mail.Address
	}
	if c.Mail.Contact == "" {
		c.Mail.Contact = c.Mail.Address
	}
	c.Mail.Address = strings.ToLower(strings.TrimSpace(c.Mail.Address))
	c.Mail.Contact = strings.ToLower(strings.TrimSpace(c.Mail.Contact))
	c.Mail.DefaultSpace = strings.ToLower(strings.TrimSpace(c.Mail.DefaultSpace))
	c.Mail.Policy = strings.ToLower(strings.TrimSpace(c.Mail.Policy))
	c.Server.BaseURL = strings.TrimRight(c.Server.BaseURL, "/")
}

func (c *Config) Validate() error {
	var errs []string
	if c.Server.Port < 1 || c.Server.Port > 65535 {
		errs = append(errs, "server.port must be 1..65535")
	}
	u, err := url.Parse(c.Server.BaseURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		errs = append(errs, "server.base_url must be an absolute URL")
	}
	if c.Database.Driver != "sqlite" {
		errs = append(errs, "database.driver must be sqlite")
	}
	switch c.Storage.Driver {
	case "local":
		if c.Storage.LocalPath == "" {
			errs = append(errs, "storage.local_path is required for the local driver")
		}
	case "s3":
		if c.Storage.Bucket == "" {
			errs = append(errs, "storage.bucket is required for the s3 driver (BUCKET_NAME)")
		}
		if c.Storage.Endpoint == "" {
			errs = append(errs, "storage.endpoint is required for the s3 driver (AWS_ENDPOINT_URL_S3)")
		}
		if c.Storage.Region == "" {
			errs = append(errs, "storage.region is required for the s3 driver (AWS_REGION)")
		}
	default:
		errs = append(errs, "storage.driver must be local or s3")
	}
	if c.Auth.Method != "magic_link" {
		errs = append(errs, "auth.method must be magic_link")
	}
	if !c.DevMode && !c.Auth.AllowAll && len(c.Auth.Allow.Domains) == 0 && len(c.Auth.Allow.Emails) == 0 {
		errs = append(errs, "auth.allow must list at least one domain or email (or set auth.allow_all: true)")
	}
	seenMCP := map[string]bool{}
	for _, srv := range c.Agents.MCPServers {
		if strings.TrimSpace(srv.ID) == "" || strings.TrimSpace(srv.URL) == "" {
			errs = append(errs, "agents.mcp_servers entries need id and url")
			continue
		}
		if seenMCP[srv.ID] {
			errs = append(errs, "agents.mcp_servers ids must be unique: "+srv.ID)
		}
		seenMCP[srv.ID] = true
		u, err := url.Parse(srv.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, "agents.mcp_servers url must be http(s): "+srv.ID)
		}
	}
	if c.Vault.ServerDecryption {
		errs = append(errs, "vault.server_decryption must be false; Relay never decrypts Vault content")
	}
	if c.Vault.Encryption != "client_side_openpgp" {
		errs = append(errs, "vault.encryption must be client_side_openpgp")
	}
	if c.Mail.Enabled {
		if _, err := mail.ParseAddress(c.Mail.Address); err != nil {
			errs = append(errs, "mail.address must be a valid email address")
		}
		if c.Mail.Contact != "" {
			if _, err := mail.ParseAddress(c.Mail.Contact); err != nil {
				errs = append(errs, "mail.contact must be a valid email address")
			}
		}
		switch c.Mail.Inbound.Driver {
		case "imap", "pop3":
		default:
			errs = append(errs, "mail.inbound.driver must be imap or pop3")
		}
		if c.Mail.Inbound.Host == "" || c.Mail.Inbound.Username == "" || c.Mail.Inbound.Password == "" {
			errs = append(errs, "mail.inbound host, username and password are required")
		}
		if c.Mail.Inbound.Port < 1 || c.Mail.Inbound.Port > 65535 {
			errs = append(errs, "mail.inbound.port must be 1..65535")
		}
		switch c.Mail.Policy {
		case "open", "domain", "allowlist", "quarantine":
		default:
			errs = append(errs, "mail.policy must be open, domain, allowlist or quarantine")
		}
		if !validSlug(c.Mail.DefaultSpace) {
			errs = append(errs, "mail.default_space must be a valid Space slug")
		}
		if c.Mail.Policy == "domain" && len(c.Mail.AllowedDomains) == 0 {
			errs = append(errs, "mail.allowed_domains is required for the domain policy")
		}
		if c.Mail.Outbound.Enabled {
			if _, err := mail.ParseAddress(c.Mail.Outbound.From); err != nil {
				errs = append(errs, "mail.outbound.from must be a valid email address")
			}
			if c.SMTP.Host == "" {
				errs = append(errs, "smtp.host is required when mail.outbound.enabled is true")
			}
		}
		if c.Mail.MaxMessageBytes < 1024 {
			errs = append(errs, "mail.max_message_bytes must be at least 1024")
		}
	}
	if c.Log.Level == "" {
		c.Log.Level = "info"
	}
	if c.Log.Format == "" {
		c.Log.Format = "json"
	}
	if len(errs) > 0 {
		return fmt.Errorf("invalid configuration:\n  - %s", strings.Join(errs, "\n  - "))
	}
	return nil
}

// EmailAllowed reports whether the address may request a magic link.
func (c *Config) EmailAllowed(email string) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	if c.Auth.AllowAll || c.DevMode {
		return true
	}
	for _, e := range c.Auth.Allow.Emails {
		if strings.EqualFold(strings.TrimSpace(e), email) {
			return true
		}
	}
	at := strings.LastIndex(email, "@")
	if at < 0 {
		return false
	}
	domain := email[at+1:]
	for _, d := range c.Auth.Allow.Domains {
		d = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), "@")
		if d != "" && domain == d {
			return true
		}
	}
	return false
}

// SessionTTL is the session lifetime.
const SessionTTL = 30 * 24 * time.Hour

// MagicLinkTTL is the magic-link lifetime.
const MagicLinkTTL = 15 * time.Minute

func validSlug(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			if i == 0 && r == '-' {
				return false
			}
		default:
			return false
		}
	}
	return true
}
