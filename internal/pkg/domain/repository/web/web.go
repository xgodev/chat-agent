// Package web is the contract of the web channel's conversations and uploads.
package web

import (
	"context"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

// Repository keeps the web conversations, their messages and the uploaded files.
//
// Every error is a NotFound error (errors.IsNotFound) for what does not exist, a
// ServiceUnavailable error when the store fails.
type Repository interface {
	// Conversations returns the conversations of user, the most recently updated first.
	Conversations(ctx context.Context, user string) ([]entity.WebConversation, error)
	// Create stores conversation, empty, as user's.
	Create(ctx context.Context, user string, conversation entity.WebConversation) error
	// Owner returns the email of whoever owns conversation.
	Owner(ctx context.Context, conversation string) (string, error)
	// Messages returns the messages of conversation, oldest first.
	Messages(ctx context.Context, conversation string) ([]entity.WebMessage, error)
	// Add appends message to its conversation, which becomes the most recently updated.
	Add(ctx context.Context, message entity.WebMessage) error
	// Replace replaces the content of the message with the ID of message in its conversation,
	// keeping its author and creation time, and returns it as stored.
	Replace(ctx context.Context, message entity.WebMessage) (entity.WebMessage, error)
	// Delete forgets conversation and its messages.
	Delete(ctx context.Context, conversation string) error
	// PutUpload stores content as upload.
	PutUpload(ctx context.Context, upload entity.Upload, content []byte) error
	// Upload returns the upload with id and its content.
	Upload(ctx context.Context, id string) (entity.Upload, []byte, error)
}
