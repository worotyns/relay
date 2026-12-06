// Package auth implements passwordless magic-link authentication, sessions,
// CSRF helpers and bearer token resolution.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/worotyns/relay/internal/config"
	"github.com/worotyns/relay/internal/store"
)

// Service coordinates login tokens and sessions.
type Service struct {
	cfg   *config.Config
	store *store.Store
	log   *slog.Logger
	send  func(ctx context.Context, to, link string) error
}

// New creates the auth service. send may be nil in development, where links are
// logged instead.
func New(cfg *config.Config, st *store.Store, log *slog.Logger, send func(context.Context, string, string) error) *Service {
	return &Service{cfg: cfg, store: st, log: log, send: send}
}

// ErrInvalidToken is returned for expired, used or unknown tokens.
var ErrInvalidToken = errors.New("invalid or expired token")

var usernameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,31}$`)

// RequestLink issues a magic link if the email is allowed. It intentionally
// reports success regardless of allowlist membership to prevent enumeration.
func (s *Service) RequestLink(ctx context.Context, email, ip string) error {
	return s.requestLink(ctx, email, ip, false)
}

// RequestInviteLink bypasses the normal auth allowlist for an admin-created
// invitation. The invite row itself grants the memberships after login.
func (s *Service) RequestInviteLink(ctx context.Context, email, ip string) error {
	return s.requestLink(ctx, email, ip, true)
}

func (s *Service) requestLink(ctx context.Context, email, ip string, invited bool) error {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || !strings.Contains(email, "@") {
		return store.ErrInvalid
	}
	if !invited && !s.cfg.EmailAllowed(email) {
		if s.log != nil {
			s.log.Info("magic link skipped for disallowed email", "email", redactEmail(email))
		}
		return nil
	}
	raw, hash, err := randomToken(32)
	if err != nil {
		return err
	}
	expires := time.Now().Add(config.MagicLinkTTL).UTC().Format("2006-01-02T15:04:05.000Z")
	if err := s.store.CreateLoginToken(ctx, email, hash, expires, ip); err != nil {
		return err
	}
	link := strings.TrimRight(s.cfg.Server.BaseURL, "/") + "/auth/verify?token=" + raw
	if s.send != nil && s.cfg.SMTP.Host != "" {
		if err := s.send(ctx, email, link); err != nil {
			if s.log != nil {
				s.log.Error("send magic link", "email", redactEmail(email), "error", err)
			}
			return err
		}
		return nil
	}
	if s.cfg.DevMode {
		if s.log != nil {
			s.log.Info("magic link (development)", "email", email, "link", link)
		}
		return nil
	}
	return fmt.Errorf("smtp is not configured and dev mode is disabled")
}

// Verify burns a magic link and returns the user plus raw session/CSRF tokens.
func (s *Service) Verify(ctx context.Context, rawToken, ua, ip string) (*store.User, string, string, error) {
	email, err := s.store.ConsumeLoginToken(ctx, HashToken(rawToken))
	if err != nil {
		return nil, "", "", ErrInvalidToken
	}
	user, err := s.store.UserByEmail(ctx, email)
	if errors.Is(err, store.ErrNotFound) {
		count, cerr := s.store.CountUsers(ctx)
		if cerr != nil {
			return nil, "", "", cerr
		}
		username, uerr := s.uniqueUsername(ctx, email)
		if uerr != nil {
			return nil, "", "", uerr
		}
		user, err = s.store.CreateUser(ctx, email, username, displayName(email), count == 0)
		if err != nil {
			return nil, "", "", err
		}
		if err := s.store.EnsureDefaultSpaces(ctx, user.ID); err != nil {
			return nil, "", "", err
		}
	} else if err != nil {
		return nil, "", "", err
	}
	if user.Status != "active" {
		return nil, "", "", store.ErrForbidden
	}
	if user.IsEmailGuest || user.UserType == "guest" {
		// Email-only guests have no login, API, Vault or agent access.
		return nil, "", "", store.ErrForbidden
	}
	if n, ierr := s.store.AcceptPendingInvitations(ctx, user.ID, user.Email); ierr != nil {
		if s.log != nil {
			s.log.Warn("accept pending invitations", "user_id", user.ID, "error", ierr)
		}
	} else if n > 0 && s.log != nil {
		s.log.Info("accepted invitations", "user_id", user.ID, "count", n)
	}

	sessionRaw, sessionHash, err := randomToken(32)
	if err != nil {
		return nil, "", "", err
	}
	expires := time.Now().Add(config.SessionTTL).UTC().Format("2006-01-02T15:04:05.000Z")
	if err := s.store.CreateSession(ctx, user.ID, sessionHash, expires, ua, ip); err != nil {
		return nil, "", "", err
	}
	csrfRaw, _, err := randomToken(32)
	if err != nil {
		return nil, "", "", err
	}
	return user, sessionRaw, csrfRaw, nil
}

// DevLogin creates a session directly; only callable in dev mode.
func (s *Service) DevLogin(ctx context.Context, email, ua, ip string) (*store.User, string, string, error) {
	if !s.cfg.DevMode {
		return nil, "", "", store.ErrForbidden
	}
	email = strings.ToLower(strings.TrimSpace(email))
	user, err := s.store.UserByEmail(ctx, email)
	if errors.Is(err, store.ErrNotFound) {
		count, cerr := s.store.CountUsers(ctx)
		if cerr != nil {
			return nil, "", "", cerr
		}
		username, uerr := s.uniqueUsername(ctx, email)
		if uerr != nil {
			return nil, "", "", uerr
		}
		user, err = s.store.CreateUser(ctx, email, username, displayName(email), count == 0)
		if err != nil {
			return nil, "", "", err
		}
		if err := s.store.EnsureDefaultSpaces(ctx, user.ID); err != nil {
			return nil, "", "", err
		}
	} else if err != nil {
		return nil, "", "", err
	}
	if user.IsEmailGuest || user.UserType == "guest" {
		return nil, "", "", store.ErrForbidden
	}
	sessionRaw, sessionHash, err := randomToken(32)
	if err != nil {
		return nil, "", "", err
	}
	expires := time.Now().Add(config.SessionTTL).UTC().Format("2006-01-02T15:04:05.000Z")
	if err := s.store.CreateSession(ctx, user.ID, sessionHash, expires, ua, ip); err != nil {
		return nil, "", "", err
	}
	csrfRaw, _, err := randomToken(32)
	if err != nil {
		return nil, "", "", err
	}
	return user, sessionRaw, csrfRaw, nil
}

// Authenticate resolves a bearer token or session cookie. It returns the user and
// the API token when bearer auth was used.
func (s *Service) Authenticate(ctx context.Context, cookieValue, bearer string) (*store.User, *store.APIToken, error) {
	if bearer != "" {
		tok, user, err := s.store.APITokenByHash(ctx, HashToken(bearer))
		if err != nil || user == nil || user.IsEmailGuest || user.UserType == "guest" {
			return nil, nil, store.ErrForbidden
		}
		return user, tok, nil
	}
	if cookieValue == "" {
		return nil, nil, store.ErrForbidden
	}
	sess, user, err := s.store.SessionByTokenHash(ctx, HashToken(cookieValue))
	if err != nil || user == nil || user.IsEmailGuest || user.UserType == "guest" {
		return nil, nil, store.ErrForbidden
	}
	s.store.TouchSession(ctx, sess.ID, sess.LastSeenAt)
	return user, nil, nil
}

// Logout removes the session for a raw cookie token.
func (s *Service) Logout(ctx context.Context, cookieValue string) error {
	if cookieValue == "" {
		return nil
	}
	return s.store.DeleteSession(ctx, HashToken(cookieValue))
}

// HashToken returns the hex SHA-256 of a token.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// CSRFValid compares the header token with the cookie token in constant time.
func CSRFValid(cookieValue, header string) bool {
	if cookieValue == "" || header == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(cookieValue), []byte(header)) == 1
}

// HasScope reports whether a token grants a scope.
func HasScope(tok *store.APIToken, scope string) bool {
	if tok == nil {
		return false
	}
	for _, s := range tok.Scopes {
		if s == scope || s == "*" {
			return true
		}
	}
	return false
}

// NewAPIToken generates a raw token, its prefix and hash.
func NewAPIToken() (raw, prefix, hash string, err error) {
	raw, hash, err = randomToken(32)
	if err != nil {
		return "", "", "", err
	}
	prefix = raw
	if len(prefix) > 10 {
		prefix = prefix[:10]
	}
	return raw, prefix, hash, nil
}

func randomToken(n int) (raw, hash string, err error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	raw = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(raw))
	return raw, hex.EncodeToString(sum[:]), nil
}

func (s *Service) uniqueUsername(ctx context.Context, email string) (string, error) {
	base := strings.ToLower(strings.SplitN(email, "@", 2)[0])
	var b strings.Builder
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	base = strings.Trim(b.String(), "-_")
	if len(base) < 2 {
		base = "user"
	}
	if len(base) > 24 {
		base = base[:24]
	}
	for i := 0; i < 100; i++ {
		candidate := base
		if i > 0 {
			candidate = fmt.Sprintf("%s%d", base, i)
		}
		if !usernameRe.MatchString(candidate) {
			continue
		}
		if _, err := s.store.UserByUsername(ctx, candidate); errors.Is(err, store.ErrNotFound) {
			return candidate, nil
		}
	}
	return "", errors.New("could not allocate a unique username")
}

func displayName(email string) string {
	local := strings.SplitN(email, "@", 2)[0]
	parts := strings.FieldsFunc(local, func(r rune) bool { return r == '.' || r == '_' || r == '-' })
	for i, p := range parts {
		if p == "" {
			continue
		}
		parts[i] = strings.ToUpper(p[:1]) + p[1:]
	}
	if len(parts) == 0 {
		return "Relay user"
	}
	return strings.Join(parts, " ")
}

func redactEmail(email string) string {
	at := strings.Index(email, "@")
	if at <= 1 {
		return "***"
	}
	return email[:1] + "***" + email[at:]
}
