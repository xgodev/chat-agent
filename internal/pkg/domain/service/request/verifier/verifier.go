// Package verifier is the contract of the check that a request comes from the chat.
package verifier

import "context"

// Verifier checks the Authorization header of a chat event.
type Verifier interface {
	// Verify returns an Unauthorized error (errors.IsUnauthorized) when authorization is not
	// the chat's.
	Verify(ctx context.Context, authorization string) error
}
