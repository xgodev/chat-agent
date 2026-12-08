package memory

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

func at(minute int) time.Time {
	return time.Date(2026, 12, 8, 10, minute, 0, 0, time.UTC)
}

func TestConversations(t *testing.T) {
	m := New()
	ctx := context.Background()
	require.NoError(t, m.Create(ctx, "Ana@x.com", entity.WebConversation{ID: "c1", Updated: at(1)}))
	require.NoError(t, m.Create(ctx, "ana@x.com", entity.WebConversation{ID: "c2", Updated: at(2)}))
	require.NoError(t, m.Create(ctx, "bia@x.com", entity.WebConversation{ID: "c3", Updated: at(3)}))

	owner, err := m.Owner(ctx, "c1")
	require.NoError(t, err)
	assert.Equal(t, "ana@x.com", owner)

	message := entity.WebMessage{ID: "m1", Conversation: "c1", Author: entity.UserAuthor, Text: "hi", Created: at(4)}
	require.NoError(t, m.Add(ctx, message))
	list, err := m.Conversations(ctx, "ANA@x.com")
	require.NoError(t, err)
	assert.Equal(t, []entity.WebConversation{{ID: "c1", Updated: at(4)}, {ID: "c2", Updated: at(2)}}, list)

	replaced, err := m.Replace(ctx, entity.WebMessage{ID: "m1", Conversation: "c1", Author: entity.AgentAuthor, Text: "edited"})
	require.NoError(t, err)
	assert.Equal(t, entity.WebMessage{ID: "m1", Conversation: "c1", Author: entity.UserAuthor, Text: "edited", Created: at(4)}, replaced)
	messages, err := m.Messages(ctx, "c1")
	require.NoError(t, err)
	assert.Equal(t, []entity.WebMessage{replaced}, messages)
	_, err = m.Replace(ctx, entity.WebMessage{ID: "nope", Conversation: "c1"})
	assert.True(t, errors.IsNotFound(err))

	require.NoError(t, m.Delete(ctx, "c1"))
	_, err = m.Owner(ctx, "c1")
	assert.True(t, errors.IsNotFound(err))
	_, err = m.Messages(ctx, "c1")
	assert.True(t, errors.IsNotFound(err))
	assert.True(t, errors.IsNotFound(m.Add(ctx, message)))
	_, err = m.Replace(ctx, message)
	assert.True(t, errors.IsNotFound(err))
}

func TestUploads(t *testing.T) {
	m := New()
	ctx := context.Background()
	require.NoError(t, m.PutUpload(ctx, entity.Upload{ID: "u1", Owner: "Ana@x.com", Name: "a.pdf"}, []byte("x")))
	info, content, err := m.Upload(ctx, "u1")
	require.NoError(t, err)
	assert.Equal(t, entity.Upload{ID: "u1", Owner: "ana@x.com", Name: "a.pdf"}, info)
	assert.Equal(t, []byte("x"), content)
	_, _, err = m.Upload(ctx, "u2")
	assert.True(t, errors.IsNotFound(err))
}
