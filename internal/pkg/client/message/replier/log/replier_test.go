package log

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

func TestReplier(t *testing.T) {
	ctx := context.Background()
	replier := New()
	message, err := replier.Post(ctx, "spaces/a", "spaces/a/threads/t", "hi", []entity.Button{{Label: "go", Link: "https://x"}})
	require.NoError(t, err)
	assert.Equal(t, "spaces/a/messages/local", message)
	assert.NoError(t, replier.Update(ctx, message, entity.Update{Text: "done"}))
}
