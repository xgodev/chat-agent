package echo

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

func TestEcho(t *testing.T) {
	session := &entity.Session{ID: "s"}
	answer, err := New().Ask(context.Background(), entity.Question{
		Command: entity.Command{IA: "gemini", Model: "pro"}, Text: "hello", Session: session,
	})
	require.NoError(t, err)
	assert.Equal(t, "gemini (pro) would answer: hello", answer.Text)
	assert.Same(t, session, answer.Session)
}
