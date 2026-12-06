package timed

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

type askFunc func(ctx context.Context) (entity.Answer, error)

func (a askFunc) Ask(ctx context.Context, _ entity.Question) (entity.Answer, error) {
	return a(ctx)
}

func TestInTime(t *testing.T) {
	service := New(askFunc(func(context.Context) (entity.Answer, error) {
		return entity.Answer{Text: "ok"}, nil
	}), time.Second)
	answer, err := service.Ask(context.Background(), entity.Question{})
	require.NoError(t, err)
	assert.Equal(t, "ok", answer.Text)
}

func TestOtherError(t *testing.T) {
	failure := errors.New("broken")
	service := New(askFunc(func(context.Context) (entity.Answer, error) {
		return entity.Answer{}, failure
	}), time.Second)
	_, err := service.Ask(context.Background(), entity.Question{})
	assert.Equal(t, failure, err)
}

func TestTimeout(t *testing.T) {
	service := New(askFunc(func(ctx context.Context) (entity.Answer, error) {
		<-ctx.Done()
		return entity.Answer{}, ctx.Err()
	}), time.Millisecond)
	_, err := service.Ask(context.Background(), entity.Question{})
	require.Error(t, err)
	assert.True(t, errors.IsTimeout(err))
	assert.Contains(t, err.Error(), "the question ran past 0.001s without finishing.")
}

func TestDuration(t *testing.T) {
	assert.Equal(t, "2h", Duration(2*time.Hour))
	assert.Equal(t, "30 min", Duration(30*time.Minute))
	assert.Equal(t, "90 min", Duration(90*time.Minute))
	assert.Equal(t, "90s", Duration(90*time.Second))
	assert.Equal(t, "1.5s", Duration(1500*time.Millisecond))
}
