package server

import (
	"net/http"
	"net/mail"
	"strings"

	mailpkg "github.com/worotyns/relay/internal/mail"
	"github.com/worotyns/relay/internal/store"
)

func (s *Server) handleSendMail(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "mail:send") {
		return
	}
	var in struct {
		SpaceSlug string   `json:"space_slug"`
		PostID    string   `json:"post_id"`
		To        []string `json:"to"`
		Cc        []string `json:"cc"`
		Bcc       []string `json:"bcc"`
		Subject   string   `json:"subject"`
		Body      string   `json:"body"`
	}
	if err := decodeJSON(w, r, &in, 512<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	sp, _, ok := s.spaceFor(w, r, in.SpaceSlug, true)
	if !ok {
		return
	}
	if s.mail == nil {
		writeError(w, r, http.StatusServiceUnavailable, "mail_disabled", "Email is not configured.")
		return
	}
	if !s.mail.ManualEnabled() {
		writeError(w, r, http.StatusForbidden, "forbidden", "Manual email is disabled on this instance.")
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
	if err := validateMailRecipients(in.Bcc, false); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation_failed", err.Error())
		return
	}
	if strings.TrimSpace(in.Subject) == "" || len(in.Subject) > 200 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Subject must be 1-200 characters.")
		return
	}
	if strings.TrimSpace(in.Body) == "" || len(in.Body) > 30000 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Body must be 1-30000 characters.")
		return
	}

	card := mailCard(in.To, in.Cc, in.Bcc, in.Subject, in.Body, "queued")
	var postID, commentID *string
	if in.PostID != "" {
		post, err := s.store.GetPost(r.Context(), in.PostID, u.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if post.Space.ID != sp.ID {
			writeError(w, r, http.StatusBadRequest, "validation_failed", "Post is in another Space.")
			return
		}
		comment, err := s.store.CreateComment(r.Context(), store.CreateCommentInput{
			PostID: post.ID, AuthorID: u.ID, Content: card, MaxAgentDepth: s.cfg.Agents.MaxAgentDepth,
		})
		if err != nil {
			s.fail(w, r, err)
			return
		}
		commentID = &comment.ID
		postID = &post.ID
		_, _ = s.events.Emit(r.Context(), "comment.created", sp.ID, u.ID, map[string]any{
			"post_id": post.ID, "comment": comment,
		})
	} else {
		post, err := s.store.CreatePost(r.Context(), store.CreatePostInput{
			SpaceID: sp.ID, AuthorID: u.ID, Content: card, MaxAgentDepth: s.cfg.Agents.MaxAgentDepth,
		})
		if err != nil {
			s.fail(w, r, err)
			return
		}
		postID = &post.ID
		_, _ = s.events.Emit(r.Context(), "post.created", sp.ID, u.ID, post)
	}

	ids, err := s.mail.SendManual(r.Context(), mailpkg.ManualMessage{
		User: u, Space: sp, PostID: postID, CommentID: commentID,
		To: in.To, Cc: in.Cc, Bcc: in.Bcc, Subject: in.Subject, Body: in.Body,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"post_id": postID, "comment_id": commentID, "message_ids": ids, "status": "queued",
	})
}

func validateMailRecipients(items []string, required bool) error {
	count := 0
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, err := mail.ParseAddress(item); err != nil {
			return err
		}
		count++
	}
	if required && count == 0 {
		return errMailRecipientRequired
	}
	if count > 20 {
		return errMailTooManyRecipients
	}
	return nil
}

var (
	errMailRecipientRequired = &mailValidationError{"at least one recipient is required"}
	errMailTooManyRecipients = &mailValidationError{"at most 20 recipients"}
)

type mailValidationError struct{ msg string }

func (e *mailValidationError) Error() string { return e.msg }

func mailCard(to, cc, bcc []string, subject, body, status string) string {
	line := func(label, value string) string {
		if value == "" {
			return ""
		}
		return "| " + label + " | " + tableCell(value) + " |\n"
	}
	var b strings.Builder
	b.WriteString("**Email " + status + "**\n\n")
	b.WriteString("| field | value |\n| --- | --- |\n")
	b.WriteString(line("To", strings.Join(to, ", ")))
	b.WriteString(line("Cc", strings.Join(cc, ", ")))
	if len(bcc) > 0 {
		b.WriteString(line("Bcc", "hidden"))
	}
	b.WriteString(line("Subject", subject))
	b.WriteString(line("Status", status))
	b.WriteString("\n---\n\n")
	b.WriteString(body)
	return b.String()
}

func tableCell(value string) string {
	value = strings.ReplaceAll(value, "|", "\\|")
	value = strings.ReplaceAll(value, "\r", "")
	value = strings.ReplaceAll(value, "\n", "<br>")
	return value
}
