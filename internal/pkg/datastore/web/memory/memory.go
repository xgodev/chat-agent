// Package memory keeps the web conversations and uploads in memory: lost on restart, for a
// local run.
package memory

import (
	"context"
	"sort"
	"strings"
	"sync"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/web"
)

type conversation struct {
	owner    string
	info     entity.WebConversation
	messages []entity.WebMessage
}

type upload struct {
	info    entity.Upload
	content []byte
}

type memory struct {
	mu            sync.Mutex
	conversations map[string]*conversation
	uploads       map[string]upload
}

// New returns an empty store.
// @Provide(index=0)
// @Default
func New() web.Repository {
	return &memory{conversations: map[string]*conversation{}, uploads: map[string]upload{}}
}

// Conversations returns the conversations of user, the most recently updated first.
func (m *memory) Conversations(_ context.Context, user string) ([]entity.WebConversation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := []entity.WebConversation{}
	for _, c := range m.conversations {
		if c.owner == strings.ToLower(user) {
			list = append(list, c.info)
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Updated.After(list[j].Updated) })
	return list, nil
}

// Create stores an empty conversation of user.
func (m *memory) Create(_ context.Context, user string, info entity.WebConversation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.conversations[info.ID] = &conversation{owner: strings.ToLower(user), info: info}
	return nil
}

// Owner returns who owns id.
func (m *memory) Owner(_ context.Context, id string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := m.find(id)
	if err != nil {
		return "", err
	}
	return c.owner, nil
}

// Messages returns a copy of the messages of id.
func (m *memory) Messages(_ context.Context, id string) ([]entity.WebMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := m.find(id)
	if err != nil {
		return nil, err
	}
	return append([]entity.WebMessage{}, c.messages...), nil
}

// Add appends message and stamps its conversation with its creation time.
func (m *memory) Add(_ context.Context, message entity.WebMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := m.find(message.Conversation)
	if err != nil {
		return err
	}
	c.messages = append(c.messages, message)
	c.info.Updated = message.Created
	return nil
}

// Replace replaces the content of a message, keeping its author and creation time.
func (m *memory) Replace(_ context.Context, message entity.WebMessage) (entity.WebMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := m.find(message.Conversation)
	if err != nil {
		return entity.WebMessage{}, err
	}
	for i, old := range c.messages {
		if old.ID == message.ID {
			message.Author, message.Created = old.Author, old.Created
			c.messages[i] = message
			return message, nil
		}
	}
	return entity.WebMessage{}, errors.NotFoundf("message %s", message.ID)
}

// Delete forgets id.
func (m *memory) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.conversations, id)
	return nil
}

// PutUpload keeps content as info.
func (m *memory) PutUpload(_ context.Context, info entity.Upload, content []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	info.Owner = strings.ToLower(info.Owner)
	m.uploads[info.ID] = upload{info: info, content: content}
	return nil
}

// Upload returns the upload with id.
func (m *memory) Upload(_ context.Context, id string) (entity.Upload, []byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.uploads[id]
	if !ok {
		return entity.Upload{}, nil, errors.NotFoundf("upload %s", id)
	}
	return u.info, u.content, nil
}

func (m *memory) find(id string) (*conversation, error) {
	c, ok := m.conversations[id]
	if !ok {
		return nil, errors.NotFoundf("conversation %s", id)
	}
	return c, nil
}
