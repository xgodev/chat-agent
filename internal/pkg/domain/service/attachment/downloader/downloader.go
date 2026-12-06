// Package downloader is the contract of the files attached to chat messages.
package downloader

import "context"

// Downloader downloads the files attached to chat messages.
type Downloader interface {
	// Download returns the content of the attachment media resource.
	Download(ctx context.Context, resource string) ([]byte, error)
}
