// Package message is the contract of what the bot does with a user message.
package message

import (
	"context"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

// Receiver decides the immediate reply to a user message and, when there is slow work, the
// followup that answers later.
type Receiver interface {
	// Receive returns the reply to request.
	Receive(ctx context.Context, request entity.ChatRequest) entity.Reply
}
