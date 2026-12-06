// Package publisher is the contract of where the answer's images and files go.
package publisher

import "context"

// Publisher stores the answer's images and files so the chat can reach them by link.
type Publisher interface {
	// Image stores png for user and returns an HTTPS link.
	Image(ctx context.Context, user string, png []byte) (string, error)
	// File stores the file name for user and returns an HTTPS link.
	File(ctx context.Context, user, name string, content []byte) (string, error)
}
