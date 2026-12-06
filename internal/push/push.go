// Package push sends Web Push notifications with VAPID.
package push

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"

	webpush "github.com/SherClockHolmes/webpush-go"

	"github.com/worotyns/relay/internal/config"
	"github.com/worotyns/relay/internal/store"
)

// Service delivers notifications to a user's registered endpoints.
type Service struct {
	cfg   *config.Config
	store *store.Store
	log   *slog.Logger
}

// New creates a push service. Missing VAPID keys disable delivery.
func New(cfg *config.Config, st *store.Store, log *slog.Logger) *Service {
	return &Service{cfg: cfg, store: st, log: log}
}

type payload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
	Icon  string `json:"icon,omitempty"`
}

// Send delivers a generic notification to every endpoint of the user.
func (s *Service) Send(ctx context.Context, userID, title, body, url string) error {
	if s.cfg.Push.VAPIDPublicKey == "" || s.cfg.Push.VAPIDPrivateKey == "" {
		return nil
	}
	if raw, err := s.store.NotifyPrefs(ctx, userID); err == nil {
		prefs := store.ReadNotificationPrefs(raw)
		if !prefs.Mentions && !prefs.Replies {
			return nil
		}
	}
	subs, err := s.store.ListPushSubscriptions(ctx, userID)
	if err != nil {
		return err
	}
	if len(subs) == 0 {
		return nil
	}
	raw, _ := json.Marshal(payload{Title: title, Body: body, URL: url, Icon: "/icons/icon-192.png"})
	for _, sub := range subs {
		resp, err := webpush.SendNotification(raw, &webpush.Subscription{
			Endpoint: sub.Endpoint,
			Keys:     webpush.Keys{P256dh: sub.P256DH, Auth: sub.Auth},
		}, &webpush.Options{
			Subscriber:      s.cfg.Push.Subject,
			VAPIDPublicKey:  s.cfg.Push.VAPIDPublicKey,
			VAPIDPrivateKey: s.cfg.Push.VAPIDPrivateKey,
			TTL:             86400,
			Urgency:         webpush.UrgencyNormal,
		})
		if err != nil {
			if s.log != nil {
				s.log.Warn("push delivery failed", "user_id", userID, "error", err)
			}
			continue
		}
		_ = resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusNotFound, http.StatusGone:
			_ = s.store.DeletePushSubscriptionByEndpoint(context.Background(), sub.Endpoint)
		case http.StatusCreated, http.StatusOK, http.StatusNoContent:
			_ = s.store.MarkPushUsed(context.Background(), sub.ID)
		default:
			if s.log != nil {
				s.log.Warn("push service rejected notification", "status", resp.StatusCode, "user_id", userID)
			}
		}
	}
	return nil
}
