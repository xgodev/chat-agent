// Package answerer is the contract of the agent that answers a question.
package answerer

import (
	"context"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

// Answerer answers a question with the plugin and settings of its command.
type Answerer interface {
	// Ask answers with the asking user's own credentials. With a session, the question
	// continues it (or starts it, when it has no transcript yet). The error, when there is no
	// answer, says why to the user.
	Ask(ctx context.Context, question entity.Question) (entity.Answer, error)
}
