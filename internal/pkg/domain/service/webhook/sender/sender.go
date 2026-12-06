// Package sender is the contract of the messages other systems send through the bot to a
// person or a group.
package sender

import "context"

// Sender issues and revokes system tokens and posts what a system sends.
type Sender interface {
	// Issue stores a new token for system and returns it: a BadRequest error
	// (errors.IsBadRequest) when the system name is invalid, a ServiceUnavailable error when
	// the store fails.
	Issue(ctx context.Context, system, creator string) (string, error)
	// Revoke makes every token of system invalid, with the errors of Issue.
	Revoke(ctx context.Context, system, by string) error
	// Send posts text from the system of token as a new message to to (spaces/... or an
	// email) and returns its name: Unauthorized when the token is not valid, NotValid when
	// to or text are, NotFound when the person never talked to the bot in private,
	// ServiceUnavailable when the store fails, Internal when the chat refused the message.
	Send(ctx context.Context, token, to, text string) (string, error)
	// Forward posts text to to for requester, who asked the bot in the chat, signed with
	// their name so it never reads as the bot's own; the errors of Send but Unauthorized.
	Forward(ctx context.Context, requester, to, text string) (string, error)
	// RememberDM records space as the direct message space of user; a store failure only
	// goes to the log.
	RememberDM(ctx context.Context, user, space string)
}
