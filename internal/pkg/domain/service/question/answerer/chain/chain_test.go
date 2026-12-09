package chain

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xgodev/chat-agent/internal/pkg/client/question/answerer/agent"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/marketplace/refresher"
)

func TestChain(t *testing.T) {
	service := New(&Options{MaxConcurrent: 1, QuestionTimeout: time.Second}, &agent.Options{}, nil, nil, &refresher.Loaded{})
	for _, ia := range []string{"claude", "gemini"} {
		answer, err := service.Ask(context.Background(), entity.Question{Command: entity.Command{IA: ia, Model: "m"}, Text: "hi"})
		require.NoError(t, err)
		assert.Equal(t, ia+" (m) would answer: hi", answer.Text)
	}
}

func TestChainAgent(t *testing.T) {
	root := t.TempDir()
	loaded := &refresher.Loaded{Root: func() string { return root }}
	service := New(&Options{MaxConcurrent: 1, QuestionTimeout: time.Second}, &agent.Options{Program: "agent-session"}, nil, proxy.New(proxy.Config{URL: "http://bot"}), loaded)
	for _, ia := range []string{"claude", "gemini"} {
		_, err := service.Ask(context.Background(), entity.Question{Command: entity.Command{IA: ia, Model: "m"}, Text: "hi"})
		assert.ErrorContains(t, err, "invalid marketplace")
	}
}
