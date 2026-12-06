// Package replier is the contract of the bot's own chat messages.
package replier

import (
	"context"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

// Replier posts and edits the bot's own chat messages.
type Replier interface {
	// Post posts text in thread of space (a new message when thread is empty), with buttons
	// under it, and returns the message name.
	Post(ctx context.Context, space, thread, text string, buttons []entity.Button) (string, error)
	// Update replaces the content of message, posted by Post.
	Update(ctx context.Context, message string, update entity.Update) error
}
