// Package memory keeps the users' subjects in memory: lost on restart, for a local run.
package memory

import (
	"context"
	"sync"
	"time"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/conversation"
)

type key struct{ user, subject string }

type memory struct {
	mu    sync.Mutex
	now   func() time.Time
	saved map[key]entity.Saved
}

// New returns an empty store.
// @Provide(index=0)
// @Default
func New() conversation.Repository {
	return &memory{now: time.Now, saved: map[key]entity.Saved{}}
}

// Load returns subject of user saved in this process.
func (m *memory) Load(_ context.Context, user, subject string) (*entity.Saved, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	saved, ok := m.saved[key{user, subject}]
	if !ok {
		return nil, errors.NotFoundf("subject %s of %s", subject, user)
	}
	return &saved, nil
}

// Save keeps session as subject, stamped with the current time.
func (m *memory) Save(_ context.Context, user, subject string, session entity.Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saved[key{user, subject}] = entity.Saved{Session: session, Updated: m.now()}
	return nil
}

// Drop forgets subject.
func (m *memory) Drop(_ context.Context, user, subject string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.saved, key{user, subject})
	return nil
}
