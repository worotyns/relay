package server

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/worotyns/relay/api"
	"github.com/worotyns/relay/internal/store"
)

func (s *Server) handleDiagnostics(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	db := map[string]any{"ok": true, "path": s.cfg.Database.Path, "driver": "sqlite"}
	if st, err := os.Stat(s.cfg.Database.Path); err == nil {
		db["size_bytes"] = st.Size()
	}
	if st, err := os.Stat(s.cfg.Database.Path + "-wal"); err == nil {
		db["wal_bytes"] = st.Size()
	}
	var migrations int
	if err := s.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM schema_migrations`).Scan(&migrations); err == nil {
		db["migrations"] = migrations
	} else {
		db["ok"] = false
		db["error"] = "migration check failed"
	}
	jobs, err := s.store.JobStats(r.Context())
	if err != nil {
		jobs = &store.JobStats{}
	}
	replication := map[string]any{
		"supervised": os.Getenv("RELAY_SUPERVISED") == "litestream",
		"configured": os.Getenv("LITESTREAM_BUCKET") != "",
	}
	resp := map[string]any{
		"version":        Version,
		"commit":         Commit,
		"build_date":     BuildDate,
		"uptime_seconds": int(time.Since(s.started).Seconds()),
		"database":       db,
		"storage": map[string]any{
			"driver":   s.cfg.Storage.Driver,
			"bucket":   s.cfg.Storage.Bucket,
			"endpoint": s.cfg.Storage.Endpoint,
			"ok":       true,
		},
		"smtp":       map[string]any{"configured": s.cfg.SMTP.Host != "", "host": s.cfg.SMTP.Host},
		"mail":       s.mailDiagnostics(r),
		"openrouter": map[string]any{"configured": s.cfg.Agents.APIKey != "", "provider": s.cfg.Agents.Provider},
		"workers": map[string]any{
			"agent_concurrency":     s.cfg.Workers.AgentConcurrency,
			"queued":                jobs.Queued,
			"running":               jobs.Running,
			"dead":                  jobs.Dead,
			"oldest_queued_seconds": jobs.Oldest,
		},
		"replication": replication,
		"errors":      []any{},
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDiagnosticsLitestream(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	configured := os.Getenv("LITESTREAM_BUCKET") != ""
	writeJSON(w, http.StatusOK, map[string]any{
		"configured": configured,
		"supervised": os.Getenv("RELAY_SUPERVISED") == "litestream",
		"bucket":     os.Getenv("LITESTREAM_BUCKET"),
		"note":       "replication lag and snapshots are reported by the litestream supervisor logs",
	})
}

func (s *Server) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	var doc any
	if err := yaml.Unmarshal(api.OpenAPI, &doc); err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal", "OpenAPI document is invalid.")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_ = json.NewEncoder(w).Encode(doc)
}

func (s *Server) handleAPIDocs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(`<!doctype html><html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Relay API</title>
<style>body{background:#282A36;color:#F8F8F2;font:13px/1.6 ui-monospace,SFMono-Regular,Menlo,monospace;max-width:720px;margin:48px auto;padding:0 24px}a{color:#8BE9FD}h1{font-size:18px;font-weight:600}code{color:#BD93F9}</style>
</head><body><h1>Relay API v1</h1>
<p>Machine-readable contract: <a href="/api/openapi.json">/api/openapi.json</a> (OpenAPI 3.1).</p>
<ul><li><code>POST /api/v1/auth/request-link</code></li>
<li><code>GET /api/v1/spaces</code></li>
<li><code>GET /api/v1/spaces/{slug}/posts</code></li>
<li><code>POST /api/v1/spaces/{slug}/posts</code></li>
<li><code>GET /api/v1/events/stream</code></li>
<li><code>POST /mcp</code></li></ul>
<p>See <code>docs/04-api.md</code> for conventions, errors, pagination and auth.</p>
</body></html>`))
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" ||
		strings.HasPrefix(r.URL.Path, "/mcp") {
		writeError(w, r, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	if s.dist == nil {
		http.Error(w, "frontend not built; run `npm --prefix web run build`", http.StatusServiceUnavailable)
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "" || name == "." {
		name = "index.html"
	}
	if st, err := fs.Stat(s.dist, name); err == nil && !st.IsDir() {
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		http.ServeFileFS(w, r, s.dist, name)
		return
	}
	// SPA fallback.
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFileFS(w, r, s.dist, "index.html")
}
