package server

import (
	"net/http"

	mailpkg "github.com/worotyns/relay/internal/mail"
	"github.com/worotyns/relay/internal/store"
)

func (s *Server) handleApproveMailDraft(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if u.UserType != "human" || u.IsEmailGuest {
		writeError(w, r, http.StatusForbidden, "forbidden", "Only Relay users can approve email drafts.")
		return
	}
	if !s.requireScope(w, r, "mail:send") {
		return
	}
	if s.mail == nil || !s.mail.ManualEnabled() {
		writeError(w, r, http.StatusForbidden, "forbidden", "Manual email is disabled on this instance.")
		return
	}
	card, err := s.store.GetMailCard(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !card.Draft {
		writeError(w, r, http.StatusConflict, "conflict", "This email is not a draft.")
		return
	}
	postID, err := s.mailDraftPostID(r, card, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	post, err := s.store.GetPost(r.Context(), postID, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sp, _, ok := s.spaceFor(w, r, post.Space.Slug, true)
	if !ok {
		return
	}
	bcc, err := s.store.MailCardBcc(r.Context(), card.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.mail.SendManual(r.Context(), mailpkg.ManualMessage{
		User: u, Space: sp, PostID: card.PostID, CommentID: card.CommentID, CardID: card.ID,
		To: card.To, Cc: card.Cc, Bcc: bcc, Subject: card.Subject, Body: card.BodyMD,
	}); err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "mail.updated", sp.ID, u.ID, map[string]any{
		"card_id": card.ID, "status": "queued",
	})
	updated, _ := s.store.GetMailCard(r.Context(), card.ID)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDiscardMailDraft(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if u.UserType != "human" || u.IsEmailGuest {
		writeError(w, r, http.StatusForbidden, "forbidden", "Only Relay users can discard email drafts.")
		return
	}
	if !s.requireScope(w, r, "mail:send") {
		return
	}
	card, err := s.store.GetMailCard(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !card.Draft {
		writeError(w, r, http.StatusConflict, "conflict", "This email is not a draft.")
		return
	}
	postID, err := s.mailDraftPostID(r, card, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	post, err := s.store.GetPost(r.Context(), postID, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sp, _, ok := s.spaceFor(w, r, post.Space.Slug, true)
	if !ok {
		return
	}
	if err := s.store.DeleteMailCard(r.Context(), card.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	if card.CommentID != nil {
		_ = s.store.DeleteComment(r.Context(), *card.CommentID, u.ID, u.IsInstanceAdmin)
	} else if card.PostID != nil {
		_ = s.store.DeletePost(r.Context(), *card.PostID, u.ID, u.IsInstanceAdmin)
	}
	_, _ = s.events.Emit(r.Context(), "mail.updated", sp.ID, u.ID, map[string]any{
		"card_id": card.ID, "status": "discarded",
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) mailDraftPostID(r *http.Request, card *store.EmailCard, userID string) (string, error) {
	if card.PostID != nil {
		return *card.PostID, nil
	}
	if card.CommentID != nil {
		comment, err := s.store.GetComment(r.Context(), *card.CommentID, userID)
		if err != nil {
			return "", err
		}
		return comment.PostID, nil
	}
	return "", store.ErrNotFound
}
