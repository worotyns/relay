package server

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/worotyns/relay/internal/store"
)

func (s *Server) mailDiagnostics(r *http.Request) map[string]any {
	if s.mail == nil {
		return map[string]any{"enabled": false}
	}
	status, err := s.mail.Status(r.Context())
	if err != nil {
		return map[string]any{"enabled": s.cfg.Mail.Enabled, "error": "status unavailable"}
	}
	return map[string]any{
		"enabled":          status.Enabled,
		"inbound_driver":   status.InboundDriver,
		"address":          status.Address,
		"policy":           status.Policy,
		"outbound_enabled": status.OutboundEnabled,
		"stats":            status.Stats,
		"account":          status.Account,
	}
}

func (s *Server) handleMailStatus(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if s.mail == nil {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
		return
	}
	status, err := s.mail.Status(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleMailTest(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if s.mail == nil {
		writeError(w, r, http.StatusServiceUnavailable, "mail_disabled", "Mail is not configured.")
		return
	}
	var in struct {
		To string `json:"to"`
	}
	// An empty body is valid: it only checks the inbound connection.
	if r.ContentLength > 0 {
		if err := decodeJSON(w, r, &in, 8<<10); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if err := s.mail.Test(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	queued := false
	if in.To != "" {
		if err := s.mail.EnqueueTest(r.Context(), in.To); err != nil {
			s.fail(w, r, err)
			return
		}
		queued = true
	}
	writeJSON(w, http.StatusOK, map[string]any{"inbound_ok": true, "queued": queued})
}

func (s *Server) handleMailOutbox(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	status := r.URL.Query().Get("status")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := s.store.ListMailOutbox(r.Context(), status, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleMailQuarantine(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	items, err := s.store.ListMailQuarantine(r.Context(), limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleMailQuarantineRetry(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if s.mail == nil {
		writeError(w, r, http.StatusServiceUnavailable, "mail_disabled", "Mail is not configured.")
		return
	}
	if err := s.mail.RetryQuarantine(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMailQuarantineDiscard(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if err := s.store.DeleteMailQuarantine(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGetEmailPrefs(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	raw, err := s.store.NotifyPrefs(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p := store.ReadNotificationPrefs(raw)
	writeJSON(w, http.StatusOK, emailPrefs{
		Email: p.Email, Mentions: p.Mentions, Replies: p.Replies,
		Watch: p.Watch, MutedSpaces: p.MutedSpaces,
	})
}

type emailPrefs struct {
	Email       bool     `json:"email"`
	Mentions    bool     `json:"mentions"`
	Replies     bool     `json:"replies"`
	Watch       bool     `json:"watch"`
	MutedSpaces []string `json:"muted_spaces,omitempty"`
}

func (s *Server) handleSetEmailPrefs(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	var in struct {
		Email       *bool     `json:"email"`
		Mentions    *bool     `json:"mentions"`
		Replies     *bool     `json:"replies"`
		Watch       *bool     `json:"watch"`
		MutedSpaces *[]string `json:"muted_spaces"`
	}
	if err := decodeJSON(w, r, &in, 8<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	raw, err := s.store.NotifyPrefs(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p := store.ReadNotificationPrefs(raw)
	if in.Email != nil {
		p.Email = *in.Email
	}
	if in.Mentions != nil {
		p.Mentions = *in.Mentions
	}
	if in.Replies != nil {
		p.Replies = *in.Replies
	}
	if in.Watch != nil {
		p.Watch = *in.Watch
	}
	if in.MutedSpaces != nil {
		p.MutedSpaces = *in.MutedSpaces
	}
	encoded, _ := json.Marshal(p)
	if err := s.store.SetNotifyPrefs(r.Context(), u.ID, string(encoded)); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, emailPrefs{
		Email: p.Email, Mentions: p.Mentions, Replies: p.Replies,
		Watch: p.Watch, MutedSpaces: p.MutedSpaces,
	})
}
