package server

import (
	"net/http"
	"strings"

	"github.com/worotyns/relay/internal/store"
)

func (s *Server) handleMovePost(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "posts:write") {
		return
	}
	var in struct {
		SpaceSlug string `json:"space_slug"`
	}
	if err := decodeJSON(w, r, &in, 8<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	slug := strings.TrimSpace(in.SpaceSlug)
	if slug == "" {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "space_slug is required.")
		return
	}

	post, err := s.store.GetPost(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if post.DeletedAt != nil {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	if post.ArchivedAt != nil {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Restore the post before moving it.")
		return
	}
	if len(post.Secrets) > 0 {
		writeError(w, r, http.StatusBadRequest, "validation_failed",
			"Posts with encrypted secrets cannot be moved. Delete the secrets first.")
		return
	}

	source, err := s.store.SpaceBySlug(r.Context(), post.Space.Slug, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	target, err := s.store.SpaceBySlug(r.Context(), slug, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if source.ArchivedAt != nil {
		writeError(w, r, http.StatusForbidden, "forbidden", "The source Space is archived.")
		return
	}
	if target.ArchivedAt != nil {
		writeError(w, r, http.StatusForbidden, "forbidden", "The target Space is archived.")
		return
	}
	if target.ID == source.ID {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "The post is already in that Space.")
		return
	}

	canWriteTarget := target.Role == "admin" || target.Role == "member"
	allowed := u.IsInstanceAdmin ||
		(post.Author.ID == u.ID && canWriteTarget) ||
		(source.Role == "admin" && target.Role == "admin")
	if !allowed {
		writeError(w, r, http.StatusForbidden, "forbidden",
			"You must be able to write in the target Space to move this post.")
		return
	}

	moved, err := s.store.MovePost(r.Context(), post.ID, u.ID, target.ID, u.IsInstanceAdmin)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "post.moved", target.ID, u.ID, map[string]any{
		"post_id":       moved.ID,
		"from_space_id": source.ID,
		"to_space_id":   target.ID,
		"post":          moved,
	})
	_, _ = s.events.Emit(r.Context(), "post.updated", target.ID, u.ID, moved)
	writeJSON(w, http.StatusOK, moved)
}
