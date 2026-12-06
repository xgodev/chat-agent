package learning

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.uber.org/fx/fxtest"

	"github.com/xgodev/chat-agent/internal/pkg/datastore/credential/memory"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/learning/queue"
)

func TestOff(t *testing.T) {
	lc := fxtest.NewLifecycle(t)
	l := Provide(lc, &Options{Notify: " a@x.com, ,b@x.com"}, nil, nil, nil)
	assert.Equal(t, &Learning{Notify: []string{"a@x.com", "b@x.com"}}, l)
	lc.RequireStart().RequireStop()
}

func TestOn(t *testing.T) {
	lc := fxtest.NewLifecycle(t)
	q := &queue.Fake{}
	store := memory.New()
	l := Provide(lc, &Options{CheckEvery: time.Hour}, q, nil, store)
	assert.Equal(t, &Learning{Queue: q}, l)
	lc.RequireStart()
	assert.Eventually(t, func() bool {
		_, err := store.Get(t.Context(), "learning-queue", "closed-after")
		return err == nil
	}, time.Second, time.Millisecond)
	lc.RequireStop()
}
