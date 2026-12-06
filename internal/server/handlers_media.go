package server

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/worotyns/relay/internal/media"
	"github.com/worotyns/relay/internal/store"
)

func (s *Server) handleUpdateMe(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	var in struct {
		DisplayName string `json:"display_name"`
		Username    string `json:"username"`
	}
	if err := decodeJSON(w, r, &in, 16<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	username := strings.ToLower(strings.TrimSpace(in.Username))
	displayName := strings.TrimSpace(in.DisplayName)
	if username != "" && !validUsername(username) {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Username must be 2-32 characters: a-z, 0-9, _ or -.")
		return
	}
	if len(displayName) > 80 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Display name is too long.")
		return
	}
	updated, err := s.store.UpdateProfile(r.Context(), u.ID, username, displayName, false, nil)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeError(w, r, http.StatusConflict, "conflict", "That username is taken.")
			return
		}
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleUploadAvatar(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	file, hdr, cleanup, err := s.openMultipartFile(w, r, "file")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer cleanup()
	if hdr.Size > s.cfg.Media.MaxBytes {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Avatar is too large.")
		return
	}
	updated, err := s.media.SetAvatar(r.Context(), u, hdr.Filename, file, hdr.Size)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAvatar(w http.ResponseWriter, r *http.Request) {
	if s.requireUser(w, r) == nil {
		return
	}
	u, err := s.store.UserByUsername(r.Context(), r.PathValue("username"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if u.AvatarPath == nil || *u.AvatarPath == "" {
		writeError(w, r, http.StatusNotFound, "not_found", "No avatar.")
		return
	}
	rc, err := s.objects.Get(r.Context(), *u.AvatarPath)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "No avatar.")
		return
	}
	defer rc.Close()
	ct := mime.TypeByExtension(filepath.Ext(*u.AvatarPath))
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = io.Copy(w, rc)
}

func (s *Server) handleUploadMedia(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "media:write") {
		return
	}
	file, hdr, cleanup, err := s.openMultipartFile(w, r, "file")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer cleanup()
	att, err := s.media.Upload(r.Context(), u.ID, hdr.Filename, hdr.Header.Get("Content-Type"), file, hdr.Size)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, att)
}

func (s *Server) handleGetMedia(w http.ResponseWriter, r *http.Request) {
	if s.requireUser(w, r) == nil {
		return
	}
	rc, att, err := s.media.Open(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer rc.Close()
	if att.VaultNoteID != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	disposition := "attachment"
	if strings.HasPrefix(att.MimeType, "image/") {
		disposition = "inline"
	}
	w.Header().Set("Content-Type", media.ContentType(att))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", att.SizeBytes))
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition,
		map[string]string{"filename": att.Filename}))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = io.Copy(w, rc)
}

func (s *Server) handleDeleteMedia(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	att, err := s.store.GetAttachment(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if att.UploadedBy != u.ID && !u.IsInstanceAdmin {
		writeError(w, r, http.StatusForbidden, "forbidden", "You cannot delete this file.")
		return
	}
	if err := s.media.Delete(r.Context(), att.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) openMultipartFile(w http.ResponseWriter, r *http.Request, field string) (multipart.File, *multipart.FileHeader, func(), error) {
	limit := s.cfg.Media.MaxBytes + (1 << 20)
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		return nil, nil, nil, fmt.Errorf("%w: could not read upload", store.ErrInvalid)
	}
	file, hdr, err := r.FormFile(field)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%w: missing %s field", store.ErrInvalid, field)
	}
	if hdr.Size == 0 {
		if size, err := file.Seek(0, io.SeekEnd); err == nil {
			hdr.Size = size
			_, _ = file.Seek(0, io.SeekStart)
		}
	}
	return file, hdr, func() { _ = file.Close() }, nil
}
