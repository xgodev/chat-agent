// Package refresher is the contract of the local copy of the marketplace.
package refresher

import "context"

// Refresher is the local copy of the marketplace the agent reads skills from.
type Refresher interface {
	// Root returns the folder of the version loaded now; a later refresh never changes its
	// contents.
	Root() string
	// Refresh loads the latest version and returns its commit.
	Refresh(ctx context.Context) (string, error)
}
