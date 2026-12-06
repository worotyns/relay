package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/worotyns/relay/internal/store"
)

// artifactFor loads an artifact and ensures the caller can read its Space.
func (s *Server) artifactFor(w http.ResponseWriter, r *http.Request) (*store.Artifact, *store.Space, *store.User, bool) {
	u := s.requireUser(w, r)
	if u == nil {
		return nil, nil, nil, false
	}
	a, err := s.store.GetArtifact(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return nil, nil, nil, false
	}
	sp, _, ok := s.spaceFor(w, r, a.Space.Slug, false)
	if !ok {
		return nil, nil, nil, false
	}
	return a, sp, u, true
}

func (s *Server) handleListArtifacts(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceFor(w, r, r.PathValue("slug"), false)
	if !ok {
		return
	}
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	includeArchived := strings.EqualFold(r.URL.Query().Get("archived"), "1") ||
		strings.EqualFold(r.URL.Query().Get("archived"), "true")
	items, err := s.store.ListArtifacts(r.Context(), sp.ID, r.URL.Query().Get("q"), includeArchived, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateArtifact(w http.ResponseWriter, r *http.Request) {
	sp, u, ok := s.spaceFor(w, r, r.PathValue("slug"), true)
	if !ok {
		return
	}
	if !s.requireScope(w, r, "artifacts:write") {
		return
	}
	var in struct {
		Slug        string `json:"slug"`
		Title       string `json:"title"`
		Description string `json:"description"`
		ContentMD   string `json:"content_md"`
	}
	if err := decodeJSON(w, r, &in, 2<<20); err != nil {
		s.fail(w, r, err)
		return
	}
	artifact, err := s.store.CreateArtifact(r.Context(), store.CreateArtifactInput{
		SpaceID:     sp.ID,
		AuthorID:    u.ID,
		Slug:        in.Slug,
		Title:       in.Title,
		Description: in.Description,
		ContentMD:   in.ContentMD,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "artifact.created", sp.ID, u.ID, artifact)
	writeJSON(w, http.StatusCreated, artifact)
}

func (s *Server) handleGetArtifact(w http.ResponseWriter, r *http.Request) {
	a, _, _, ok := s.artifactFor(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) handleUpdateArtifact(w http.ResponseWriter, r *http.Request) {
	a, sp, u, ok := s.artifactFor(w, r)
	if !ok {
		return
	}
	if sp.ArchivedAt != nil && !u.IsInstanceAdmin {
		writeError(w, r, http.StatusForbidden, "forbidden", "This Space is archived.")
		return
	}
	if !u.IsInstanceAdmin && sp.Role != "admin" && sp.Role != "member" {
		writeError(w, r, http.StatusForbidden, "forbidden", "You do not have write access to this Space.")
		return
	}
	if !s.requireScope(w, r, "artifacts:write") {
		return
	}
	var in struct {
		Title        string `json:"title"`
		Description  string `json:"description"`
		ContentMD    string `json:"content_md"`
		BaseRevision int    `json:"base_revision"`
	}
	if err := decodeJSON(w, r, &in, 2<<20); err != nil {
		s.fail(w, r, err)
		return
	}
	updated, err := s.store.UpdateArtifact(r.Context(), store.UpdateArtifactInput{
		ID:           a.ID,
		EditorID:     u.ID,
		Title:        in.Title,
		Description:  in.Description,
		ContentMD:    in.ContentMD,
		BaseRevision: in.BaseRevision,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "artifact.updated", sp.ID, u.ID, updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteArtifact(w http.ResponseWriter, r *http.Request) {
	a, sp, u, ok := s.artifactFor(w, r)
	if !ok {
		return
	}
	canDelete := a.CreatedBy.ID == u.ID || u.IsInstanceAdmin || sp.Role == "admin"
	if !canDelete {
		writeError(w, r, http.StatusForbidden, "forbidden", "You cannot delete this artifact.")
		return
	}
	if !s.requireScope(w, r, "artifacts:write") {
		return
	}
	if err := s.store.DeleteArtifact(r.Context(), a.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "artifact.deleted", sp.ID, u.ID, map[string]string{
		"artifact_id": a.ID,
		"space_slug":  sp.Slug,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleArtifactRevisions(w http.ResponseWriter, r *http.Request) {
	a, _, _, ok := s.artifactFor(w, r)
	if !ok {
		return
	}
	revisions, err := s.store.ListArtifactRevisions(r.Context(), a.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": revisions})
}

func (s *Server) handleArtifactBacklinks(w http.ResponseWriter, r *http.Request) {
	a, _, _, ok := s.artifactFor(w, r)
	if !ok {
		return
	}
	backlinks, err := s.store.ListArtifactBacklinks(r.Context(), a.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": backlinks})
}

func (s *Server) handleAttachArtifactMedia(w http.ResponseWriter, r *http.Request) {
	a, sp, u, ok := s.artifactFor(w, r)
	if !ok {
		return
	}
	if sp.ArchivedAt != nil && !u.IsInstanceAdmin {
		writeError(w, r, http.StatusForbidden, "forbidden", "This Space is archived.")
		return
	}
	if !u.IsInstanceAdmin && sp.Role != "admin" && sp.Role != "member" {
		writeError(w, r, http.StatusForbidden, "forbidden", "You do not have write access to this Space.")
		return
	}
	if !s.requireScope(w, r, "artifacts:write") {
		return
	}
	var in struct {
		AttachmentIDs []string `json:"attachment_ids"`
	}
	if err := decodeJSON(w, r, &in, 64<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	updated, err := s.store.AttachToArtifact(r.Context(), a.ID, u.ID, in.AttachmentIDs)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "artifact.updated", sp.ID, u.ID, updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDetachArtifactMedia(w http.ResponseWriter, r *http.Request) {
	a, sp, u, ok := s.artifactFor(w, r)
	if !ok {
		return
	}
	if sp.ArchivedAt != nil && !u.IsInstanceAdmin {
		writeError(w, r, http.StatusForbidden, "forbidden", "This Space is archived.")
		return
	}
	if !u.IsInstanceAdmin && sp.Role != "admin" && sp.Role != "member" {
		writeError(w, r, http.StatusForbidden, "forbidden", "You do not have write access to this Space.")
		return
	}
	if !s.requireScope(w, r, "artifacts:write") {
		return
	}
	att, err := s.store.GetAttachment(r.Context(), r.PathValue("attachment_id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if att.ArtifactID == nil || *att.ArtifactID != a.ID {
		writeError(w, r, http.StatusNotFound, "not_found", "Attachment is not part of this artifact.")
		return
	}
	if err := s.media.Delete(r.Context(), att.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	if updated, err := s.store.GetArtifact(r.Context(), a.ID); err == nil {
		_, _ = s.events.Emit(r.Context(), "artifact.updated", sp.ID, u.ID, updated)
	}
	w.WriteHeader(http.StatusNoContent)
}
