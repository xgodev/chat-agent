package limited

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

type blocking struct {
	running, peak atomic.Int32
	release       chan struct{}
}

func (b *blocking) Ask(_ context.Context, q entity.Question) (entity.Answer, error) {
	now := b.running.Add(1)
	for {
		peak := b.peak.Load()
		if now <= peak || b.peak.CompareAndSwap(peak, now) {
			break
		}
	}
	<-b.release
	b.running.Add(-1)
	return entity.Answer{Text: q.Text}, nil
}

func TestLimit(t *testing.T) {
	inner := &blocking{release: make(chan struct{})}
	service := New(inner, 2)
	done := make(chan string, 5)
	for range 5 {
		go func() {
			answer, err := service.Ask(context.Background(), entity.Question{Text: "hi"})
			assert.NoError(t, err)
			done <- answer.Text
		}()
	}
	require.Eventually(t, func() bool { return inner.running.Load() == 2 }, time.Second, time.Millisecond)
	close(inner.release)
	for range 5 {
		assert.Equal(t, "hi", <-done)
	}
	assert.Equal(t, int32(2), inner.peak.Load())
}

func TestCanceledWhileWaiting(t *testing.T) {
	inner := &blocking{release: make(chan struct{})}
	service := New(inner, 0)
	go func() { _, _ = service.Ask(context.Background(), entity.Question{}) }()
	require.Eventually(t, func() bool { return inner.running.Load() == 1 }, time.Second, time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := service.Ask(ctx, entity.Question{})
	assert.ErrorIs(t, err, context.Canceled)
	close(inner.release)
}
