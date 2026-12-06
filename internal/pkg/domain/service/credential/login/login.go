// Package login is the contract of the AI logins made with a link and a pasted code.
package login

import "context"

// Login logs a user into an AI with a link and the code its page shows.
type Login interface {
	// Link returns the login link of user.
	Link(ctx context.Context, user string) (string, error)
	// Exchange returns the credential to save from the pasted code: an Unauthorized error
	// (errors.IsUnauthorized), said to the user, when the code is refused; a
	// ServiceUnavailable error when the provider or the store fails.
	Exchange(ctx context.Context, user, code string) (string, error)
}
