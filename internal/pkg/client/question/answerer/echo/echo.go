// Package echo answers without an AI, for a local run: it says which AI and model would
// answer and repeats the question.
package echo

import (
	"context"
	"fmt"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer"
)

type service struct{}

// New returns the echo answerer.
func New() answerer.Answerer {
	return service{}
}

// Ask repeats the question, keeping the session.
func (service) Ask(_ context.Context, question entity.Question) (entity.Answer, error) {
	text := fmt.Sprintf("%s (%s) would answer: %s", question.Command.IA, question.Command.Model, question.Text)
	return entity.Answer{Text: text, Session: question.Session}, nil
}
