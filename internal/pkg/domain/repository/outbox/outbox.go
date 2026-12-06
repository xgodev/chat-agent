// Package outbox is the contract of the messages the bot posted outside an answer.
package outbox

import "context"

// Repository keeps the messages the bot posted in a chat outside an answer (webhook, a message
// sent on someone's behalf, a notice) until the next question there reads them.
type Repository interface {
	// Add keeps text as posted in space; a ServiceUnavailable error when the store fails.
	Add(ctx context.Context, space, text string) error
	// Take returns what was kept for space, oldest first, and forgets it; a
	// ServiceUnavailable error when the store fails.
	Take(ctx context.Context, space string) ([]string, error)
}
