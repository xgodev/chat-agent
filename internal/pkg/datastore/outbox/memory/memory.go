// Package memory keeps the bot's messages outside an answer in memory, for a local run.
package memory

import (
	"context"
	"sync"

	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/outbox"
)

type memory struct {
	mu   sync.Mutex
	sent map[string][]string
}

// New returns an empty outbox.
// @Provide(index=0)
// @Default
func New() outbox.Repository {
	return &memory{sent: map[string][]string{}}
}

// Add keeps text for the next question in space.
func (m *memory) Add(_ context.Context, space, text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent[space] = append(m.sent[space], text)
	return nil
}

// Take returns what was kept for space, and forgets it.
func (m *memory) Take(_ context.Context, space string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sent := m.sent[space]
	delete(m.sent, space)
	return sent, nil
}
