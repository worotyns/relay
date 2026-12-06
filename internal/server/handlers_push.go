package server

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/worotyns/relay/internal/store"
)

func (s *Server) handlePushKey(w http.ResponseWriter, r *http.Request) {
	if s.requireUser(w, r) == nil {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"public_key": s.cfg.Push.VAPIDPublicKey})
}

func (s *Server) handlePushSubscribe(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	var in struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256DH string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if err := decodeJSON(w, r, &in, 32<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.store.SavePushSubscription(r.Context(), u.ID, in.Endpoint, in.Keys.P256DH, in.Keys.Auth, r.UserAgent()); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	var in struct {
		Endpoint string `json:"endpoint"`
	}
	if err := decodeJSON(w, r, &in, 16<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.store.DeletePushSubscription(r.Context(), u.ID, in.Endpoint); err != nil && err != store.ErrNotFound {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGetNotifyPrefs(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	raw, err := s.store.NotifyPrefs(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, store.ReadNotificationPrefs(raw))
}

func (s *Server) handleSetNotifyPrefs(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	var in struct {
		Mentions       *bool     `json:"mentions"`
		Replies        *bool     `json:"replies"`
		AgentResponses *bool     `json:"agent_responses"`
		Email          *bool     `json:"email"`
		Watch          *bool     `json:"watch"`
		MutedSpaces    *[]string `json:"muted_spaces"`
	}
	if err := decodeJSON(w, r, &in, 8<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	raw, err := s.store.NotifyPrefs(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	prefs := store.ReadNotificationPrefs(raw)
	if in.Mentions != nil {
		prefs.Mentions = *in.Mentions
	}
	if in.Replies != nil {
		prefs.Replies = *in.Replies
	}
	if in.AgentResponses != nil {
		prefs.AgentResponses = *in.AgentResponses
	}
	if in.Email != nil {
		prefs.Email = *in.Email
	}
	if in.Watch != nil {
		prefs.Watch = *in.Watch
	}
	if in.MutedSpaces != nil {
		prefs.MutedSpaces = *in.MutedSpaces
	}
	encoded, _ := json.Marshal(prefs)
	if err := s.store.SetNotifyPrefs(r.Context(), u.ID, string(encoded)); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, prefs)
}

func itoa64(n int64) string { return strconv.FormatInt(n, 10) }
