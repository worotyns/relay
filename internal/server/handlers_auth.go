package server

import (
	"errors"
	"net/http"
	"net/mail"
	"strings"

	"github.com/worotyns/relay/internal/auth"
	"github.com/worotyns/relay/internal/store"
)

func (s *Server) handleRequestLink(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
	}
	if err := decodeJSON(w, r, &in, 8<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	addr, err := mail.ParseAddress(strings.TrimSpace(in.Email))
	if err != nil || addr.Address == "" {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Enter a valid email address.")
		return
	}
	if !s.authLimit.Allow("link:"+clientIP(r)) || !s.authLimit.Allow("link-email:"+strings.ToLower(addr.Address)) {
		w.Header().Set("Retry-After", "60")
		writeError(w, r, http.StatusTooManyRequests, "rate_limited", "Too many requests. Try again later.")
		return
	}
	if err := s.auth.RequestLink(r.Context(), addr.Address, clientIP(r)); err != nil {
		// Never reveal whether the address was allowed or a send failed.
		s.log.Warn("magic link request failed", "error", err)
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "sent"})
}

func (s *Server) handleAuthConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"dev_mode":         s.cfg.DevMode,
		"vapid_public_key": s.cfg.Push.VAPIDPublicKey,
		"version":          Version,
		"base_url":         s.cfg.Server.BaseURL,
	})
}

func (s *Server) handleVerify(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(w, r, &in, 8<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	if strings.TrimSpace(in.Token) == "" {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Token is required.")
		return
	}
	if !s.authLimit.Allow("verify:" + clientIP(r)) {
		w.Header().Set("Retry-After", "60")
		writeError(w, r, http.StatusTooManyRequests, "rate_limited", "Too many attempts.")
		return
	}
	user, session, csrf, err := s.auth.Verify(r.Context(), in.Token, r.UserAgent(), clientIP(r))
	if err != nil {
		if errors.Is(err, auth.ErrInvalidToken) {
			writeError(w, r, http.StatusUnauthorized, "unauthorized", "This link is invalid or has expired.")
			return
		}
		s.fail(w, r, err)
		return
	}
	s.setAuthCookies(w, session, csrf)
	writeJSON(w, http.StatusOK, map[string]any{
		"user":       user,
		"csrf_token": csrf,
	})
}

func (s *Server) handleDevLogin(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.DevMode {
		writeError(w, r, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	var in struct {
		Email string `json:"email"`
	}
	if err := decodeJSON(w, r, &in, 8<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	addr, err := mail.ParseAddress(strings.TrimSpace(in.Email))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Enter a valid email address.")
		return
	}
	user, session, csrf, err := s.auth.DevLogin(r.Context(), addr.Address, r.UserAgent(), clientIP(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.setAuthCookies(w, session, csrf)
	writeJSON(w, http.StatusOK, map[string]any{"user": user, "csrf_token": csrf})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	spaces, err := s.store.ListSpaces(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	resp := map[string]any{
		"user":             u,
		"spaces":           spaces,
		"csrf_token":       s.csrfFromRequest(r),
		"dev_mode":         s.cfg.DevMode,
		"version":          Version,
		"vapid_public_key": s.cfg.Push.VAPIDPublicKey,
		"vault_enabled":    true,
		"agent_provider":   s.cfg.Agents.Provider,
		"agent_configured": s.cfg.Agents.APIKey != "",
	}
	if tok := s.currentToken(r); tok != nil {
		resp["token"] = tok
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		_ = s.auth.Logout(r.Context(), c.Value)
	}
	s.clearAuthCookies(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePublicUser(w http.ResponseWriter, r *http.Request) {
	if s.requireUser(w, r) == nil {
		return
	}
	u, err := s.store.PublicUserByUsername(r.Context(), r.PathValue("username"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) handleListKeys(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	keys, err := s.store.ListKeys(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": keys})
}

func (s *Server) handleUserKeys(w http.ResponseWriter, r *http.Request) {
	if s.requireUser(w, r) == nil {
		return
	}
	keys, err := s.store.ListKeysByUsername(r.Context(), r.PathValue("username"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": keys})
}

func (s *Server) handleRegisterKey(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	var in struct {
		Fingerprint string `json:"fingerprint"`
		Armored     string `json:"public_key_armored"`
		Label       string `json:"label"`
	}
	if err := decodeJSON(w, r, &in, 256<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	fp := strings.ToUpper(strings.TrimSpace(in.Fingerprint))
	if !validFingerprint(fp) {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Invalid key fingerprint.")
		return
	}
	if len(in.Armored) < 64 || len(in.Armored) > 200000 ||
		!strings.Contains(in.Armored, "BEGIN PGP PUBLIC KEY BLOCK") {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Invalid armored public key.")
		return
	}
	if len(in.Label) > 80 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Label is too long.")
		return
	}
	key, err := s.store.RegisterKey(r.Context(), u.ID, fp, in.Armored, in.Label)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeError(w, r, http.StatusConflict, "conflict", "This key is already registered.")
			return
		}
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, key)
}

func (s *Server) handleRevokeKey(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if err := s.store.RevokeKey(r.Context(), u.ID, r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func validFingerprint(fp string) bool {
	if len(fp) < 16 || len(fp) > 128 || len(fp)%2 != 0 {
		return false
	}
	for _, r := range fp {
		if !((r >= '0' && r <= '9') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}
