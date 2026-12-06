package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/worotyns/relay/internal/store"
)

func (s *Server) handleListSpaces(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	spaces, err := s.store.ListSpaces(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": spaces})
}

func (s *Server) handleCreateSpace(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	var in struct {
		Slug        string `json:"slug"`
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := decodeJSON(w, r, &in, 32<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	in.Slug = strings.ToLower(strings.TrimSpace(in.Slug))
	in.Name = strings.TrimSpace(in.Name)
	if !validSlug(in.Slug) {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Slug must be 2-40 characters: a-z, 0-9 or -.")
		return
	}
	if len(in.Name) < 1 || len(in.Name) > 80 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Name must be 1-80 characters.")
		return
	}
	if len(in.Description) > 500 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Description is too long.")
		return
	}
	sp, err := s.store.CreateSpace(r.Context(), u.ID, in.Slug, in.Name, in.Description)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "space.updated", sp.ID, u.ID, sp)
	writeJSON(w, http.StatusCreated, sp)
}

func (s *Server) handleGetSpace(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceFor(w, r, r.PathValue("slug"), false)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, sp)
}

func (s *Server) handleUpdateSpace(w http.ResponseWriter, r *http.Request) {
	sp, u, ok := s.spaceAdmin(w, r, r.PathValue("slug"))
	if !ok {
		return
	}
	var in struct {
		Name           string   `json:"name"`
		Description    string   `json:"description"`
		Archived       *bool    `json:"archived"`
		ReactionEmojis []string `json:"reaction_emojis"`
	}
	if err := decodeJSON(w, r, &in, 32<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	if in.Name != "" && (len(in.Name) < 1 || len(in.Name) > 80) {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Name must be 1-80 characters.")
		return
	}
	reactions := in.ReactionEmojis
	if reactions != nil {
		reactions = normalizeReactions(reactions)
		if len(reactions) == 0 || len(reactions) > 20 {
			writeError(w, r, http.StatusBadRequest, "validation_failed", "Keep 1-20 reactions.")
			return
		}
	}
	updated, err := s.store.UpdateSpace(r.Context(), sp.ID, strings.TrimSpace(in.Name), in.Description, in.Archived, reactions)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "space.updated", sp.ID, u.ID, updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleListMembers(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceFor(w, r, r.PathValue("slug"), false)
	if !ok {
		return
	}
	members, err := s.store.ListMembers(r.Context(), sp.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": members})
}

func (s *Server) handleAddMember(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceAdmin(w, r, r.PathValue("slug"))
	if !ok {
		return
	}
	var in struct {
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	if err := decodeJSON(w, r, &in, 16<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	if in.Role == "" {
		in.Role = "member"
	}
	username := strings.ToLower(strings.TrimSpace(in.Username))
	if !validUsername(username) {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Invalid username.")
		return
	}
	m, err := s.store.AddMember(r.Context(), sp.ID, username, in.Role)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, m)
}

func (s *Server) handleUpdateMember(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceAdmin(w, r, r.PathValue("slug"))
	if !ok {
		return
	}
	target, err := s.store.UserByUsername(r.Context(), r.PathValue("username"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in struct {
		Role string `json:"role"`
	}
	if err := decodeJSON(w, r, &in, 8<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.ensureNotLastAdmin(r, sp.ID, target.ID, in.Role); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.store.UpdateMemberRole(r.Context(), sp.ID, target.ID, in.Role); err != nil {
		s.fail(w, r, err)
		return
	}
	members, err := s.store.ListMembers(r.Context(), sp.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, m := range members {
		if m.User.ID == target.ID {
			writeJSON(w, http.StatusOK, m)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRemoveMember(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceAdmin(w, r, r.PathValue("slug"))
	if !ok {
		return
	}
	target, err := s.store.UserByUsername(r.Context(), r.PathValue("username"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.ensureNotLastAdmin(r, sp.ID, target.ID, ""); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.store.RemoveMember(r.Context(), sp.ID, target.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ensureNotLastAdmin blocks removing or demoting the only Space admin.
func (s *Server) ensureNotLastAdmin(r *http.Request, spaceID, targetID, newRole string) error {
	role, err := s.store.MemberRole(r.Context(), spaceID, targetID)
	if err != nil {
		return err
	}
	if role != "admin" || newRole == "admin" {
		return nil
	}
	members, err := s.store.ListMembers(r.Context(), spaceID)
	if err != nil {
		return err
	}
	admins := 0
	for _, m := range members {
		if m.Role == "admin" {
			admins++
		}
	}
	if admins <= 1 {
		return store.ErrInvalid
	}
	return nil
}

func (s *Server) handleListSpaceAgents(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceFor(w, r, r.PathValue("slug"), false)
	if !ok {
		return
	}
	agents, err := s.store.ListSpaceAgents(r.Context(), sp.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": agents})
}

func (s *Server) handleSetSpaceAgent(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceAdmin(w, r, r.PathValue("slug"))
	if !ok {
		return
	}
	var in struct {
		AgentID         string          `json:"agent_id"`
		Enabled         *bool           `json:"enabled"`
		ToolPermissions json.RawMessage `json:"tool_permissions"`
	}
	if err := decodeJSON(w, r, &in, 64<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	if in.AgentID == "" {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "agent_id is required.")
		return
	}
	if _, err := s.store.AgentByID(r.Context(), in.AgentID); err != nil {
		s.fail(w, r, err)
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	perms := "{}"
	if len(in.ToolPermissions) > 0 {
		perms = string(in.ToolPermissions)
	}
	if err := s.store.SetSpaceAgent(r.Context(), sp.ID, in.AgentID, enabled, perms); err != nil {
		s.fail(w, r, err)
		return
	}
	agents, err := s.store.ListSpaceAgents(r.Context(), sp.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": agents})
}

func normalizeReactions(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		v := strings.TrimSpace(raw)
		if v == "" || len(v) > 32 || strings.ContainsAny(v, "\n\r\t") || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}
