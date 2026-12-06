// Package credential is the contract of each user's tokens.
package credential

import "context"

// Repository keeps each user's tokens, keyed by Chat email and credential kind (claude,
// gitlab). It also keeps the user's choices (ia, model) and the bot's own records (webhook, dm).
type Repository interface {
	// Get returns the kind token of user, a NotFound error (errors.IsNotFound) when never
	// saved, a ServiceUnavailable error when the store fails.
	Get(ctx context.Context, user, kind string) (string, error)
	// Save stores token as the kind credential of user, a ServiceUnavailable error when the
	// store fails.
	Save(ctx context.Context, user, kind, token string) error
}
