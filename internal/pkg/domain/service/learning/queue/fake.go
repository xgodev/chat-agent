package queue

import (
	"context"
	"fmt"
)

// Fake is a Queue in memory for tests: Err fails every call.
type Fake struct {
	// Found is what Search returns.
	Found []Item
	// Closed is what ClosedSince returns.
	Closed []Closed
	// Notes are the comments by item.
	Notes map[int][]string
	// Opened are the items opened, by number.
	Opened map[int][2]string
	// Searched are the terms searched.
	Searched []string
	// Afters are the times ClosedSince was called with.
	Afters []string
	// Err fails every call; CommentsErr fails only Comments.
	Err, CommentsErr error
}

// Link returns q/<iid>.
func (f *Fake) Link(iid int) string { return fmt.Sprintf("https://q/%d", iid) }

// Search records terms and returns Found.
func (f *Fake) Search(_ context.Context, terms string) ([]Item, error) {
	f.Searched = append(f.Searched, terms)
	return f.Found, f.Err
}

// ClosedSince records after and returns Closed.
func (f *Fake) ClosedSince(_ context.Context, after string) ([]Closed, error) {
	f.Afters = append(f.Afters, after)
	return f.Closed, f.Err
}

// Comments returns the Notes of iid.
func (f *Fake) Comments(_ context.Context, iid int) ([]string, error) {
	if f.CommentsErr != nil {
		return nil, f.CommentsErr
	}
	return f.Notes[iid], f.Err
}

// Open adds an item numbered after the ones opened.
func (f *Fake) Open(_ context.Context, title, description string) (int, error) {
	if f.Err != nil {
		return 0, f.Err
	}
	if f.Opened == nil {
		f.Opened = map[int][2]string{}
	}
	iid := len(f.Opened) + 1
	f.Opened[iid] = [2]string{title, description}
	return iid, nil
}

// Comment adds text to the Notes of iid.
func (f *Fake) Comment(_ context.Context, iid int, text string) error {
	if f.Err != nil {
		return f.Err
	}
	if f.Notes == nil {
		f.Notes = map[int][]string{}
	}
	f.Notes[iid] = append(f.Notes[iid], text)
	return nil
}
