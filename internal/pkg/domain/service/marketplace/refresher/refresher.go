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

// Loaded is the marketplace copy the agents read.
type Loaded struct {
	// Root returns the folder of the version loaded now.
	Root func() string
	// Installed returns the folders of the plugins of other marketplaces installed in the
	// agent's config, nil for none.
	Installed func() []string
	// Refresher refreshes the copy; nil when it is a fixed folder.
	Refresher Refresher
}
