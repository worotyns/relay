package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/worotyns/relay/internal/store"
)

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, r, http.StatusInternalServerError, "internal", "Streaming unsupported.")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	lastID, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	if r.Header.Get("Last-Event-ID") != "" {
		events, err := s.store.EventsAfter(r.Context(), lastID, 200)
		if err == nil {
			for _, e := range events {
				if !s.eventVisible(r, u, e) {
					continue
				}
				writeSSE(w, e)
				lastID = e.ID
			}
			flusher.Flush()
		}
	}

	ch, cancel := s.events.Hub.Subscribe()
	defer cancel()
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case e, ok := <-ch:
			if !ok {
				return
			}
			if !s.eventVisible(r, u, e) {
				continue
			}
			writeSSE(w, e)
			flusher.Flush()
		case <-heartbeat.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func writeSSE(w http.ResponseWriter, e store.Event) {
	envelope := map[string]any{
		"event_id":   e.ID,
		"type":       e.Type,
		"space_id":   e.SpaceID,
		"actor_id":   e.ActorID,
		"payload":    json.RawMessage(e.Payload),
		"created_at": e.CreatedAt,
	}
	data, _ := json.Marshal(envelope)
	_, _ = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", e.ID, e.Type, data)
}

func (s *Server) eventVisible(r *http.Request, u *store.User, e store.Event) bool {
	switch e.Type {
	case "vault.updated":
		if e.SpaceID == nil {
			return false
		}
		if u.IsInstanceAdmin {
			return true
		}
		role, err := s.store.MemberRole(r.Context(), *e.SpaceID, u.ID)
		return err == nil && (role == "admin" || role == "member")
	case "mention.created":
		var p struct {
			UserID string `json:"user_id"`
		}
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			return false
		}
		return p.UserID == u.ID
	default:
		return true
	}
}
