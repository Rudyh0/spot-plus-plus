// Package events sends live updates to browsers over Server-Sent Events.
package events

import (
	"encoding/json"
	"sync"
)

// Event is one message.
type Event struct {
	Type string `json:"type"`
	Data any    `json:"data"`

	// Audience: UserID > 0 sends to that user only; AdminOnly to admins.
	UserID    int64 `json:"-"`
	AdminOnly bool  `json:"-"`
}

// Subscriber receives events.
type Subscriber struct {
	UserID int64
	Admin  bool
	C      chan []byte
}

// Hub fans out events.
type Hub struct {
	mu   sync.Mutex
	subs map[*Subscriber]struct{}
	last map[string]Event // last broadcast event per type, replayed on subscribe
}

// NewHub returns an empty hub.
func NewHub() *Hub {
	return &Hub{subs: map[*Subscriber]struct{}{}, last: map[string]Event{}}
}

func encode(e Event) []byte {
	b, err := json.Marshal(e.Data)
	if err != nil {
		return nil
	}
	return []byte("event: " + e.Type + "\ndata: " + string(b) + "\n\n")
}

func (s *Subscriber) wants(e Event) bool {
	if e.UserID > 0 && e.UserID != s.UserID {
		return false
	}
	if e.AdminOnly && !s.Admin {
		return false
	}
	return true
}

// Subscribe adds a subscriber and replays the last state of each
// broadcast type it may see.
func (h *Hub) Subscribe(userID int64, admin bool) *Subscriber {
	s := &Subscriber{UserID: userID, Admin: admin, C: make(chan []byte, 64)}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	for _, e := range h.last {
		if s.wants(e) {
			if b := encode(e); b != nil {
				s.C <- b
			}
		}
	}
	h.mu.Unlock()
	return s
}

// Unsubscribe removes a subscriber.
func (h *Hub) Unsubscribe(s *Subscriber) {
	h.mu.Lock()
	delete(h.subs, s)
	h.mu.Unlock()
}

// Count returns the number of subscribers.
func (h *Hub) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// Publish sends an event. Broadcast events (no UserID) are remembered per
// type and key so new subscribers get the current state. A slow subscriber
// misses events rather than blocking everyone.
func (h *Hub) Publish(e Event, key string) {
	b := encode(e)
	if b == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if e.UserID == 0 && key != "" {
		h.last[e.Type+":"+key] = e
	}
	for s := range h.subs {
		if !s.wants(e) {
			continue
		}
		select {
		case s.C <- b:
		default:
		}
	}
}

// Forget drops the remembered state of a type and key.
func (h *Hub) Forget(typ, key string) {
	h.mu.Lock()
	delete(h.last, typ+":"+key)
	h.mu.Unlock()
}
