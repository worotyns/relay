// Package media validates uploads and stores them through the storage abstraction.
package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/worotyns/relay/internal/config"
	"github.com/worotyns/relay/internal/storage"
	"github.com/worotyns/relay/internal/store"
)

// Service owns media validation and attachment creation.
type Service struct {
	cfg     *config.Config
	store   *store.Store
	objects storage.Store
	log     *slog.Logger
}

// New creates the media service.
func New(cfg *config.Config, st *store.Store, objects storage.Store, log *slog.Logger) *Service {
	return &Service{cfg: cfg, store: st, objects: objects, log: log}
}

// ErrUnsupported is returned for disallowed MIME types or oversize uploads.
var ErrUnsupported = errors.New("unsupported file type")

var allowedTypes = map[string]string{
	"image/png":       ".png",
	"image/jpeg":      ".jpg",
	"image/gif":       ".gif",
	"image/webp":      ".webp",
	"application/pdf": ".pdf",
	"text/plain":      ".txt",
	"text/markdown":   ".md",
	"application/zip": ".zip",
}

// Upload validates and stores a normal attachment.
func (s *Service) Upload(ctx context.Context, userID, filename, declaredType string, r io.ReadSeeker, size int64) (*store.Attachment, error) {
	if size <= 0 {
		return nil, fmt.Errorf("%w: empty file", ErrUnsupported)
	}
	if size > s.cfg.Media.MaxBytes {
		return nil, fmt.Errorf("%w: file exceeds %d bytes", ErrUnsupported, s.cfg.Media.MaxBytes)
	}
	head := make([]byte, 512)
	n, err := io.ReadFull(r, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	head = head[:n]
	detected := strings.Split(http.DetectContentType(head), ";")[0]
	if detected == "application/octet-stream" && declaredType != "" {
		detected = strings.Split(declaredType, ";")[0]
	}
	// Browsers report Markdown as text/plain.
	if detected == "text/plain" && strings.EqualFold(filepath.Ext(filename), ".md") {
		detected = "text/markdown"
	}
	if _, ok := allowedTypes[detected]; !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnsupported, detected)
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	key := fmt.Sprintf("media/%s/%s%s", time.Now().UTC().Format("2006/01"), store.NewID(), allowedTypes[detected])
	if err := s.objects.Put(ctx, key, r, size, detected); err != nil {
		return nil, err
	}
	att, err := s.store.CreateAttachment(ctx, userID, key, cleanFilename(filename), detected, size, "{}")
	if err != nil {
		_ = s.objects.Delete(ctx, key)
		return nil, err
	}
	return att, nil
}

// UploadVault stores client-encrypted bytes for a note revision. No MIME sniffing:
// the payload is ciphertext.
func (s *Service) UploadVault(ctx context.Context, userID, spaceID, noteID string, revision int, filename string, r io.Reader, size int64) (*store.Attachment, error) {
	if size <= 0 || size > s.cfg.Media.MaxBytes {
		return nil, fmt.Errorf("%w: invalid size", ErrUnsupported)
	}
	key := "vault/" + spaceID + "/" + store.NewID() + ".bin"
	if err := s.objects.Put(ctx, key, r, size, "application/octet-stream"); err != nil {
		return nil, err
	}
	att, err := s.store.CreateVaultAttachment(ctx, userID, noteID, revision, key,
		cleanFilename(filename), "application/octet-stream", size)
	if err != nil {
		_ = s.objects.Delete(ctx, key)
		return nil, err
	}
	return att, nil
}

// Open returns the object stream and its attachment metadata.
func (s *Service) Open(ctx context.Context, id string) (io.ReadCloser, *store.Attachment, error) {
	att, err := s.store.GetAttachment(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	rc, err := s.objects.Get(ctx, att.StorageKey)
	if err != nil {
		return nil, nil, err
	}
	return rc, att, nil
}

// Delete removes metadata and the object.
func (s *Service) Delete(ctx context.Context, id string) error {
	key, err := s.store.DeleteAttachment(ctx, id)
	if err != nil {
		return err
	}
	return s.objects.Delete(ctx, key)
}

// SetAvatar stores an avatar object and points the user at it.
func (s *Service) SetAvatar(ctx context.Context, user *store.User, filename string, r io.ReadSeeker, size int64) (*store.User, error) {
	att, err := s.Upload(ctx, user.ID, filename, "", r, size)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(att.MimeType, "image/") {
		_ = s.Delete(ctx, att.ID)
		return nil, fmt.Errorf("%w: avatars must be images", ErrUnsupported)
	}
	// Avatar uploads are not attachments; copy the object to an avatar key and clean up.
	data, err := s.objects.Get(ctx, att.StorageKey)
	if err != nil {
		_, _ = s.store.DeleteAttachment(ctx, att.ID)
		return nil, err
	}
	defer data.Close()
	ext := allowedTypes[att.MimeType]
	key := "avatars/" + user.ID + "-" + store.NewID() + ext
	if err := s.objects.Put(ctx, key, data, att.SizeBytes, att.MimeType); err != nil {
		return nil, err
	}
	_, _ = s.store.DeleteAttachment(ctx, att.ID)
	_ = s.objects.Delete(ctx, att.StorageKey)
	return s.store.UpdateProfile(ctx, user.ID, "", "", true, &key)
}

func cleanFilename(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '/' || r == '\\' {
			return -1
		}
		return r
	}, name)
	if name == "" || name == "." {
		name = "file"
	}
	if len(name) > 180 {
		name = name[:180]
	}
	return name
}

// ContentType returns a safe content type for serving.
func ContentType(att *store.Attachment) string {
	if att.MimeType != "" {
		return att.MimeType
	}
	return mime.TypeByExtension(filepath.Ext(att.Filename))
}
