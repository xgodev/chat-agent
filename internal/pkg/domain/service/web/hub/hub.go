// Package hub hands each change of a person's web conversations to every page that person has
// open, in this process.
package hub

import (
	"strings"
	"sync"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

// Buffer is how many events a subscriber may fall behind before the next ones are dropped.
const Buffer = 64

// Hub is the in-process fan-out of web events, by person.
type Hub struct {
	mu          sync.Mutex
	subscribers map[string]map[chan entity.WebEvent]struct{}
}

// New provides an empty hub, one per process.
// @Provide(index=0)
func New() *Hub {
	return &Hub{subscribers: map[string]map[chan entity.WebEvent]struct{}{}}
}

// Subscribe returns the events of user and the function that stops them and closes the
// channel.
func (h *Hub) Subscribe(user string) (<-chan entity.WebEvent, func()) {
	user = strings.ToLower(user)
	events := make(chan entity.WebEvent, Buffer)
	h.mu.Lock()
	if h.subscribers[user] == nil {
		h.subscribers[user] = map[chan entity.WebEvent]struct{}{}
	}
	h.subscribers[user][events] = struct{}{}
	h.mu.Unlock()
	var once sync.Once
	return events, func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			delete(h.subscribers[user], events)
			if len(h.subscribers[user]) == 0 {
				delete(h.subscribers, user)
			}
			close(events)
		})
	}
}

// Publish hands event to every subscriber of user without blocking: a subscriber whose buffer
// is full misses it (the page reloads the conversation when it reconnects).
func (h *Hub) Publish(user string, event entity.WebEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for events := range h.subscribers[strings.ToLower(user)] {
		select {
		case events <- event:
		default:
		}
	}
}
