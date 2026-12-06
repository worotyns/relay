package server

import (
	"net/http"
	"strings"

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
		User: u, Space: sp, PostID: &post.ID, CommentID: card.CommentID, CardID: card.ID,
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

func (s *Server) handleUpdateMailDraft(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if u.UserType != "human" || u.IsEmailGuest {
		writeError(w, r, http.StatusForbidden, "forbidden", "Only Relay users can edit email drafts.")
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
	if _, _, ok := s.spaceFor(w, r, post.Space.Slug, true); !ok {
		return
	}
	var in struct {
		To      []string  `json:"to"`
		Cc      []string  `json:"cc"`
		Bcc     *[]string `json:"bcc"`
		Subject string    `json:"subject"`
		Body    string    `json:"body"`
	}
	if err := decodeJSON(w, r, &in, 512<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := validateMailRecipients(in.To, true); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation_failed", err.Error())
		return
	}
	if err := validateMailRecipients(in.Cc, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation_failed", err.Error())
		return
	}
	if in.Bcc != nil {
		if err := validateMailRecipients(*in.Bcc, false); err != nil {
			writeError(w, r, http.StatusBadRequest, "validation_failed", err.Error())
			return
		}
	}
	if strings.TrimSpace(in.Subject) == "" || len(in.Subject) > 200 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Subject must be 1-200 characters.")
		return
	}
	if strings.TrimSpace(in.Body) == "" || len(in.Body) > 30000 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Body must be 1-30000 characters.")
		return
	}
	if card.CommentID != nil {
		if _, err := s.store.UpdateComment(r.Context(), *card.CommentID, u.ID, in.Body, true); err != nil {
			s.fail(w, r, err)
			return
		}
	} else if card.PostID != nil {
		if _, err := s.store.UpdatePost(r.Context(), *card.PostID, u.ID, in.Body, true); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	var bcc []string
	if in.Bcc != nil {
		bcc = *in.Bcc
	}
	updated, err := s.store.UpdateMailDraftCard(r.Context(), card.ID, in.To, in.Cc, bcc, strings.TrimSpace(in.Subject), in.Body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "mail.updated", post.Space.ID, u.ID, map[string]any{
		"card_id": card.ID, "status": "draft",
	})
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
		if err := s.store.DeleteDraftComment(r.Context(), *card.CommentID); err != nil {
			// Fall back to a tombstone only when someone already replied.
			_ = s.store.DeleteComment(r.Context(), *card.CommentID, u.ID, u.IsInstanceAdmin)
		}
	} else if card.PostID != nil {
		if err := s.store.DeleteDraftPost(r.Context(), *card.PostID); err != nil {
			_ = s.store.DeletePost(r.Context(), *card.PostID, u.ID, u.IsInstanceAdmin)
		}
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
