package routed

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/question/answerer/echo"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer"
)

func TestRouted(t *testing.T) {
	service := New(map[string]answerer.Answerer{"claude": echo.New()})
	answer, err := service.Ask(context.Background(), entity.Question{Command: entity.Command{IA: "claude", Model: "opus"}, Text: "hi"})
	require.NoError(t, err)
	assert.Equal(t, "claude (opus) would answer: hi", answer.Text)

	_, err = service.Ask(context.Background(), entity.Question{Command: entity.Command{IA: "gemini"}})
	require.Error(t, err)
	assert.True(t, errors.IsNotImplemented(err))
	assert.Contains(t, err.Error(), "the AI gemini is not turned on yet")
}
