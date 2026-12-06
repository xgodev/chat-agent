package chain

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

func TestChain(t *testing.T) {
	service := New(&Options{MaxConcurrent: 1, QuestionTimeout: time.Second})
	for _, ia := range []string{"claude", "gemini"} {
		answer, err := service.Ask(context.Background(), entity.Question{Command: entity.Command{IA: ia, Model: "m"}, Text: "hi"})
		require.NoError(t, err)
		assert.Equal(t, ia+" (m) would answer: hi", answer.Text)
	}
}
