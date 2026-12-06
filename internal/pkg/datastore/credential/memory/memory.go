// Package memory keeps the users' tokens in memory: lost on restart, for a local run.
package memory

import (
	"context"
	"sync"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
)

type key struct{ user, kind string }

type memory struct {
	mu     sync.Mutex
	tokens map[key]string
}

// New returns an empty store.
// @Provide(index=0)
// @Default
func New() credential.Repository {
	return &memory{tokens: map[key]string{}}
}

// Get returns the kind token saved for user in this process.
func (m *memory) Get(_ context.Context, user, kind string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	token, ok := m.tokens[key{user, kind}]
	if !ok {
		return "", errors.NotFoundf("%s of %s", kind, user)
	}
	return token, nil
}

// Save keeps token for user until the process ends.
func (m *memory) Save(_ context.Context, user, kind, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tokens[key{user, kind}] = token
	return nil
}
