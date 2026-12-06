// Package routed sends each question to the answerer of the AI it runs on.
package routed

import (
	"context"

	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer"
)

type service struct {
	answerers map[string]answerer.Answerer
}

// New returns the answerer that answers through answerers[question.Command.IA].
func New(answerers map[string]answerer.Answerer) answerer.Answerer {
	return &service{answerers: answerers}
}

// Ask answers through the answerer of the question's AI. An AI the bot knows but has no
// answerer for yet fails with a NotImplemented error, which the user sees as the reason there
// is no answer.
func (s *service) Ask(ctx context.Context, question entity.Question) (entity.Answer, error) {
	inner, ok := s.answerers[question.Command.IA]
	if !ok {
		return entity.Answer{}, errors.NewNotImplemented(nil,
			"the AI "+question.Command.IA+" is not turned on yet")
	}
	return inner.Ask(ctx, question)
}
