// Package limited caps how many questions run at once in this process.
//
// Each question is a process of the AI's CLI; the ones beyond the limit wait in arrival order
// for a free slot instead of opening another process. It covers every door, since all
// followups go through here.
package limited

import (
	"context"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer"
)

type service struct {
	inner answerer.Answerer
	slots chan struct{}
}

// New returns the answerer that lets at most limit questions (at least 1) reach inner at the
// same time.
func New(inner answerer.Answerer, limit int) answerer.Answerer {
	return &service{inner: inner, slots: make(chan struct{}, max(limit, 1))}
}

// Ask waits for a free slot, then answers through inner; the slot frees on error too. A
// question whose context ends while waiting fails with that context's error.
func (s *service) Ask(ctx context.Context, question entity.Question) (entity.Answer, error) {
	select {
	case s.slots <- struct{}{}:
	case <-ctx.Done():
		return entity.Answer{}, ctx.Err()
	}
	defer func() { <-s.slots }()
	return s.inner.Ask(ctx, question)
}
