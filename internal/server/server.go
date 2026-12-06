// Package server wires HTTP routes, middleware and handlers.
package server

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"time"

	"github.com/worotyns/relay/internal/auth"
	"github.com/worotyns/relay/internal/config"
	"github.com/worotyns/relay/internal/events"
	"github.com/worotyns/relay/internal/mail"
	"github.com/worotyns/relay/internal/media"
	"github.com/worotyns/relay/internal/store"
)

// Version is injected by main.
var Version = "dev"
var Commit = "unknown"
var BuildDate = "unknown"

// PushSender delivers a Web Push notification. Nil disables push.
type PushSender interface {
	Send(ctx context.Context, userID, title, body, url string) error
}

// Server holds dependencies for all handlers.
type Server struct {
	cfg       *config.Config
	db        *sql.DB
	store     *store.Store
	auth      *auth.Service
	events    *events.Service
	objects   ObjectStore
	media     *media.Service
	push      PushSender
	mail      *mail.Service
	dist      fs.FS
	log       *slog.Logger
	started   time.Time
	limiter   *Limiter
	authLimit *Limiter
	mcp       http.Handler
}

// ObjectStore is the subset of storage.Store the server needs directly.
type ObjectStore interface {
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
}

// Deps are explicit server dependencies.
type Deps struct {
	Config  *config.Config
	DB      *sql.DB
	Store   *store.Store
	Auth    *auth.Service
	Events  *events.Service
	Media   *media.Service
	Objects ObjectStore
	Push    PushSender
	Mail    *mail.Service
	Dist    fs.FS
	Log     *slog.Logger
	MCP     http.Handler
}

// New creates the server.
func New(d Deps) *Server {
	s := &Server{
		cfg:       d.Config,
		db:        d.DB,
		store:     d.Store,
		auth:      d.Auth,
		events:    d.Events,
		media:     d.Media,
		objects:   d.Objects,
		push:      d.Push,
		mail:      d.Mail,
		dist:      d.Dist,
		log:       d.Log,
		started:   time.Now(),
		limiter:   NewLimiter(300, 100),
		authLimit: NewLimiter(5, 5),
		mcp:       d.MCP,
	}
	return s
}

// Handler returns the full middleware-wrapped handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.routes(mux)

	var h http.Handler = mux
	h = s.csrfMiddleware(h)
	h = s.rateMiddleware(h)
	h = s.authMiddleware(h)
	h = s.securityMiddleware(h)
	h = s.logMiddleware(h)
	h = s.requestIDMiddleware(h)
	h = s.recoverMiddleware(h)
	return h
}

func (s *Server) routes(mux *http.ServeMux) {
	// Public
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /readyz", s.handleReady)
	mux.HandleFunc("POST /api/v1/auth/request-link", s.handleRequestLink)
	mux.HandleFunc("POST /api/v1/auth/verify", s.handleVerify)
	mux.HandleFunc("POST /api/v1/auth/dev-login", s.handleDevLogin)
	mux.HandleFunc("GET /api/v1/auth/config", s.handleAuthConfig)
	mux.HandleFunc("GET /api/openapi.json", s.handleOpenAPI)
	mux.HandleFunc("GET /api/docs", s.handleAPIDocs)
	if s.mcp != nil {
		mux.Handle("POST /mcp", s.mcp)
		mux.Handle("GET /mcp", s.mcp)
	}

	// Session
	mux.HandleFunc("GET /api/v1/auth/me", s.handleMe)
	mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)
	mux.HandleFunc("GET /api/v1/tokens", s.handleListTokens)
	mux.HandleFunc("POST /api/v1/tokens", s.handleCreateToken)
	mux.HandleFunc("DELETE /api/v1/tokens/{id}", s.handleRevokeToken)

	// Users & keys
	mux.HandleFunc("GET /api/v1/users/{username}", s.handlePublicUser)
	mux.HandleFunc("GET /api/v1/users/{username}/avatar", s.handleAvatar)
	mux.HandleFunc("GET /api/v1/users/{username}/keys", s.handleUserKeys)
	mux.HandleFunc("PATCH /api/v1/me", s.handleUpdateMe)
	mux.HandleFunc("PUT /api/v1/me/avatar", s.handleUploadAvatar)
	mux.HandleFunc("GET /api/v1/keys", s.handleListKeys)
	mux.HandleFunc("POST /api/v1/keys", s.handleRegisterKey)
	mux.HandleFunc("DELETE /api/v1/keys/{id}", s.handleRevokeKey)

	// Spaces
	mux.HandleFunc("GET /api/v1/spaces", s.handleListSpaces)
	mux.HandleFunc("POST /api/v1/spaces", s.handleCreateSpace)
	mux.HandleFunc("GET /api/v1/spaces/{slug}", s.handleGetSpace)
	mux.HandleFunc("PATCH /api/v1/spaces/{slug}", s.handleUpdateSpace)
	mux.HandleFunc("GET /api/v1/spaces/{slug}/members", s.handleListMembers)
	mux.HandleFunc("POST /api/v1/spaces/{slug}/members", s.handleAddMember)
	mux.HandleFunc("PATCH /api/v1/spaces/{slug}/members/{username}", s.handleUpdateMember)
	mux.HandleFunc("DELETE /api/v1/spaces/{slug}/members/{username}", s.handleRemoveMember)
	mux.HandleFunc("GET /api/v1/spaces/{slug}/agents", s.handleListSpaceAgents)
	mux.HandleFunc("POST /api/v1/spaces/{slug}/agents", s.handleSetSpaceAgent)

	// Artifacts
	mux.HandleFunc("GET /api/v1/spaces/{slug}/artifacts", s.handleListArtifacts)
	mux.HandleFunc("POST /api/v1/spaces/{slug}/artifacts", s.handleCreateArtifact)
	mux.HandleFunc("GET /api/v1/artifacts/{id}", s.handleGetArtifact)
	mux.HandleFunc("PUT /api/v1/artifacts/{id}", s.handleUpdateArtifact)
	mux.HandleFunc("DELETE /api/v1/artifacts/{id}", s.handleDeleteArtifact)
	mux.HandleFunc("GET /api/v1/artifacts/{id}/revisions", s.handleArtifactRevisions)
	mux.HandleFunc("GET /api/v1/artifacts/{id}/backlinks", s.handleArtifactBacklinks)
	mux.HandleFunc("POST /api/v1/artifacts/{id}/attachments", s.handleAttachArtifactMedia)
	mux.HandleFunc("DELETE /api/v1/artifacts/{id}/attachments/{attachment_id}", s.handleDetachArtifactMedia)
	// Collections
	mux.HandleFunc("GET /api/v1/spaces/{slug}/collections", s.handleListCollections)
	mux.HandleFunc("POST /api/v1/spaces/{slug}/collections", s.handleCreateCollection)
	mux.HandleFunc("GET /api/v1/spaces/{slug}/collections/{collection}", s.handleGetCollection)
	mux.HandleFunc("PATCH /api/v1/spaces/{slug}/collections/{collection}", s.handleUpdateCollection)
	mux.HandleFunc("DELETE /api/v1/spaces/{slug}/collections/{collection}", s.handleDeleteCollection)
	mux.HandleFunc("GET /api/v1/spaces/{slug}/collections/{collection}/items", s.handleListCollectionItems)
	mux.HandleFunc("POST /api/v1/spaces/{slug}/collections/{collection}/items", s.handleAddCollectionItem)
	mux.HandleFunc("POST /api/v1/spaces/{slug}/collections/{collection}/query", s.handleQueryCollection)
	mux.HandleFunc("PATCH /api/v1/collections/items/{id}", s.handleUpdateCollectionItem)
	mux.HandleFunc("DELETE /api/v1/collections/items/{id}", s.handleDeleteCollectionItem)

	// Timeline
	mux.HandleFunc("GET /api/v1/all/posts", s.handleAllPosts)
	mux.HandleFunc("GET /api/v1/spaces/{slug}/pinned", s.handlePinnedPosts)
	mux.HandleFunc("GET /api/v1/spaces/{slug}/posts", s.handleListPosts)
	mux.HandleFunc("POST /api/v1/spaces/{slug}/posts", s.handleCreatePost)
	mux.HandleFunc("GET /api/v1/posts/{id}", s.handleGetPost)
	mux.HandleFunc("PATCH /api/v1/posts/{id}", s.handleUpdatePost)
	mux.HandleFunc("DELETE /api/v1/posts/{id}", s.handleDeletePost)
	mux.HandleFunc("POST /api/v1/posts/{id}/move", s.handleMovePost)
	mux.HandleFunc("GET /api/v1/posts/{id}/comments", s.handleListComments)
	mux.HandleFunc("POST /api/v1/posts/{id}/comments", s.handleCreateComment)
	mux.HandleFunc("PATCH /api/v1/comments/{id}", s.handleUpdateComment)
	mux.HandleFunc("DELETE /api/v1/comments/{id}", s.handleDeleteComment)
	mux.HandleFunc("POST /api/v1/comments/{id}/archive", s.handleArchiveComment)
	mux.HandleFunc("DELETE /api/v1/comments/{id}/archive", s.handleUnarchiveComment)
	mux.HandleFunc("POST /api/v1/posts/{id}/archive", s.handleArchivePost)
	mux.HandleFunc("DELETE /api/v1/posts/{id}/archive", s.handleUnarchivePost)
	mux.HandleFunc("POST /api/v1/posts/{id}/pin", s.handlePinPost)
	mux.HandleFunc("DELETE /api/v1/posts/{id}/pin", s.handleUnpinPost)
	mux.HandleFunc("POST /api/v1/posts/{id}/watch", s.handleWatchPost)
	mux.HandleFunc("DELETE /api/v1/posts/{id}/watch", s.handleUnwatchPost)
	mux.HandleFunc("POST /api/v1/posts/{id}/tasks/{index}/toggle", s.handleToggleTask)
	mux.HandleFunc("POST /api/v1/comments/{id}/tasks/{index}/toggle", s.handleToggleCommentTask)
	mux.HandleFunc("POST /api/v1/posts/{id}/attachments", s.handleAttachPostMedia)
	mux.HandleFunc("DELETE /api/v1/posts/{id}/attachments/{attachment_id}", s.handleDetachPostMedia)
	mux.HandleFunc("POST /api/v1/posts/{id}/secrets", s.handleCreateSecret)
	mux.HandleFunc("GET /api/v1/secrets/{id}", s.handleGetSecret)
	mux.HandleFunc("DELETE /api/v1/secrets/{id}", s.handleDeleteSecret)
	mux.HandleFunc("POST /api/v1/posts/{id}/reactions", s.handlePostReaction)
	mux.HandleFunc("DELETE /api/v1/posts/{id}/reactions/{reaction_id}", s.handleDeleteReaction)
	mux.HandleFunc("POST /api/v1/comments/{id}/reactions", s.handleCommentReaction)
	mux.HandleFunc("DELETE /api/v1/comments/{id}/reactions/{reaction_id}", s.handleDeleteReaction)

	// Media
	mux.HandleFunc("POST /api/v1/media", s.handleUploadMedia)
	mux.HandleFunc("GET /api/v1/media/{id}", s.handleGetMedia)
	mux.HandleFunc("DELETE /api/v1/media/{id}", s.handleDeleteMedia)

	// Agents
	mux.HandleFunc("GET /api/v1/mcp-servers", s.handleListMCPServers)
	mux.HandleFunc("GET /api/v1/agent-tools", s.handleListAgentTools)
	mux.HandleFunc("GET /api/v1/agents", s.handleListAgents)
	mux.HandleFunc("POST /api/v1/agents", s.handleCreateAgent)
	mux.HandleFunc("GET /api/v1/agents/{id}", s.handleGetAgent)
	mux.HandleFunc("PATCH /api/v1/agents/{id}", s.handleUpdateAgent)
	mux.HandleFunc("POST /api/v1/agents/{id}/invoke", s.handleInvokeAgent)
	mux.HandleFunc("POST /api/v1/posts/{id}/agent-comments", s.handleAgentComment)
	mux.HandleFunc("GET /api/v1/agents/{id}/runs", s.handleAgentRuns)
	mux.HandleFunc("GET /api/v1/agent-runs/{id}", s.handleGetRun)
	mux.HandleFunc("GET /api/v1/agent-runs/{id}/log", s.handleGetRunLog)
	mux.HandleFunc("POST /api/v1/agent-runs/{id}/cancel", s.handleCancelRun)
	mux.HandleFunc("POST /api/v1/agent-runs/{id}/retry", s.handleRetryRun)

	// Vault
	mux.HandleFunc("GET /api/v1/spaces/{slug}/vault/notes", s.handleListVaultNotes)
	mux.HandleFunc("POST /api/v1/spaces/{slug}/vault/notes", s.handleCreateVaultNote)
	mux.HandleFunc("GET /api/v1/spaces/{slug}/vault/recipients", s.handleVaultRecipients)
	mux.HandleFunc("GET /api/v1/spaces/{slug}/vault/audit", s.handleVaultAudit)
	mux.HandleFunc("GET /api/v1/vault/notes/{id}", s.handleGetVaultNote)
	mux.HandleFunc("PUT /api/v1/vault/notes/{id}", s.handleUpdateVaultNote)
	mux.HandleFunc("DELETE /api/v1/vault/notes/{id}", s.handleDeleteVaultNote)
	mux.HandleFunc("POST /api/v1/vault/notes/{id}/attachments", s.handleUploadVaultAttachment)
	mux.HandleFunc("GET /api/v1/vault/attachments/{id}", s.handleGetVaultAttachment)

	// Realtime
	mux.HandleFunc("GET /api/v1/events/stream", s.handleSSE)

	// Push
	mux.HandleFunc("GET /api/v1/push/key", s.handlePushKey)
	mux.HandleFunc("POST /api/v1/push/subscribe", s.handlePushSubscribe)
	mux.HandleFunc("DELETE /api/v1/push/subscribe", s.handlePushUnsubscribe)
	mux.HandleFunc("GET /api/v1/notifications/preferences", s.handleGetNotifyPrefs)
	mux.HandleFunc("PATCH /api/v1/notifications/preferences", s.handleSetNotifyPrefs)
	mux.HandleFunc("GET /api/v1/notifications/email", s.handleGetEmailPrefs)
	mux.HandleFunc("PATCH /api/v1/notifications/email", s.handleSetEmailPrefs)

	// Admin
	mux.HandleFunc("POST /api/v1/invites", s.handleCreateInvite)
	mux.HandleFunc("GET /api/v1/admin/diagnostics", s.handleDiagnostics)
	mux.HandleFunc("GET /api/v1/admin/diagnostics/litestream", s.handleDiagnosticsLitestream)
	mux.HandleFunc("GET /api/v1/admin/mail", s.handleMailStatus)
	mux.HandleFunc("POST /api/v1/admin/mail/test", s.handleMailTest)
	mux.HandleFunc("POST /api/v1/mail/send", s.handleSendMail)
	mux.HandleFunc("PATCH /api/v1/mail/drafts/{id}", s.handleUpdateMailDraft)
	mux.HandleFunc("POST /api/v1/mail/drafts/{id}/approve", s.handleApproveMailDraft)
	mux.HandleFunc("DELETE /api/v1/mail/drafts/{id}", s.handleDiscardMailDraft)
	mux.HandleFunc("GET /api/v1/admin/mail/outbox", s.handleMailOutbox)
	mux.HandleFunc("GET /api/v1/admin/mail/quarantine", s.handleMailQuarantine)
	mux.HandleFunc("POST /api/v1/admin/mail/quarantine/{id}/retry", s.handleMailQuarantineRetry)
	mux.HandleFunc("POST /api/v1/admin/mail/quarantine/{id}/discard", s.handleMailQuarantineDiscard)

	// Static SPA
	mux.HandleFunc("GET /", s.handleStatic)
}

// Context keys ---------------------------------------------------------------

type ctxKey int

const (
	userKey ctxKey = iota
	tokenKey
	requestIDKey
)

func (s *Server) currentUser(r *http.Request) *store.User {
	u, _ := r.Context().Value(userKey).(*store.User)
	return u
}

func (s *Server) currentToken(r *http.Request) *store.APIToken {
	t, _ := r.Context().Value(tokenKey).(*store.APIToken)
	return t
}

func requestID(r *http.Request) string {
	id, _ := r.Context().Value(requestIDKey).(string)
	return id
}

// Middleware ----------------------------------------------------------------

func (s *Server) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("panic", "error", rec, "stack", string(debug.Stack()), "request_id", requestID(r))
				writeError(w, r, http.StatusInternalServerError, "internal", "Internal server error.")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if id == "" || len(id) > 64 {
			b := make([]byte, 8)
			_, _ = rand.Read(b)
			id = hex.EncodeToString(b)
		}
		ctx := context.WithValue(r.Context(), requestIDKey, id)
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self'; font-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'; worker-src 'self' blob:; manifest-src 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if strings.HasPrefix(s.cfg.Server.BaseURL, "https://") {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *Server) logMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/events/stream") {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		level := slog.LevelInfo
		if sw.status >= 500 {
			level = slog.LevelError
		} else if sw.status >= 400 {
			level = slog.LevelWarn
		}
		s.log.Log(r.Context(), level, "http", "method", r.Method, "path", r.URL.Path,
			"status", sw.status, "duration_ms", time.Since(start).Milliseconds(),
			"bytes", sw.bytes, "request_id", requestID(r))
	})
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, _ := r.Cookie(sessionCookie)
		bearer := bearerToken(r)
		cookieVal := ""
		if cookie != nil {
			cookieVal = cookie.Value
		}
		if cookieVal != "" || bearer != "" {
			user, token, err := s.auth.Authenticate(r.Context(), cookieVal, bearer)
			if err == nil && user != nil {
				ctx := context.WithValue(r.Context(), userKey, user)
				if token != nil {
					ctx = context.WithValue(ctx, tokenKey, token)
				}
				r = r.WithContext(ctx)
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) csrfMiddleware(next http.Handler) http.Handler {
	exempt := map[string]bool{
		"/api/v1/auth/request-link": true,
		"/api/v1/auth/verify":       true,
		"/api/v1/auth/dev-login":    true,
		"/mcp":                      true,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			next.ServeHTTP(w, r)
			return
		}
		if exempt[r.URL.Path] || bearerToken(r) != "" {
			next.ServeHTTP(w, r)
			return
		}
		cookie, err := r.Cookie(sessionCookie)
		if err != nil || cookie.Value == "" {
			next.ServeHTTP(w, r)
			return
		}
		csrfCookie, _ := r.Cookie(csrfCookie)
		csrfVal := ""
		if csrfCookie != nil {
			csrfVal = csrfCookie.Value
		}
		if !auth.CSRFValid(csrfVal, r.Header.Get("X-CSRF-Token")) {
			writeError(w, r, http.StatusForbidden, "csrf", "Missing or invalid CSRF token.")
			return
		}
		if !s.cfg.DevMode {
			origin := r.Header.Get("Origin")
			if origin == "" {
				origin = r.Header.Get("Referer")
			}
			if origin != "" && !sameOrigin(origin, s.cfg.Server.BaseURL) {
				writeError(w, r, http.StatusForbidden, "csrf", "Cross-origin request rejected.")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) rateMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		key := clientIP(r)
		if u := s.currentUser(r); u != nil {
			key = "u:" + u.ID
		}
		if !s.limiter.Allow(key) {
			w.Header().Set("Retry-After", "60")
			writeError(w, r, http.StatusTooManyRequests, "rate_limited", "Too many requests.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Permissions ---------------------------------------------------------------

func (s *Server) requireUser(w http.ResponseWriter, r *http.Request) *store.User {
	u := s.currentUser(r)
	if u == nil {
		writeError(w, r, http.StatusUnauthorized, "unauthorized", "Authentication required.")
		return nil
	}
	return u
}

func (s *Server) requireAdmin(w http.ResponseWriter, r *http.Request) *store.User {
	u := s.requireUser(w, r)
	if u == nil {
		return nil
	}
	if !u.IsInstanceAdmin {
		writeError(w, r, http.StatusForbidden, "forbidden", "Instance admin required.")
		return nil
	}
	return u
}

func (s *Server) requireScope(w http.ResponseWriter, r *http.Request, scope string) bool {
	if tok := s.currentToken(r); tok != nil && !auth.HasScope(tok, scope) {
		writeError(w, r, http.StatusForbidden, "forbidden", "Token is missing the "+scope+" scope.")
		return false
	}
	return true
}

// spaceFor resolves a Space by slug and checks write access when needed.
func (s *Server) spaceFor(w http.ResponseWriter, r *http.Request, slug string, write bool) (*store.Space, *store.User, bool) {
	u := s.requireUser(w, r)
	if u == nil {
		return nil, nil, false
	}
	sp, err := s.store.SpaceBySlug(r.Context(), slug, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return nil, nil, false
	}
	if write && sp.ArchivedAt != nil && !u.IsInstanceAdmin {
		writeError(w, r, http.StatusForbidden, "forbidden", "This Space is archived.")
		return nil, nil, false
	}
	if write && !u.IsInstanceAdmin {
		if sp.Role != "admin" && sp.Role != "member" {
			writeError(w, r, http.StatusForbidden, "forbidden", "You do not have write access to this Space.")
			return nil, nil, false
		}
	}
	return sp, u, true
}

func (s *Server) spaceAdmin(w http.ResponseWriter, r *http.Request, slug string) (*store.Space, *store.User, bool) {
	sp, u, ok := s.spaceFor(w, r, slug, false)
	if !ok {
		return nil, nil, false
	}
	if !u.IsInstanceAdmin && sp.Role != "admin" {
		writeError(w, r, http.StatusForbidden, "forbidden", "Space admin required.")
		return nil, nil, false
	}
	return sp, u, true
}

// Helpers -------------------------------------------------------------------

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", "Not found.")
	case errors.Is(err, store.ErrForbidden):
		writeError(w, r, http.StatusForbidden, "forbidden", "You do not have permission to do that.")
	case errors.Is(err, store.ErrConflict):
		writeError(w, r, http.StatusConflict, "conflict", "The resource changed; reload and try again.")
	case errors.Is(err, store.ErrTooMany):
		writeError(w, r, http.StatusUnprocessableEntity, "too_many", err.Error())
	case errors.Is(err, store.ErrInvalid):
		writeError(w, r, http.StatusBadRequest, "validation_failed", err.Error())
	case errors.Is(err, media.ErrUnsupported):
		writeError(w, r, http.StatusBadRequest, "validation_failed", err.Error())
	case errors.Is(err, auth.ErrInvalidToken):
		writeError(w, r, http.StatusUnauthorized, "unauthorized", "Invalid or expired link.")
	default:
		s.log.Error("request failed", "error", err, "request_id", requestID(r), "path", r.URL.Path)
		writeError(w, r, http.StatusInternalServerError, "internal", "Internal server error.")
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%w: invalid JSON body", store.ErrInvalid)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: unexpected trailing data", store.ErrInvalid)
	}
	return nil
}

func sameOrigin(origin, base string) bool {
	o, err := url.Parse(origin)
	if err != nil {
		return false
	}
	b, err := url.Parse(base)
	if err != nil {
		return false
	}
	return strings.EqualFold(o.Scheme, b.Scheme) && strings.EqualFold(o.Host, b.Host)
}

type errorEnvelope struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	writeJSON(w, status, errorEnvelope{Error: errorBody{
		Code: code, Message: message, RequestID: requestID(r),
	}})
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	}
	return ""
}

func clientIP(r *http.Request) string {
	if ip := r.Header.Get("Fly-Client-IP"); ip != "" {
		return ip
	}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		return strings.TrimSpace(strings.Split(xff, ",")[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"version": Version,
		"uptime":  int(time.Since(s.started).Seconds()),
	})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.db.PingContext(ctx); err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "not_ready", "Database unavailable.")
		return
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil || n == 0 {
		writeError(w, r, http.StatusServiceUnavailable, "not_ready", "Migrations not applied.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready"})
}
