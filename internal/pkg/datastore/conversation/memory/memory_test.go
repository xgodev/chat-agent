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

func TestConversation(t *testing.T) {
	ctx := context.Background()
	store := New()
	at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	store.(*memory).now = func() time.Time { return at }

	_, err := store.Load(ctx, "ana", "spaces/a")
	assert.True(t, errors.IsNotFound(err))

	session := entity.Session{ID: "s1", IA: "claude"}
	require.NoError(t, store.Save(ctx, "ana", "spaces/a", session))
	saved, err := store.Load(ctx, "ana", "spaces/a")
	require.NoError(t, err)
	assert.Equal(t, entity.Saved{Session: session, Updated: at}, *saved)

	require.NoError(t, store.Drop(ctx, "ana", "spaces/a"))
	_, err = store.Load(ctx, "ana", "spaces/a")
	assert.True(t, errors.IsNotFound(err))
}
