// Package indexer provides the docs index of the indexer app, kept on the newest marketplace
// commit in the background.
package indexer

import (
	"context"
	"sync"
	"time"

	"github.com/xgodev/boost/model/errors"
	"go.uber.org/fx"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs/index"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/marketplace/refresher"
)

// Options say where the vectors are kept and how often a new commit is looked for.
// @Config
type Options struct {
	Directory  string        `default:"/var/lib/chat-agent/docs" desc:"where the indexer keeps the vectors (a volume, so a restart embeds only what is new)"`
	CheckEvery time.Duration `default:"1m" desc:"how often the indexer looks for a new marketplace commit to index"`
}

// Provide provides the index of the tenant's DocsPath and indexes it from the start of the app
// until it stops; a NotValid error when the tenant has no DocsPath.
// @Provide(index=0)
func Provide(lc fx.Lifecycle, o *Options, command *entity.Command, loaded *refresher.Loaded,
	embed docs.Embedder) (*index.Index, error) {
	if command.DocsPath == "" {
		return nil, errors.NewNotValid(nil, "the indexer needs a docs path in the tenant config")
	}
	built := index.New(embed, o.Directory, command.DocsPath, index.Checkpoint)
	background, cancel := context.WithCancel(context.Background())
	var done sync.WaitGroup
	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			done.Add(1)
			go func() {
				defer done.Done()
				index.Keep(background, built, loaded.Root, o.CheckEvery)
			}()
			return nil
		},
		OnStop: func(context.Context) error {
			cancel()
			done.Wait()
			return nil
		},
	})
	return built, nil
}
