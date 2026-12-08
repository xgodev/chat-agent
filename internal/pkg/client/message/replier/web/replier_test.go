package web

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/datastore/web/memory"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	repository "github.com/xgodev/chat-agent/internal/pkg/domain/repository/web"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/web/hub"
)

var now = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

// failing is a store whose Add fails.
type failing struct {
	repository.Repository
}

func (failing) Add(context.Context, entity.WebMessage) error {
	return errors.ServiceUnavailablef("down")
}

func fake(t *testing.T, store repository.Repository) (*Service, <-chan entity.WebEvent) {
	h := hub.New()
	events, stop := h.Subscribe("ana@x.com")
	t.Cleanup(stop)
	s := New(store, h).(*Service)
	s.now = func() time.Time { return now }
	s.newID = func() string { return "m1" }
	require.NoError(t, store.Create(context.Background(), "ana@x.com", entity.WebConversation{ID: "c1"}))
	return s, events
}

func TestNames(t *testing.T) {
	assert.Equal(t, "web/c1", Space("c1"))
	assert.Equal(t, "web/c1/m1", Name("c1", "m1"))
	conversation, message, ok := Parse("web/c1/m1")
	assert.Equal(t, []any{"c1", "m1", true}, []any{conversation, message, ok})
	for _, name := range []string{"spaces/x/messages/y", "web/c1", "web//m1", "web/c1/"} {
		_, _, ok := Parse(name)
		assert.False(t, ok, name)
	}
}

func TestPostAndUpdate(t *testing.T) {
	s, events := fake(t, memory.New())
	ctx := context.Background()
	name, err := s.Post(ctx, Space("c1"), "ignored", "working", []entity.Button{{Label: "Login", Link: "https://x"}})
	require.NoError(t, err)
	assert.Equal(t, "web/c1/m1", name)
	posted := entity.WebMessage{ID: "m1", Conversation: "c1", Author: entity.AgentAuthor, Text: "working",
		Buttons: []entity.Link{{Label: "Login", URL: "https://x"}}, Created: now}
	assert.Equal(t, entity.WebEvent{Kind: entity.MessageEvent, Message: &posted}, <-events)

	require.NoError(t, s.Update(ctx, name, entity.Update{Text: "done", Images: []string{"https://i"},
		Files: []entity.FileLink{{Name: "a.pdf", Link: "https://f"}}}))
	updated := entity.WebMessage{ID: "m1", Conversation: "c1", Author: entity.AgentAuthor, Text: "done",
		Images: []string{"https://i"}, Files: []entity.Link{{Label: "a.pdf", URL: "https://f"}}, Buttons: []entity.Link{}, Created: now}
	assert.Equal(t, entity.WebEvent{Kind: entity.MessageEvent, Message: &updated}, <-events)
}

func TestFailures(t *testing.T) {
	ctx := context.Background()
	s, _ := fake(t, memory.New())
	for _, space := range []string{"spaces/x", "web/"} {
		_, err := s.Post(ctx, space, "", "x", nil)
		assert.True(t, errors.IsNotValid(err), space)
	}
	_, err := s.Post(ctx, Space("nope"), "", "x", nil)
	assert.True(t, errors.IsNotFound(err))
	assert.True(t, errors.IsNotValid(s.Update(ctx, "spaces/x/messages/y", entity.Update{})))
	assert.True(t, errors.IsNotFound(s.Update(ctx, Name("nope", "m1"), entity.Update{})))
	assert.True(t, errors.IsNotFound(s.Update(ctx, Name("c1", "nope"), entity.Update{})))

	s, _ = fake(t, failing{memory.New()})
	_, err = s.Post(ctx, Space("c1"), "", "x", nil)
	assert.True(t, errors.IsServiceUnavailable(err))
}
