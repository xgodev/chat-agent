// Package timed caps how long one question may run.
//
// Ending the question's context ends the AI's CLI process, so a question that scans too much
// data does not hold a slot forever.
package timed

import (
	"context"
	"fmt"
	"time"

	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer"
)

// TimeoutReply is what the user sees when the question ran out of time (%s: the limit).
const TimeoutReply = "the question ran past %s without finishing." +
	" Try to narrow it: period, environment or service."

type service struct {
	inner answerer.Answerer
	limit time.Duration
}

// New returns the answerer that stops inner after limit.
func New(inner answerer.Answerer, limit time.Duration) answerer.Answerer {
	return &service{inner: inner, limit: limit}
}

// Ask answers through inner, or fails with a Timeout error (errors.IsTimeout) once the limit
// has passed.
func (s *service) Ask(ctx context.Context, question entity.Question) (entity.Answer, error) {
	ctx, cancel := context.WithTimeout(ctx, s.limit)
	defer cancel()
	answer, err := s.inner.Ask(ctx, question)
	if err != nil && ctx.Err() == context.DeadlineExceeded {
		return entity.Answer{}, errors.NewTimeout(nil, fmt.Sprintf(TimeoutReply, Duration(s.limit)))
	}
	return answer, err
}

// Duration writes d as the user reads it: 2h, 30 min or 90s.
func Duration(d time.Duration) string {
	switch {
	case d >= time.Hour && d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d >= time.Minute && d%time.Minute == 0:
		return fmt.Sprintf("%d min", d/time.Minute)
	}
	return fmt.Sprintf("%gs", d.Seconds())
}
