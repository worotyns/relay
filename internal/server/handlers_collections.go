package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/worotyns/relay/internal/store"
)

// Collections ---------------------------------------------------------------

func (s *Server) handleListCollections(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceFor(w, r, r.PathValue("slug"), false)
	if !ok {
		return
	}
	items, err := s.store.ListCollections(r.Context(), sp.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateCollection(w http.ResponseWriter, r *http.Request) {
	sp, u, ok := s.spaceAdmin(w, r, r.PathValue("slug"))
	if !ok {
		return
	}
	if !s.requireScope(w, r, "collections:write") {
		return
	}
	var in struct {
		Slug        string          `json:"slug"`
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Schema      json.RawMessage `json:"schema"`
	}
	if err := decodeJSON(w, r, &in, 128<<10); err != nil {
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
	c, err := s.store.CreateCollection(r.Context(), sp.ID, u.ID, in.Slug, in.Name, in.Description, in.Schema)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "collection.created", sp.ID, u.ID, c)
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) handleGetCollection(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceFor(w, r, r.PathValue("slug"), false)
	if !ok {
		return
	}
	c, err := s.store.CollectionBySlug(r.Context(), sp.ID, r.PathValue("collection"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleUpdateCollection(w http.ResponseWriter, r *http.Request) {
	sp, u, ok := s.spaceAdmin(w, r, r.PathValue("slug"))
	if !ok {
		return
	}
	if !s.requireScope(w, r, "collections:write") {
		return
	}
	c, err := s.store.CollectionBySlug(r.Context(), sp.ID, r.PathValue("collection"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in struct {
		Name        *string         `json:"name"`
		Description *string         `json:"description"`
		Schema      json.RawMessage `json:"schema"`
	}
	if err := decodeJSON(w, r, &in, 128<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	if in.Name != nil {
		trimmed := strings.TrimSpace(*in.Name)
		if len(trimmed) < 1 || len(trimmed) > 80 {
			writeError(w, r, http.StatusBadRequest, "validation_failed", "Name must be 1-80 characters.")
			return
		}
		in.Name = &trimmed
	}
	if in.Description != nil && len(*in.Description) > 500 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Description is too long.")
		return
	}
	updated, err := s.store.UpdateCollection(r.Context(), c.ID, u.ID, in.Name, in.Description, in.Schema)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "collection.updated", sp.ID, u.ID, updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteCollection(w http.ResponseWriter, r *http.Request) {
	sp, u, ok := s.spaceAdmin(w, r, r.PathValue("slug"))
	if !ok {
		return
	}
	if !s.requireScope(w, r, "collections:write") {
		return
	}
	c, err := s.store.CollectionBySlug(r.Context(), sp.ID, r.PathValue("collection"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.store.ArchiveCollection(r.Context(), c.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "collection.deleted", sp.ID, u.ID, map[string]any{"id": c.ID, "slug": c.Slug})
	w.WriteHeader(http.StatusNoContent)
}

// Collection items ----------------------------------------------------------

func (s *Server) handleListCollectionItems(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceFor(w, r, r.PathValue("slug"), false)
	if !ok {
		return
	}
	c, err := s.store.CollectionBySlug(r.Context(), sp.ID, r.PathValue("collection"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	offset := 0
	if raw := r.URL.Query().Get("offset"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			offset = n
		}
	}
	items, total, err := s.store.ListCollectionItems(r.Context(), c.ID, limit, offset)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "limit": limit, "offset": offset})
}

func (s *Server) handleAddCollectionItem(w http.ResponseWriter, r *http.Request) {
	sp, u, ok := s.spaceFor(w, r, r.PathValue("slug"), true)
	if !ok {
		return
	}
	if !s.requireScope(w, r, "collections:write") {
		return
	}
	c, err := s.store.CollectionBySlug(r.Context(), sp.ID, r.PathValue("collection"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in struct {
		Item   json.RawMessage `json:"item"`
		PostID *string         `json:"post_id"`
	}
	if err := decodeJSON(w, r, &in, 256<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	var postID *string
	if in.PostID != nil && strings.TrimSpace(*in.PostID) != "" {
		post, err := s.store.GetPost(r.Context(), strings.TrimSpace(*in.PostID), u.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if post.Space.ID != sp.ID {
			writeError(w, r, http.StatusBadRequest, "validation_failed", "Source post is in another Space.")
			return
		}
		postID = &post.ID
	}
	item, err := s.store.AddCollectionItem(r.Context(), c.ID, u.ID, in.Item, postID, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "collection.item.created", sp.ID, u.ID, item)
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleUpdateCollectionItem(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "collections:write") {
		return
	}
	item, ok := s.collectionItemFor(w, r, r.PathValue("id"), true)
	if !ok {
		return
	}
	var in struct {
		Item json.RawMessage `json:"item"`
	}
	if err := decodeJSON(w, r, &in, 256<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	updated, err := s.store.UpdateCollectionItem(r.Context(), item.ID, in.Item)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "collection.item.updated", item.SpaceID, u.ID, updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteCollectionItem(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "collections:write") {
		return
	}
	item, ok := s.collectionItemFor(w, r, r.PathValue("id"), true)
	if !ok {
		return
	}
	if err := s.store.DeleteCollectionItem(r.Context(), item.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "collection.item.deleted", item.SpaceID, u.ID,
		map[string]any{"id": item.ID, "collection_id": item.CollectionID})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleQueryCollection(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceFor(w, r, r.PathValue("slug"), false)
	if !ok {
		return
	}
	c, err := s.store.CollectionBySlug(r.Context(), sp.ID, r.PathValue("collection"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in struct {
		Filter    map[string]any              `json:"filter"`
		Sort      json.RawMessage             `json:"sort"`
		Limit     int                         `json:"limit"`
		Offset    int                         `json:"offset"`
		Aggregate []store.CollectionAggregate `json:"aggregate"`
	}
	if err := decodeJSON(w, r, &in, 256<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	sorts, err := store.ParseCollectionSort(in.Sort)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	result, err := s.store.QueryCollection(r.Context(), c.ID, store.CollectionQuery{
		Filter: in.Filter, Sort: sorts, Limit: in.Limit, Offset: in.Offset, Aggregate: in.Aggregate,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// collectionItemFor loads an item and enforces creator/Space-admin edit rights.
func (s *Server) collectionItemFor(w http.ResponseWriter, r *http.Request, itemID string, write bool) (*store.CollectionItem, bool) {
	u := s.currentUser(r)
	if u == nil {
		return nil, false
	}
	item, err := s.store.CollectionItemByID(r.Context(), itemID)
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	if !write {
		return item, true
	}
	sp, err := s.store.SpaceByID(r.Context(), item.SpaceID)
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	if sp.ArchivedAt != nil && !u.IsInstanceAdmin {
		writeError(w, r, http.StatusForbidden, "forbidden", "This Space is archived.")
		return nil, false
	}
	if u.IsInstanceAdmin || item.CreatedBy.ID == u.ID {
		return item, true
	}
	role, err := s.store.MemberRole(r.Context(), item.SpaceID, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	if role != "admin" {
		writeError(w, r, http.StatusForbidden, "forbidden", "Only the item creator or a Space admin can change this item.")
		return nil, false
	}
	return item, true
}
