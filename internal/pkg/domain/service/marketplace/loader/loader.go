// Package loader provides the marketplace copy the agents read: a fixed folder, or a git clone
// kept fresh in the background together with the plugins its plugins depend on.
package loader

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/boost/wrapper/log"
	"go.uber.org/fx"

	"github.com/xgodev/chat-agent/internal/pkg/client/question/answerer/agent"
	"github.com/xgodev/chat-agent/internal/pkg/datastore/marketplace/git"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/marketplace/installer"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/marketplace/refresher"
)

// cliTimeout bounds one `claude plugin` command, which fetches from the plugin's git host.
const cliTimeout = 5 * time.Minute

// Options say where the tenant's marketplace comes from.
// @Config
type Options struct {
	Root         string        `default:"" desc:"a fixed folder of the tenant's marketplace; wins over the URL"`
	URL          string        `default:"" desc:"the git repository the marketplace is cloned from, on any git host"`
	Ref          string        `default:"main" desc:"the branch of the marketplace that is loaded"`
	Token        string        `default:"" desc:"a read token of a private marketplace repository"`
	Directory    string        `default:"/tmp/marketplace" desc:"where the clones of the marketplace are kept"`
	RefreshEvery time.Duration `default:"5m" desc:"how often the marketplace and its dependency plugins are refreshed"`
}

// run runs the agent's CLI (agent.Run); a variable so a test can replace it.
var run agent.Runner = agent.Run

// Provide provides the marketplace copy. With a URL, the tenant's marketplace is downloaded
// before the bot serves; the dependency plugins are installed right after, in the background,
// and everything is refreshed every o.RefreshEvery until the app stops.
// @Provide(index=0)
func Provide(lc fx.Lifecycle, o *Options, command *entity.Command, program *agent.Options) *refresher.Loaded {
	if o.Root != "" || o.URL == "" {
		root := o.Root
		return &refresher.Loaded{Root: func() string { return root }}
	}
	clone := git.New(o.Directory, o.URL, o.Ref, o.Token)
	loaded := &refresher.Loaded{Root: clone.Root, Refresher: clone}
	download := clone.Refresh
	if program.Program != "" {
		plugins := installer.New(clone, command.DependencyMarketplaces, command.WholeMarketplaces, cli(program.Program))
		loaded.Installed, loaded.Refresher, download = plugins.Installed, plugins, plugins.Download
	}
	background, cancel := context.WithCancel(context.Background())
	var done sync.WaitGroup
	lc.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			commit, err := download(ctx)
			if err != nil {
				return err
			}
			log.FromContext(ctx).Infof("marketplace at %s", commit)
			done.Add(1)
			go func() {
				defer done.Done()
				keepFresh(background, loaded.Refresher, o.RefreshEvery)
			}()
			return nil
		},
		OnStop: func(context.Context) error {
			cancel()
			done.Wait()
			return nil
		},
	})
	return loaded
}

// keepFresh refreshes now (installing the dependency plugins), then every period until ctx
// ends; a failed refresh is logged and the old copy stays.
func keepFresh(ctx context.Context, plugins refresher.Refresher, period time.Duration) {
	ticker := time.NewTicker(period)
	defer ticker.Stop()
	for {
		commit, err := plugins.Refresh(ctx)
		if err != nil {
			log.FromContext(ctx).WithError(err).Errorf("marketplace refresh failed")
		} else {
			log.FromContext(ctx).Infof("marketplace at %s", commit)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// cli runs `claude <args>` through the agent session program, so the plugins land in the
// config the questions' CLI reads.
func cli(program string) installer.CLI {
	return func(ctx context.Context, args []string) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, cliTimeout)
		defer cancel()
		var stdout strings.Builder
		code, stderr, err := run(ctx, program, args, nil, func(line string) {
			stdout.WriteString(line + "\n")
		})
		command := "claude " + strings.Join(args, " ")
		if err != nil {
			return "", errors.NewServiceUnavailable(err, command)
		}
		if code != 0 {
			output := strings.TrimSpace(stderr)
			if output == "" {
				output = strings.TrimSpace(stdout.String())
			}
			if len(output) > 500 {
				output = output[len(output)-500:]
			}
			return "", errors.Internalf("%s: %s", command, output)
		}
		return stdout.String(), nil
	}
}
