// Package events is an in-process publish/subscribe hub for live UI updates
// (served to browsers as server-sent events).
package events

import (
	"sync"

	"github.com/notnedm/bookarr/internal/model"
)

// Event is one live update. UserID 0 means "no specific user"; ManagersToo
// also delivers it to every subscriber holding model.PermManageLibrary.
type Event struct {
	Type        string // e.g. "conversion.progress", "notification"
	UserID      int64
	ManagersToo bool
	Data        any // JSON-encodable payload
}

const bufferSize = 64

type subscriber struct {
	userID int64
	perms  model.Permission
	ch     chan Event
}

// Hub fans events out to subscribers. The zero value is not usable; use New.
type Hub struct {
	mu   sync.RWMutex
	subs map[*subscriber]struct{}
}

// New returns an empty hub.
func New() *Hub { return &Hub{subs: map[*subscriber]struct{}{}} }

// Subscribe registers a subscriber for userID with perms. Events are dropped
// for a subscriber whose buffer is full; publishers never block. cancel must
// be called when the subscriber goes away; it closes the channel.
func (h *Hub) Subscribe(userID int64, perms model.Permission) (<-chan Event, func()) {
	s := &subscriber{userID: userID, perms: perms, ch: make(chan Event, bufferSize)}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	var once sync.Once
	return s.ch, func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.subs, s)
			h.mu.Unlock()
			close(s.ch)
		})
	}
}

// Publish delivers e to the matching subscribers without blocking.
func (h *Hub) Publish(e Event) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for s := range h.subs {
		if !(e.UserID != 0 && s.userID == e.UserID) && !(e.ManagersToo && s.perms.Has(model.PermManageLibrary)) {
			continue
		}
		select {
		case s.ch <- e:
		default: // slow subscriber: drop
		}
	}
}
