// Package queue is the contract of the learning queue: the items where the agent records what
// it must learn (skill knowledge, how to answer, problems of the bot).
package queue

import "context"

// Requested signs each request saved in an item (%s: the asking user's email); the notice of a
// closed item reads who asked back from it.
const Requested = "Requested by %s in the chat."

// Item is a search hit.
type Item struct {
	// IID is the item number.
	IID int `json:"iid"`
	// State is opened or closed.
	State string `json:"state"`
	// Title is the item title.
	Title string `json:"title"`
}

// Closed is a closed item of the queue.
type Closed struct {
	// IID is the item number.
	IID int
	// Title is the item title.
	Title string
	// ClosedAt is when it was closed (RFC 3339).
	ClosedAt string
	// Description is the item text.
	Description string
	// Closer is the name of who closed it, empty when the host does not say.
	Closer string
	// Moved is true when it was moved to another project.
	Moved bool
}

// Queue is the learning queue, written with the bot's own token, never the asking user's.
// Every method returns a ServiceUnavailable error when the host refuses or cannot be reached.
type Queue interface {
	// Link returns the page of item iid.
	Link(iid int) string
	// Search returns the open and closed items matching terms.
	Search(ctx context.Context, terms string) ([]Item, error)
	// ClosedSince returns the closed items updated after the RFC 3339 time after, oldest
	// update first.
	ClosedSince(ctx context.Context, after string) ([]Closed, error)
	// Comments returns the comment texts of iid, oldest first, without the host's own notes.
	Comments(ctx context.Context, iid int) ([]string, error)
	// Open opens an item and returns its number.
	Open(ctx context.Context, title, description string) (int, error)
	// Comment adds text to item iid.
	Comment(ctx context.Context, iid int, text string) error
}
