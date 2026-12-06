// Package learned tells each person who asked for a learning item that it was closed, through
// the same chat delivery as the agent's messages.
package learned

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/boost/wrapper/log"

	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/learning/queue"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/webhook/sender"
)

const (
	// Text is the notice (%s: link, title).
	Text = "I learned what you asked: <%s|%s>"
	// UnknownCloser signs the notice when the host does not say who closed the item.
	UnknownCloser = "learning queue"
	// CheckpointUser and CheckpointKind keep, in the credentials store, the close time of the
	// last item told.
	CheckpointUser = "learning-queue"
	// CheckpointKind is the kind of the checkpoint.
	CheckpointKind = "closed-after"
)

// requester reads who asked back from the signature of a request.
var requester = regexp.MustCompile(strings.Replace(regexp.QuoteMeta(queue.Requested), "%s", `(\S+@\S+)`, 1))

// Notice sends Text, plus the closing comment, to everyone who asked for each item closed since
// the last check, signed with who closed it.
//
// The first check only saves the current time, so items closed before the deploy are never
// told. The checkpoint moves after each item, so a failure in the middle never tells the earlier
// items twice.
type Notice struct {
	items   queue.Queue
	webhook sender.Sender
	store   credential.Repository
	now     func() time.Time
}

// New returns the notice.
func New(items queue.Queue, webhook sender.Sender, store credential.Repository, now func() time.Time) *Notice {
	return &Notice{items: items, webhook: webhook, store: store, now: now}
}

// Check tells the items closed since the checkpoint; failures only go to the log.
func (n *Notice) Check(ctx context.Context) {
	if err := n.check(ctx); err != nil {
		log.FromContext(ctx).WithError(err).Warnf("learned check failed")
	}
}

func (n *Notice) check(ctx context.Context) error {
	after, err := n.store.Get(ctx, CheckpointUser, CheckpointKind)
	if errors.IsNotFound(err) {
		return n.save(ctx, n.now().UTC().Format(time.RFC3339Nano))
	}
	if err != nil {
		return err
	}
	since, err := time.Parse(time.RFC3339Nano, after)
	if err != nil {
		return errors.NewNotValid(err, "the learning checkpoint is not a time")
	}
	closed, err := n.items.ClosedSince(ctx, after)
	if err != nil {
		return err
	}
	type dated struct {
		item queue.Closed
		at   time.Time
	}
	var told []dated
	for _, item := range closed {
		at, err := time.Parse(time.RFC3339Nano, item.ClosedAt)
		if err == nil && !item.Moved && at.After(since) {
			told = append(told, dated{item, at})
		}
	}
	sort.SliceStable(told, func(i, j int) bool { return told[i].at.Before(told[j].at) })
	for _, each := range told {
		if err := n.tell(ctx, each.item); err != nil {
			return err
		}
		if err := n.save(ctx, each.item.ClosedAt); err != nil {
			return err
		}
	}
	return nil
}

func (n *Notice) tell(ctx context.Context, item queue.Closed) error {
	comments, err := n.items.Comments(ctx, item.IID)
	if err != nil {
		return err
	}
	asked := requesters(append([]string{item.Description}, comments...))
	if len(asked) == 0 {
		return nil
	}
	text := fmt.Sprintf(Text, n.items.Link(item.IID), item.Title)
	var closing []string
	for _, comment := range comments {
		if !requester.MatchString(comment) {
			closing = append(closing, comment)
		}
	}
	if len(closing) > 0 {
		text += "\n\n" + closing[len(closing)-1]
	}
	closer := item.Closer
	if closer == "" {
		closer = UnknownCloser
	}
	for _, to := range asked {
		if _, err := n.webhook.Forward(ctx, closer, to, text); err != nil {
			log.FromContext(ctx).WithError(err).Warnf("learned notice failed iid=%d to=%s", item.IID, to)
		}
	}
	return nil
}

func (n *Notice) save(ctx context.Context, closedAt string) error {
	if err := n.store.Save(ctx, CheckpointUser, CheckpointKind, closedAt); err != nil {
		return err
	}
	log.FromContext(ctx).Infof("learned checkpoint at %s", closedAt)
	return nil
}

// requesters returns who asked, in order of the first request, each once, lowercased.
func requesters(texts []string) []string {
	seen := map[string]bool{}
	var found []string
	for _, text := range texts {
		for _, match := range requester.FindAllStringSubmatch(text, -1) {
			email := strings.ToLower(match[1])
			if !seen[email] {
				seen[email] = true
				found = append(found, email)
			}
		}
	}
	return found
}

// Keep runs check now and then every period, until ctx ends.
func Keep(ctx context.Context, check func(context.Context), period time.Duration) {
	ticker := time.NewTicker(period)
	defer ticker.Stop()
	for {
		check(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
