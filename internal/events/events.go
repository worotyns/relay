// Package events persists realtime events and fans them out to SSE subscribers.
package events

import (
	"context"
	"log/slog"
	"sync"

	"github.com/worotyns/relay/internal/store"
)

// Hub is an in-process fan-out. A slow subscriber is disconnected rather than
// blocking the publisher; clients replay missed events from the database.
type Hub struct {
	mu     sync.RWMutex
	nextID int64
	subs   map[int64]chan store.Event
}

// NewHub creates an empty hub.
func NewHub() *Hub {
	return &Hub{subs: map[int64]chan store.Event{}}
}

// Subscribe returns a buffered channel and a cancel function.
func (h *Hub) Subscribe() (<-chan store.Event, func()) {
	h.mu.Lock()
	h.nextID++
	id := h.nextID
	ch := make(chan store.Event, 256)
	h.subs[id] = ch
	h.mu.Unlock()

	cancel := func() {
		h.mu.Lock()
		if existing, ok := h.subs[id]; ok {
			delete(h.subs, id)
			close(existing)
		}
		h.mu.Unlock()
	}
	return ch, cancel
}

// Publish delivers an event to every current subscriber.
func (h *Hub) Publish(e store.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, ch := range h.subs {
		select {
		case ch <- e:
		default:
			// Disconnect the slow consumer; it will reconnect and replay.
			delete(h.subs, id)
			close(ch)
		}
	}
}

// Service writes events and publishes them after the write succeeds.
type Service struct {
	Store *store.Store
	Hub   *Hub
	Log   *slog.Logger
}

// NewService wires the service.
func NewService(st *store.Store, hub *Hub, log *slog.Logger) *Service {
	return &Service{Store: st, Hub: hub, Log: log}
}

// Emit persists and publishes an event. Errors are logged by callers as needed.
func (s *Service) Emit(ctx context.Context, eventType, spaceID, actorID string, payload any) (*store.Event, error) {
	e, err := s.Store.EmitEvent(ctx, eventType, spaceID, actorID, payload)
	if err != nil {
		if s.Log != nil {
			s.Log.Error("emit event", "type", eventType, "error", err)
		}
		return nil, err
	}
	s.Hub.Publish(*e)
	return e, nil
}
