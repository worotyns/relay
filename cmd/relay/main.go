package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/worotyns/relay/internal/auth"
	"github.com/worotyns/relay/internal/config"
	"github.com/worotyns/relay/internal/database"
	"github.com/worotyns/relay/internal/events"
	"github.com/worotyns/relay/internal/jobs"
	mailsvc "github.com/worotyns/relay/internal/mail"
	"github.com/worotyns/relay/internal/mcp"
	"github.com/worotyns/relay/internal/media"
	"github.com/worotyns/relay/internal/notifications"
	"github.com/worotyns/relay/internal/push"
	agentruntime "github.com/worotyns/relay/internal/runtime"
	"github.com/worotyns/relay/internal/server"
	"github.com/worotyns/relay/internal/storage"
	"github.com/worotyns/relay/internal/store"
	"github.com/worotyns/relay/web"
)

var (
	version   = "0.3.0-dev"
	commit    = "unknown"
	buildDate = "unknown"
)

func main() {
	server.Version = version
	server.Commit = commit
	server.BuildDate = buildDate

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version", "--version", "-v":
			fmt.Printf("relay %s (%s, %s)\n", version, commit, buildDate)
			return
		case "migrate":
			must(cmdMigrate())
			return
		case "doctor":
			os.Exit(cmdDoctor())
		case "backup":
			must(cmdBackup(os.Args[2:]))
			return
		case "create-admin":
			must(cmdCreateAdmin(os.Args[2:]))
			return
		case "mail":
			must(cmdMail(os.Args[2:]))
			return
		case "help", "--help", "-h":
			usage()
			return
		}
	}
	must(runServer())
}

func usage() {
	fmt.Print(`relay — one stream, many Spaces, humans and agents

Usage:
  relay [--config PATH]        run the server
  relay version                print version
  relay migrate                apply migrations and exit
  relay doctor                 validate configuration and dependencies
  relay backup [--out DIR]     write a consistent SQLite backup
  relay create-admin --email E print a single-use login link
  relay mail poll-once         poll the configured inbox once
  relay mail test              check the inbound connection
`)
}

func configPath() string {
	if p := os.Getenv("RELAY_CONFIG"); p != "" {
		return p
	}
	// --config anywhere in args (for the run command).
	fs := flag.NewFlagSet("relay", flag.ContinueOnError)
	path := fs.String("config", "config.yaml", "path to config.yaml")
	_ = fs.Parse(os.Args[1:])
	return *path
}

func loadConfig() *config.Config {
	cfg, err := config.Load(configPath())
	if err != nil {
		fatalf("configuration: %v", err)
	}
	return cfg
}

func newLogger(cfg *config.Config) *slog.Logger {
	level := slog.LevelInfo
	switch strings.ToLower(cfg.Log.Level) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	var h slog.Handler
	opts := &slog.HandlerOptions{Level: level}
	if strings.EqualFold(cfg.Log.Format, "text") {
		h = slog.NewTextHandler(os.Stdout, opts)
	} else {
		h = slog.NewJSONHandler(os.Stdout, opts)
	}
	return slog.New(h)
}

func openDB(cfg *config.Config) *sql.DB {
	db, err := database.Open(cfg.Database.Path, cfg.Database.WAL, cfg.Database.BusyTimeoutMS)
	if err != nil {
		fatalf("database: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := database.Migrate(ctx, db); err != nil {
		fatalf("migrations: %v", err)
	}
	return db
}

func must(err error) {
	if err != nil {
		fatalf("%v", err)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "relay: "+format+"\n", args...)
	os.Exit(1)
}

func runServer() error {
	cfg := loadConfig()
	log := newLogger(cfg)
	log.Info("starting relay", "version", version, "base_url", cfg.Server.BaseURL,
		"storage", cfg.Storage.Driver, "dev_mode", cfg.DevMode)
	if cfg.Agents.APIKey == "" {
		log.Warn("agent provider is not configured; agent mentions will fail until OPENROUTER_API_KEY is set")
	}
	if cfg.SMTP.Host == "" && !cfg.DevMode {
		log.Warn("SMTP is not configured; magic links cannot be delivered")
	}

	for _, dir := range []string{cfg.DataDir, filepath.Join(cfg.DataDir, "backups")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
	}

	db := openDB(cfg)
	defer db.Close()
	st := store.New(db)
	if err := st.SeedLLMCosts(context.Background()); err != nil {
		log.Warn("seed llm costs collection", "error", err)
	}
	hub := events.NewHub()
	ev := events.NewService(st, hub, log)

	objects, err := storage.New(cfg)
	if err != nil {
		return fmt.Errorf("storage: %w", err)
	}
	med := media.New(cfg, st, objects, log)
	mailer := notifications.NewMailer(cfg)
	var send func(context.Context, string, string) error
	if cfg.SMTP.Host != "" {
		send = mailer.Send
	}
	authSvc := auth.New(cfg, st, log, send)
	pushSvc := push.New(cfg, st, log)
	mcpHandler := mcp.NewHandler(cfg, st, authSvc, log)
	mailWorker := mailsvc.New(mailsvc.Deps{
		Config: cfg, Store: st, Events: ev, Media: med, Push: pushSvc, Log: log,
	})

	dist, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return fmt.Errorf("frontend assets: %w", err)
	}

	srv := server.New(server.Deps{
		Config:  cfg,
		DB:      db,
		Store:   st,
		Auth:    authSvc,
		Events:  ev,
		Media:   med,
		Objects: objects,
		Push:    pushSvc,
		Mail:    mailWorker,
		Dist:    dist,
		Log:     log,
		MCP:     mcpHandler,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cleanup := jobs.NewCleanup(st, med, log, cfg.DataDir, time.Duration(cfg.Workers.CleanupIntervalMinutes)*time.Minute)
	go cleanup.Run(ctx)
	backups := jobs.NewBackup(st, log, filepath.Join(cfg.DataDir, "backups"),
		time.Duration(cfg.Backups.IntervalMinutes)*time.Minute, cfg.Backups.Keep)
	go backups.Run(ctx)
	agentWorker := agentruntime.New(cfg, st, ev, log)
	go agentWorker.Run(ctx)
	if cfg.Mail.Enabled {
		go mailWorker.Run(ctx)
		log.Info("mail worker started", "driver", cfg.Mail.Inbound.Driver,
			"address", cfg.Mail.Address, "poll_seconds", cfg.Mail.Inbound.PollSeconds)
	}
	if cfg.Mail.Outbound.Enabled && cfg.SMTP.Host != "" {
		go mailWorker.RunOutbox(ctx)
	}

	httpSrv := &http.Server{
		Addr:              fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port),
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", httpSrv.Addr)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signalNotify(sigCh)
	select {
	case err := <-errCh:
		return err
	case sig := <-sigCh:
		log.Info("shutting down", "signal", sig.String())
	}
	cancel()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer shutdownCancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		log.Warn("http shutdown", "error", err)
	}
	_, _ = db.ExecContext(shutdownCtx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	log.Info("stopped")
	return nil
}

func cmdMigrate() error {
	cfg := loadConfig()
	db := openDB(cfg)
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil {
		return err
	}
	fmt.Printf("migrations applied: %d\n", n)
	return nil
}

func cmdBackup(args []string) error {
	cfg := loadConfig()
	outDir := filepath.Join(cfg.DataDir, "backups")
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	fs.StringVar(&outDir, "out", outDir, "output directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return err
	}
	db, err := database.Open(cfg.Database.Path, cfg.Database.WAL, cfg.Database.BusyTimeoutMS)
	if err != nil {
		return err
	}
	defer db.Close()
	name := filepath.Join(outDir, "relay-"+time.Now().UTC().Format("20060102T150405Z")+".db")
	if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := db.Exec(`VACUUM INTO ?`, name); err != nil {
		return fmt.Errorf("vacuum into %s: %w", name, err)
	}
	fmt.Println(name)
	return pruneBackups(outDir, cfg.Backups.Keep)
}

func pruneBackups(dir string, keep int) error {
	if keep <= 0 {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "relay-") && strings.HasSuffix(e.Name(), ".db") {
			names = append(names, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for i, n := range names {
		if i >= keep {
			if err := os.Remove(filepath.Join(dir, n)); err != nil {
				return err
			}
		}
	}
	return nil
}

func cmdCreateAdmin(args []string) error {
	cfg := loadConfig()
	fs := flag.NewFlagSet("create-admin", flag.ContinueOnError)
	email := fs.String("email", "", "admin email")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *email == "" {
		return errors.New("--email is required")
	}
	db := openDB(cfg)
	defer db.Close()
	st := store.New(db)
	ctx := context.Background()
	u, err := st.UserByEmail(ctx, *email)
	if errors.Is(err, store.ErrNotFound) {
		username := strings.SplitN(*email, "@", 2)[0]
		username = strings.ToLower(strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				return r
			}
			return -1
		}, username))
		if username == "" {
			username = "admin"
		}
		u, err = st.CreateUser(ctx, *email, username, "Admin", true)
		if err != nil {
			return err
		}
		_ = st.EnsureDefaultSpaces(ctx, u.ID)
	}
	if err != nil {
		return err
	}
	if !u.IsInstanceAdmin {
		if _, err := db.ExecContext(ctx, `UPDATE users SET is_instance_admin = 1 WHERE id = ?`, u.ID); err != nil {
			return err
		}
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	expires := time.Now().Add(15 * time.Minute).UTC().Format("2006-01-02T15:04:05.000Z")
	if err := st.CreateLoginToken(ctx, u.Email, auth.HashToken(token), expires, "cli"); err != nil {
		return err
	}
	fmt.Printf("%s/auth/verify?token=%s\n", strings.TrimRight(cfg.Server.BaseURL, "/"), token)
	return nil
}

func cmdMail(args []string) error {
	cfg := loadConfig()
	sub := "help"
	if len(args) > 0 {
		sub = args[0]
	}
	if sub == "help" || sub == "--help" {
		fmt.Println("usage: relay mail poll-once | test | quarantine")
		return nil
	}
	db := openDB(cfg)
	defer db.Close()
	st := store.New(db)
	objects, err := storage.New(cfg)
	if err != nil {
		return err
	}
	med := media.New(cfg, st, objects, nil)
	ev := events.NewService(st, events.NewHub(), nil)
	svc := mailsvc.New(mailsvc.Deps{Config: cfg, Store: st, Events: ev, Media: med})
	ctx := context.Background()
	switch sub {
	case "poll-once":
		res, err := svc.PollOnce(ctx)
		if err != nil {
			return err
		}
		raw, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(raw))
		return nil
	case "test":
		if err := svc.Test(ctx); err != nil {
			return err
		}
		fmt.Println("mail inbound: ok")
		return nil
	case "quarantine":
		items, err := st.ListMailQuarantine(ctx, 50)
		if err != nil {
			return err
		}
		for _, q := range items {
			fmt.Printf("%s  %s  %s  %s\n", q.ID, q.Reason, q.FromEmail, q.Subject)
		}
		return nil
	default:
		return fmt.Errorf("unknown mail command %q (want poll-once, test or quarantine)", sub)
	}
}

func cmdDoctor() int {
	cfg, err := config.Load(configPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: FAIL %v\n", err)
		return 1
	}
	failed := false
	check := func(name string, err error) {
		if err != nil {
			failed = true
			fmt.Printf("%-16s FAIL %v\n", name+":", err)
		} else {
			fmt.Printf("%-16s ok\n", name+":")
		}
	}

	check("config", nil)
	check("data dir", os.MkdirAll(cfg.DataDir, 0o700))

	db, err := database.Open(cfg.Database.Path, cfg.Database.WAL, cfg.Database.BusyTimeoutMS)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err = database.Ready(ctx, db)
		cancel()
		db.Close()
	}
	check("database", err)

	objects, err := storage.New(cfg)
	check("storage", err)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		key := "doctor/" + time.Now().UTC().Format("20060102T150405") + ".txt"
		err = objects.Put(ctx, key, strings.NewReader("ok"), 2, "text/plain")
		if err == nil {
			var exists bool
			exists, err = objects.Exists(ctx, key)
			if err == nil && !exists {
				err = errors.New("object missing after upload")
			}
			_ = objects.Delete(ctx, key)
		}
		cancel()
		check("storage io", err)
	}

	if cfg.SMTP.Host == "" {
		fmt.Println("smtp:           not configured (dev links are logged)")
	} else {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(cfg.SMTP.Host, fmt.Sprintf("%d", cfg.SMTP.Port)), 5*time.Second)
		if err == nil {
			conn.Close()
		}
		check("smtp", err)
	}

	if cfg.Agents.APIKey == "" {
		fmt.Println("openrouter:     not configured")
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(cfg.Agents.BaseURL, "/")+"/models", nil)
		req.Header.Set("Authorization", "Bearer "+cfg.Agents.APIKey)
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode >= 400 {
				err = fmt.Errorf("status %d", resp.StatusCode)
			}
		}
		cancel()
		check("openrouter", err)
	}

	if cfg.Push.VAPIDPublicKey == "" || cfg.Push.VAPIDPrivateKey == "" {
		fmt.Println("push:           not configured")
	} else {
		check("push keys", nil)
	}

	litestreamPath := os.Getenv("LITESTREAM_CONFIG")
	if litestreamPath == "" {
		if _, err := os.Stat("/etc/litestream-local.yml"); err == nil {
			litestreamPath = "/etc/litestream-local.yml"
		}
	}
	if litestreamPath == "" && os.Getenv("LITESTREAM_BUCKET") != "" {
		litestreamPath = "/etc/litestream.yml"
	}
	if litestreamPath != "" {
		if _, err := os.Stat(litestreamPath); err != nil {
			check("litestream", fmt.Errorf("config %s: %w", litestreamPath, err))
		} else if os.Getenv("LITESTREAM_BUCKET") != "" {
			fmt.Printf("litestream:     s3 configured (%s; local snapshots run in-process)\n", litestreamPath)
		} else {
			fmt.Printf("litestream:     local replica configured (%s; verified by the supervisor)\n", litestreamPath)
		}
	} else {
		fmt.Println("litestream:     not configured (container images always run the local replica)")
	}
	if failed {
		return 1
	}
	return 0
}

// signalNotify is separated so tests can stub it if needed.
var signalNotify = notifySignals
