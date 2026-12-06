package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/worotyns/relay/internal/store"
)

func (s *Server) handleAllPosts(w http.ResponseWriter, r *http.Request) {
	s.listPosts(w, r, nil)
}

func (s *Server) handleListPosts(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceFor(w, r, r.PathValue("slug"), false)
	if !ok {
		return
	}
	s.listPosts(w, r, &sp.ID)
}

func (s *Server) listPosts(w http.ResponseWriter, r *http.Request, spaceID *string) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	limit := 30
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 100 {
			limit = n
		}
	}
	cursor, err := store.DecodeCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Invalid cursor.")
		return
	}
	archived := r.URL.Query().Get("archived") == "1" || strings.EqualFold(r.URL.Query().Get("archived"), "true")
	posts, next, err := s.store.ListPosts(r.Context(), u.ID, spaceID, r.URL.Query().Get("tag"), limit, cursor, archived)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	resp := map[string]any{"items": posts, "next_cursor": nil}
	if next != nil {
		resp["next_cursor"] = next.Encode()
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCreatePost(w http.ResponseWriter, r *http.Request) {
	sp, u, ok := s.spaceFor(w, r, r.PathValue("slug"), true)
	if !ok {
		return
	}
	if !s.requireScope(w, r, "posts:write") {
		return
	}
	var in struct {
		Content       string   `json:"content"`
		AttachmentIDs []string `json:"attachment_ids"`
		TagSlugs      []string `json:"tag_slugs"`
	}
	if err := decodeJSON(w, r, &in, 512<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	idemKey := r.Header.Get("Idempotency-Key")
	if idemKey != "" {
		if saved, err := s.store.GetIdempotent(r.Context(), idemKey, u.ID, r.Method, r.URL.Path); err == nil {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(saved.Status)
			_, _ = w.Write([]byte(saved.Body))
			return
		}
	}
	post, err := s.store.CreatePost(r.Context(), store.CreatePostInput{
		SpaceID:        sp.ID,
		AuthorID:       u.ID,
		Content:        in.Content,
		AttachmentIDs:  in.AttachmentIDs,
		TagSlugs:       in.TagSlugs,
		IdempotencyKey: idemKey,
		MaxAgentDepth:  s.cfg.Agents.MaxAgentDepth,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "post.created", sp.ID, u.ID, post)
	s.notifyMentions(r.Context(), u.ID, post.Mentions, sp, post.ID)
	if s.mail != nil {
		s.mail.NotifyPost(r.Context(), u, post, sp)
	}
	body, _ := json.Marshal(post)
	if idemKey != "" {
		_ = s.store.SaveIdempotent(r.Context(), idemKey, u.ID, r.Method, r.URL.Path, http.StatusCreated, string(body))
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write(body)
}

func (s *Server) handlePinnedPosts(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceFor(w, r, r.PathValue("slug"), false)
	if !ok {
		return
	}
	posts, err := s.store.ListPinnedPosts(r.Context(), sp.ID, "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": posts})
}

func (s *Server) handleArchivePost(w http.ResponseWriter, r *http.Request) {
	s.archivePost(w, r, true)
}

func (s *Server) handleUnarchivePost(w http.ResponseWriter, r *http.Request) {
	s.archivePost(w, r, false)
}

func (s *Server) archivePost(w http.ResponseWriter, r *http.Request, archived bool) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "posts:write") {
		return
	}
	post, err := s.store.GetPost(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sp, ok := s.canModifyPost(w, r, post, u)
	if !ok {
		return
	}
	updated, err := s.store.SetPostArchived(r.Context(), post.ID, u.ID, archived)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "post.updated", sp.ID, u.ID, updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handlePinPost(w http.ResponseWriter, r *http.Request) {
	s.pinPost(w, r, true)
}

func (s *Server) handleUnpinPost(w http.ResponseWriter, r *http.Request) {
	s.pinPost(w, r, false)
}

func (s *Server) pinPost(w http.ResponseWriter, r *http.Request, pinned bool) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	post, err := s.store.GetPost(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, _, ok := s.spaceAdmin(w, r, post.Space.Slug); !ok {
		return
	}
	updated, err := s.store.SetPostPinned(r.Context(), post.ID, u.ID, pinned)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "post.updated", post.Space.ID, u.ID, updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleWatchPost(w http.ResponseWriter, r *http.Request) {
	s.watchPost(w, r, true)
}

func (s *Server) handleUnwatchPost(w http.ResponseWriter, r *http.Request) {
	s.watchPost(w, r, false)
}

func (s *Server) watchPost(w http.ResponseWriter, r *http.Request, watch bool) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	post, err := s.store.GetPost(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, _, ok := s.spaceFor(w, r, post.Space.Slug, false); !ok {
		return
	}
	if watch {
		err = s.store.WatchPost(r.Context(), post.ID, u.ID)
	} else {
		err = s.store.UnwatchPost(r.Context(), post.ID, u.ID)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"watching": watch})
}

func (s *Server) canModifyPost(w http.ResponseWriter, r *http.Request, post *store.Post, user *store.User) (*store.Space, bool) {
	sp, _, ok := s.spaceFor(w, r, post.Space.Slug, false)
	if !ok {
		return nil, false
	}
	if !user.IsInstanceAdmin && sp.Role != "admin" && post.Author.ID != user.ID {
		writeError(w, r, http.StatusForbidden, "forbidden", "You cannot modify this post.")
		return nil, false
	}
	return sp, true
}

func (s *Server) handleAttachPostMedia(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "posts:write") {
		return
	}
	post, err := s.store.GetPost(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sp, ok := s.canModifyPost(w, r, post, u)
	if !ok {
		return
	}
	var in struct {
		AttachmentIDs []string `json:"attachment_ids"`
	}
	if err := decodeJSON(w, r, &in, 64<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	updated, err := s.store.AttachToPost(r.Context(), post.ID, u.ID, in.AttachmentIDs)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "post.updated", sp.ID, u.ID, updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDetachPostMedia(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "posts:write") {
		return
	}
	post, err := s.store.GetPost(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sp, ok := s.canModifyPost(w, r, post, u)
	if !ok {
		return
	}
	att, err := s.store.GetAttachment(r.Context(), r.PathValue("attachment_id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if att.PostID == nil || *att.PostID != post.ID {
		writeError(w, r, http.StatusNotFound, "not_found", "Attachment is not part of this post.")
		return
	}
	if err := s.media.Delete(r.Context(), att.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	if updated, err := s.store.GetPost(r.Context(), post.ID, u.ID); err == nil {
		_, _ = s.events.Emit(r.Context(), "post.updated", sp.ID, u.ID, updated)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCreateSecret(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	post, err := s.store.GetPost(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, ok := s.vaultAccess(w, r, post.Space.ID, true); !ok {
		return
	}
	var in struct {
		EncryptedPayload string   `json:"encrypted_payload"`
		Recipients       []string `json:"recipients"`
	}
	if err := decodeJSON(w, r, &in, 9<<20); err != nil {
		s.fail(w, r, err)
		return
	}
	secret, err := s.store.CreatePostSecret(r.Context(), post.ID, u.ID, in.EncryptedPayload, in.Recipients)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if updated, err := s.store.GetPost(r.Context(), post.ID, u.ID); err == nil {
		_, _ = s.events.Emit(r.Context(), "post.updated", post.Space.ID, u.ID, updated)
	}
	writeJSON(w, http.StatusCreated, secret)
}

func (s *Server) handleGetSecret(w http.ResponseWriter, r *http.Request) {
	secret, err := s.store.GetPostSecret(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	post, err := s.store.GetPost(r.Context(), secret.PostID, "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, ok := s.vaultAccess(w, r, post.Space.ID, false); !ok {
		return
	}
	writeJSON(w, http.StatusOK, secret)
}

func (s *Server) handleDeleteSecret(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	secret, err := s.store.GetPostSecret(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	post, err := s.store.GetPost(r.Context(), secret.PostID, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sp, _, ok := s.spaceFor(w, r, post.Space.Slug, false)
	if !ok {
		return
	}
	canManage := u.IsInstanceAdmin || sp.Role == "admin" || secret.CreatedBy.ID == u.ID || post.Author.ID == u.ID
	if !canManage {
		writeError(w, r, http.StatusForbidden, "forbidden", "You cannot delete this secret.")
		return
	}
	if err := s.store.DeletePostSecret(r.Context(), secret.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	if updated, err := s.store.GetPost(r.Context(), post.ID, u.ID); err == nil {
		_, _ = s.events.Emit(r.Context(), "post.updated", post.Space.ID, u.ID, updated)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleToggleTask(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "posts:write") {
		return
	}
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || index < 0 || index > 500 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Invalid task index.")
		return
	}
	post, err := s.store.GetPost(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sp, _, ok := s.spaceFor(w, r, post.Space.Slug, false)
	if !ok {
		return
	}
	isAdmin := u.IsInstanceAdmin || sp.Role == "admin"
	updated, err := s.store.TogglePostTask(r.Context(), post.ID, u.ID, isAdmin, index)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "post.updated", post.Space.ID, u.ID, updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleToggleCommentTask(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "comments:write") {
		return
	}
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || index < 0 || index > 500 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Invalid task index.")
		return
	}
	comment, err := s.store.GetComment(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	post, err := s.store.GetPost(r.Context(), comment.PostID, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sp, _, ok := s.spaceFor(w, r, post.Space.Slug, false)
	if !ok {
		return
	}
	isAdmin := u.IsInstanceAdmin || sp.Role == "admin"
	updated, err := s.store.ToggleCommentTask(r.Context(), comment.ID, u.ID, isAdmin, index)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "comment.updated", sp.ID, u.ID, updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleGetPost(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	includeArchived := r.URL.Query().Get("archived") == "1"
	if includeArchived {
		post, err := s.store.GetPost(r.Context(), r.PathValue("id"), u.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		sp, _, ok := s.spaceFor(w, r, post.Space.Slug, false)
		if !ok {
			return
		}
		if !u.IsInstanceAdmin && sp.Role != "admin" {
			includeArchived = false
		}
	}
	thread, err := s.store.GetThreadArchived(r.Context(), r.PathValue("id"), u.ID, includeArchived)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, thread)
}

func (s *Server) handleUpdatePost(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "posts:write") {
		return
	}
	var in struct {
		Content string `json:"content"`
	}
	if err := decodeJSON(w, r, &in, 64<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	post, err := s.store.GetPost(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	updated, err := s.store.UpdatePost(r.Context(), post.ID, u.ID, in.Content, u.IsInstanceAdmin)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "post.updated", post.Space.ID, u.ID, updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeletePost(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "posts:write") {
		return
	}
	post, err := s.store.GetPost(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.store.DeletePost(r.Context(), post.ID, u.ID, u.IsInstanceAdmin); err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "post.deleted", post.Space.ID, u.ID, map[string]string{"post_id": post.ID})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListComments(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	comments, err := s.store.ListComments(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": comments})
}

func (s *Server) handleCreateComment(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "comments:write") {
		return
	}
	post, err := s.store.GetPost(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sp, _, ok := s.spaceFor(w, r, post.Space.Slug, true)
	if !ok {
		return
	}
	var in struct {
		Content       string   `json:"content"`
		ParentID      *string  `json:"parent_id"`
		AttachmentIDs []string `json:"attachment_ids"`
	}
	if err := decodeJSON(w, r, &in, 256<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	comment, err := s.store.CreateComment(r.Context(), store.CreateCommentInput{
		PostID:        post.ID,
		AuthorID:      u.ID,
		ParentID:      in.ParentID,
		Content:       in.Content,
		AttachmentIDs: in.AttachmentIDs,
		MaxAgentDepth: s.cfg.Agents.MaxAgentDepth,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "comment.created", sp.ID, u.ID, map[string]any{
		"post_id": post.ID,
		"comment": comment,
	})
	s.notifyMentions(r.Context(), u.ID, comment.Mentions, sp, post.ID)
	if s.mail != nil {
		s.mail.NotifyComment(r.Context(), u, comment, post, sp)
	}
	if post.Author.ID != u.ID && post.Author.UserType == "human" && s.push != nil {
		go s.push.Send(context.Background(), post.Author.ID, "New reply",
			"Someone replied to your post in #"+sp.Slug, "/s/"+sp.Slug+"/p/"+post.ID) //nolint:contextcheck
	}
	if s.push != nil {
		if watchers, werr := s.store.PostWatcherIDs(r.Context(), post.ID); werr == nil {
			for _, uid := range watchers {
				if uid == u.ID || uid == post.Author.ID {
					continue
				}
				go s.push.Send(context.Background(), uid, "Watched thread",
					"New reply in #"+sp.Slug, "/s/"+sp.Slug+"/p/"+post.ID) //nolint:contextcheck
			}
		}
	}
	writeJSON(w, http.StatusCreated, comment)
}

func (s *Server) handleUpdateComment(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "comments:write") {
		return
	}
	var in struct {
		Content string `json:"content"`
	}
	if err := decodeJSON(w, r, &in, 64<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	comment, err := s.store.GetComment(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	updated, err := s.store.UpdateComment(r.Context(), comment.ID, u.ID, in.Content, u.IsInstanceAdmin)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "comment.updated", "", u.ID, updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleArchiveComment(w http.ResponseWriter, r *http.Request) {
	s.archiveComment(w, r, true)
}

func (s *Server) handleUnarchiveComment(w http.ResponseWriter, r *http.Request) {
	s.archiveComment(w, r, false)
}

func (s *Server) archiveComment(w http.ResponseWriter, r *http.Request, archived bool) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "comments:write") {
		return
	}
	comment, err := s.store.GetComment(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	post, err := s.store.GetPost(r.Context(), comment.PostID, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sp, _, ok := s.spaceFor(w, r, post.Space.Slug, false)
	if !ok {
		return
	}
	isAdmin := u.IsInstanceAdmin || sp.Role == "admin"
	updated, err := s.store.SetCommentArchived(r.Context(), comment.ID, u.ID, isAdmin, archived)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "comment.updated", sp.ID, u.ID, updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteComment(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "comments:write") {
		return
	}
	comment, err := s.store.GetComment(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.store.DeleteComment(r.Context(), comment.ID, u.ID, u.IsInstanceAdmin); err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "comment.deleted", "", u.ID, map[string]string{
		"comment_id": comment.ID, "post_id": comment.PostID,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePostReaction(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	post, err := s.store.GetPost(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sp, _, ok := s.spaceFor(w, r, post.Space.Slug, true)
	if !ok {
		return
	}
	var in struct {
		Emoji string `json:"emoji"`
	}
	if err := decodeJSON(w, r, &in, 8<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	if !reactionAllowed(sp, in.Emoji) {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "This reaction is not enabled in this Space.")
		return
	}
	reaction, err := s.store.AddPostReaction(r.Context(), post.ID, u.ID, in.Emoji)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "reaction.updated", post.Space.ID, u.ID, map[string]any{
		"post_id": post.ID, "emoji": reaction.Emoji, "count": reaction.Count, "reacted": reaction.Reacted,
	})
	writeJSON(w, http.StatusOK, reaction)
}

func (s *Server) handleCommentReaction(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	comment, err := s.store.GetComment(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	post, err := s.store.GetPost(r.Context(), comment.PostID, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sp, _, ok := s.spaceFor(w, r, post.Space.Slug, true)
	if !ok {
		return
	}
	var in struct {
		Emoji string `json:"emoji"`
	}
	if err := decodeJSON(w, r, &in, 8<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	if !reactionAllowed(sp, in.Emoji) {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "This reaction is not enabled in this Space.")
		return
	}
	reaction, err := s.store.AddCommentReaction(r.Context(), comment.ID, u.ID, in.Emoji)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "reaction.updated", post.Space.ID, u.ID, map[string]any{
		"comment_id": comment.ID, "emoji": reaction.Emoji, "count": reaction.Count, "reacted": reaction.Reacted,
	})
	writeJSON(w, http.StatusOK, reaction)
}

func (s *Server) handleDeleteReaction(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if err := s.store.DeleteReaction(r.Context(), r.PathValue("reaction_id"), u.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "reaction.updated", "", u.ID, map[string]string{
		"reaction_id": r.PathValue("reaction_id"),
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) notifyMentions(ctx context.Context, actorID string, mentioned []store.MentionRef, sp *store.Space, postID string) {
	for _, m := range mentioned {
		if m.UserID == actorID {
			continue
		}
		_, _ = s.events.Emit(ctx, "mention.created", sp.ID, actorID, map[string]any{
			"user_id": m.UserID, "username": m.Username, "post_id": postID, "space_slug": sp.Slug,
		})
		if s.push != nil {
			u, err := s.store.UserByID(ctx, m.UserID)
			if err != nil || u.UserType != "human" {
				continue
			}
			go s.push.Send(context.Background(), m.UserID, "You were mentioned",
				"@"+u.Username+" in #"+sp.Slug, "/s/"+sp.Slug+"/p/"+postID)
		}
	}
}

func reactionAllowed(sp *store.Space, emoji string) bool {
	emoji = strings.TrimSpace(emoji)
	if emoji == "" {
		return false
	}
	if len(sp.ReactionEmojis) == 0 {
		return true
	}
	for _, allowed := range sp.ReactionEmojis {
		if allowed == emoji {
			return true
		}
	}
	return false
}
