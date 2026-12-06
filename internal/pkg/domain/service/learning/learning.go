// Package learning turns the learning queue on: the learn MCP server and the notice of closed
// items, both off when the tenant has no queue.
package learning

import (
	"context"
	"strings"
	"sync"
	"time"

	"go.uber.org/fx"

	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/learning/learned"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/learning/queue"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/webhook/sender"
)

// Options say who looks after the queue and how often closed items are looked for.
// @Config
type Options struct {
	Notify     string        `default:"" desc:"comma-separated emails told about each new item of the learning queue"`
	CheckEvery time.Duration `default:"5m" desc:"how often the bot looks for learning items closed since the last look"`
}

// Learning is the queue and who is told about its new items; Queue is nil when it is off.
type Learning struct {
	// Queue is the learning queue, nil when off.
	Queue queue.Queue
	// Notify are the emails told about each new item.
	Notify []string
}

// Provide provides the learning queue and, when it is on, checks for closed items every
// o.CheckEvery in the background until the app stops.
// @Provide(index=0)
func Provide(lc fx.Lifecycle, o *Options, items queue.Queue, webhook sender.Sender,
	store credential.Repository) *Learning {
	var notify []string
	for _, email := range strings.Split(o.Notify, ",") {
		if email = strings.TrimSpace(email); email != "" {
			notify = append(notify, email)
		}
	}
	if items == nil {
		return &Learning{Notify: notify}
	}
	notice := learned.New(items, webhook, store, time.Now)
	background, cancel := context.WithCancel(context.Background())
	var done sync.WaitGroup
	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			done.Add(1)
			go func() {
				defer done.Done()
				learned.Keep(background, notice.Check, o.CheckEvery)
			}()
			return nil
		},
		OnStop: func(context.Context) error {
			cancel()
			done.Wait()
			return nil
		},
	})
	return &Learning{Queue: items, Notify: notify}
}
