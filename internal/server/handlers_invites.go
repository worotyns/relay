package server

import (
	"net/http"
	netmail "net/mail"
	"strings"
	"time"

	"github.com/worotyns/relay/internal/store"
)

func (s *Server) handleCreateInvite(w http.ResponseWriter, r *http.Request) {
	u := s.requireAdmin(w, r)
	if u == nil {
		return
	}
	var in struct {
		Email      string   `json:"email"`
		SpaceSlugs []string `json:"space_slugs"`
	}
	if err := decodeJSON(w, r, &in, 32<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	addr, err := netmail.ParseAddress(strings.TrimSpace(in.Email))
	if err != nil || addr.Address == "" {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Enter a valid email address.")
		return
	}
	email := strings.ToLower(addr.Address)
	if len(in.SpaceSlugs) > 50 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "At most 50 Spaces can be selected.")
		return
	}
	slugs := make([]string, 0, len(in.SpaceSlugs))
	seen := map[string]bool{}
	for _, slug := range in.SpaceSlugs {
		slug = strings.ToLower(strings.TrimSpace(slug))
		if slug == "" || seen[slug] {
			continue
		}
		sp, err := s.store.SpaceBySlug(r.Context(), slug, u.ID)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "validation_failed", "Unknown Space: "+slug)
			return
		}
		if sp.ArchivedAt != nil {
			writeError(w, r, http.StatusBadRequest, "validation_failed", "Archived Space: "+slug)
			return
		}
		seen[slug] = true
		slugs = append(slugs, slug)
	}
	if _, err := s.store.CreateInvitation(r.Context(), email, u.ID, slugs,
		store.FormatTime(time.Now().Add(30*24*time.Hour))); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.auth.RequestInviteLink(r.Context(), email, clientIP(r)); err != nil {
		s.log.Warn("invite link request failed", "error", err)
		// The invitation is stored; an admin can resend later. Do not expose SMTP details.
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"status": "sent", "email": email, "space_slugs": slugs,
	})
}
