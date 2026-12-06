package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/worotyns/relay/internal/auth"
)

var allowedTokenScopes = map[string]bool{
	"posts:read":        true,
	"posts:write":       true,
	"comments:read":     true,
	"comments:write":    true,
	"spaces:read":       true,
	"agents:invoke":     true,
	"vault:metadata":    true,
	"media:write":       true,
	"artifacts:read":    true,
	"artifacts:write":   true,
	"collections:read":  true,
	"collections:write": true,
}

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	tokens, err := s.store.ListAPITokens(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": tokens})
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	var in struct {
		Name        string   `json:"name"`
		Scopes      []string `json:"scopes"`
		ExpiresDays int      `json:"expires_days"`
	}
	if err := decodeJSON(w, r, &in, 16<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 60 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Token name must be 1-60 characters.")
		return
	}
	if len(in.Scopes) == 0 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "At least one scope is required.")
		return
	}
	for _, sc := range in.Scopes {
		if !allowedTokenScopes[sc] {
			writeError(w, r, http.StatusBadRequest, "validation_failed", "Unknown scope: "+sc)
			return
		}
	}
	if in.ExpiresDays < 0 || in.ExpiresDays > 3650 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "expires_days must be 0..3650.")
		return
	}
	var expiresAt *string
	if in.ExpiresDays > 0 {
		v := time.Now().Add(time.Duration(in.ExpiresDays) * 24 * time.Hour).
			UTC().Format("2006-01-02T15:04:05.000Z")
		expiresAt = &v
	}
	raw, prefix, hash, err := auth.NewAPIToken()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tok, err := s.store.CreateAPIToken(r.Context(), u.ID, in.Name, prefix, hash, in.Scopes, expiresAt)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": raw, "api_token": tok})
}

func (s *Server) handleRevokeToken(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if err := s.store.RevokeAPIToken(r.Context(), u.ID, r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
