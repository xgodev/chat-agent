// Package conversation is the contract of each user's subjects.
package conversation

import (
	"context"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

// Repository keeps each user's subjects (a Chat thread, or direct) between questions.
type Repository interface {
	// Load returns subject of user, a NotFound error (errors.IsNotFound) when never saved, a
	// ServiceUnavailable error when the store fails.
	Load(ctx context.Context, user, subject string) (*entity.Saved, error)
	// Save stores session (with its transcript) as subject, stamped with the current time; a
	// ServiceUnavailable error when the store fails.
	Save(ctx context.Context, user, subject string, session entity.Session) error
	// Drop forgets subject, saved or not; a ServiceUnavailable error when the store fails.
	Drop(ctx context.Context, user, subject string) error
}
