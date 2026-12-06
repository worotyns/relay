package server

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/worotyns/relay/internal/store"
)

func (s *Server) vaultAccess(w http.ResponseWriter, r *http.Request, spaceID string, write bool) (*store.User, bool) {
	u := s.requireUser(w, r)
	if u == nil {
		return nil, false
	}
	if !s.requireScope(w, r, "vault:metadata") {
		return nil, false
	}
	if u.IsInstanceAdmin {
		return u, true
	}
	role, err := s.store.MemberRole(r.Context(), spaceID, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	if role != "admin" && role != "member" {
		writeError(w, r, http.StatusForbidden, "forbidden", "Vault is available to Space members.")
		return nil, false
	}
	return u, true
}

func (s *Server) handleListVaultNotes(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceFor(w, r, r.PathValue("slug"), false)
	if !ok {
		return
	}
	if _, ok := s.vaultAccess(w, r, sp.ID, false); !ok {
		return
	}
	notes, err := s.store.ListVaultNotes(r.Context(), sp.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": notes, "encryption": "openpgp-v1"})
}

func (s *Server) handleCreateVaultNote(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceFor(w, r, r.PathValue("slug"), false)
	if !ok {
		return
	}
	u, ok := s.vaultAccess(w, r, sp.ID, true)
	if !ok {
		return
	}
	var in vaultNoteInput
	if err := decodeJSON(w, r, &in, 9<<20); err != nil {
		s.fail(w, r, err)
		return
	}
	note, err := s.store.CreateVaultNote(r.Context(), sp.ID, u.ID, in.EncryptedPayload,
		in.Recipients, metadataString(in.Metadata))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "vault.updated", sp.ID, u.ID, map[string]any{
		"note_id": note.ID, "revision": note.CurrentRevision,
	})
	writeJSON(w, http.StatusCreated, note)
}

func (s *Server) handleGetVaultNote(w http.ResponseWriter, r *http.Request) {
	note, err := s.store.GetVaultNote(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, ok := s.vaultAccess(w, r, note.Space.ID, false); !ok {
		return
	}
	attachments, err := s.store.ListVaultAttachments(r.Context(), note.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"note": note, "attachments": attachments})
}

func (s *Server) handleUpdateVaultNote(w http.ResponseWriter, r *http.Request) {
	note, err := s.store.GetVaultNote(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	u, ok := s.vaultAccess(w, r, note.Space.ID, true)
	if !ok {
		return
	}
	var in vaultNoteInput
	if err := decodeJSON(w, r, &in, 9<<20); err != nil {
		s.fail(w, r, err)
		return
	}
	if in.BaseRevision <= 0 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "base_revision is required.")
		return
	}
	updated, err := s.store.UpdateVaultNote(r.Context(), note.ID, u.ID, in.EncryptedPayload,
		in.Recipients, in.BaseRevision, metadataString(in.Metadata))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "vault.updated", note.Space.ID, u.ID, map[string]any{
		"note_id": updated.ID, "revision": updated.CurrentRevision,
	})
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteVaultNote(w http.ResponseWriter, r *http.Request) {
	note, err := s.store.GetVaultNote(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	u, ok := s.vaultAccess(w, r, note.Space.ID, true)
	if !ok {
		return
	}
	if err := s.store.DeleteVaultNote(r.Context(), note.ID, u.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.events.Emit(r.Context(), "vault.updated", note.Space.ID, u.ID, map[string]any{
		"note_id": note.ID, "revision": note.CurrentRevision + 1,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleVaultRecipients(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceFor(w, r, r.PathValue("slug"), false)
	if !ok {
		return
	}
	if _, ok := s.vaultAccess(w, r, sp.ID, false); !ok {
		return
	}
	keys, err := s.store.ActiveKeysForSpace(r.Context(), sp.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": keys})
}

func (s *Server) handleVaultAudit(w http.ResponseWriter, r *http.Request) {
	sp, _, ok := s.spaceFor(w, r, r.PathValue("slug"), false)
	if !ok {
		return
	}
	if _, ok := s.vaultAccess(w, r, sp.ID, false); !ok {
		return
	}
	events, err := s.store.ListVaultAudit(r.Context(), sp.ID, 50)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": events})
}

func (s *Server) handleUploadVaultAttachment(w http.ResponseWriter, r *http.Request) {
	note, err := s.store.GetVaultNote(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	u, ok := s.vaultAccess(w, r, note.Space.ID, true)
	if !ok {
		return
	}
	file, hdr, cleanup, err := s.openMultipartFile(w, r, "file")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer cleanup()
	name := strings.TrimSpace(r.FormValue("filename"))
	if name == "" {
		name = hdr.Filename
	}
	if len(name) > 180 {
		name = name[:180]
	}
	att, err := s.media.UploadVault(r.Context(), u.ID, note.Space.ID, note.ID,
		note.CurrentRevision, name, file, hdr.Size)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, att)
}

func (s *Server) handleGetVaultAttachment(w http.ResponseWriter, r *http.Request) {
	att, err := s.store.GetAttachment(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if att.VaultNoteID == nil {
		writeError(w, r, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	note, err := s.store.GetVaultNote(r.Context(), *att.VaultNoteID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, ok := s.vaultAccess(w, r, note.Space.ID, false); !ok {
		return
	}
	rc, err := s.objects.Get(r.Context(), att.StorageKey)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", itoa64(att.SizeBytes))
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment",
		map[string]string{"filename": att.Filename}))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, rc)
}

type vaultNoteInput struct {
	EncryptedPayload string          `json:"encrypted_payload"`
	Recipients       []string        `json:"recipients"`
	BaseRevision     int             `json:"base_revision"`
	Metadata         json.RawMessage `json:"metadata"`
}

func metadataString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "{}"
	}
	return string(raw)
}
