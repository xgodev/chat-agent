// Package authorizer is the contract of the browser link that grants an oauth credential.
package authorizer

import "context"

// Authorizer makes the browser link with which a user grants an oauth credential.
type Authorizer interface {
	// Link returns the authorization link of the kind credential only user can complete; a
	// ServiceUnavailable error when the store fails.
	Link(ctx context.Context, user, kind string) (string, error)
}
