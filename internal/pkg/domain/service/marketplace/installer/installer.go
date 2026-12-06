// Package installer keeps the plugins the tenant's plugins depend on installed in the config
// of the Claude CLI itself.
package installer

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/boost/wrapper/log"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/marketplace/plugins"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/marketplace/refresher"
)

// CLI runs `claude <args>` as the agent user and returns what it printed; an error when it
// fails.
type CLI func(ctx context.Context, args []string) (string, error)

// Installer is the tenant's marketplace plus the plugins its plugins depend on.
//
// Each tenant plugin declares, in the dependencies of its plugin.json, plugins of other
// marketplaces; the CLI turns off a plugin whose dependency is not installed in its config. On
// every refresh the declared list is read again from the loaded copy, so a new plugin brings
// its dependencies with it, and each one is installed (user scope) and updated. Sources maps a
// marketplace name to what `claude plugin marketplace add` takes. Of each whole marketplace,
// every plugin it lists is installed, declared or not. A failure there is logged and the
// plugins already installed stay.
type Installer struct {
	inner     refresher.Refresher
	sources   map[string]string
	whole     []string
	cli       CLI
	mu        sync.Mutex
	installed []string
}

// New returns the installer over inner; whole keeps only the marketplaces sources knows.
func New(inner refresher.Refresher, sources map[string]string, whole []string, cli CLI) *Installer {
	i := &Installer{inner: inner, sources: sources, cli: cli}
	for _, name := range whole {
		if _, ok := sources[name]; ok {
			i.whole = append(i.whole, name)
		}
	}
	return i
}

// Root returns the folder of the tenant's marketplace loaded now.
func (i *Installer) Root() string {
	return i.inner.Root()
}

// Installed returns the folders of the whole marketplaces' plugins installed by the last
// refresh (in the agent's config): the Gemini questions link their skills.
func (i *Installer) Installed() []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return slices.Clone(i.installed)
}

// Download loads only the tenant's marketplace. Installing the dependencies runs the CLI a
// dozen times and takes minutes: at startup it would hold the server past the liveness probe,
// so the bot serves after this and Refresh installs them in the background.
func (i *Installer) Download(ctx context.Context) (string, error) {
	return i.inner.Refresh(ctx)
}

// Refresh refreshes the marketplace, then installs and updates every declared dependency. One
// refresh at a time: two would run the CLI on the same config at once.
func (i *Installer) Refresh(ctx context.Context) (string, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	commit, err := i.inner.Refresh(ctx)
	if err != nil {
		return "", err
	}
	if err := i.install(ctx, i.inner.Root()); err != nil {
		log.FromContext(ctx).WithError(err).Errorf("dependency plugins refresh failed")
	}
	return commit, nil
}

// listing is what `claude plugin list --available --json` prints.
type listing struct {
	Installed []struct {
		ID          string `json:"id"`
		Scope       string `json:"scope"`
		InstallPath string `json:"installPath"`
	} `json:"installed"`
	Available []struct {
		PluginID string `json:"pluginId"`
	} `json:"available"`
}

func (i *Installer) install(ctx context.Context, root string) error {
	declared, err := plugins.Dependencies(root)
	if err != nil {
		return err
	}
	var known, unknown []plugins.Dependency
	for _, dependency := range declared {
		if _, ok := i.sources[dependency.Marketplace]; ok {
			known = append(known, dependency)
		} else {
			unknown = append(unknown, dependency)
		}
	}
	var marketplaces []string
	for _, dependency := range known {
		marketplaces = appendOnce(marketplaces, dependency.Marketplace)
	}
	for _, name := range i.whole {
		marketplaces = appendOnce(marketplaces, name)
	}
	if len(marketplaces) > 0 {
		if err := i.replaceMoved(ctx, marketplaces); err != nil {
			return err
		}
		for _, name := range marketplaces {
			if _, err := i.cli(ctx, []string{"plugin", "marketplace", "add", i.sources[name]}); err != nil {
				return err
			}
		}
		if _, err := i.cli(ctx, []string{"plugin", "marketplace", "update"}); err != nil {
			return err
		}
	}
	whole, err := i.wholePlugins(ctx)
	if err != nil {
		return err
	}
	var refs, missing []string
	for _, dependency := range known {
		switch {
		case !slices.Contains(i.whole, dependency.Marketplace):
			refs = append(refs, dependency.Ref())
		case !slices.Contains(whole, dependency.Ref()):
			missing = append(missing, dependency.Ref())
		}
	}
	if len(missing) > 0 {
		log.FromContext(ctx).Warnf("dependency outside the marketplace (all of its plugins are installed): %s",
			strings.Join(missing, ", "))
	}
	for _, ref := range append(refs, whole...) {
		if _, err := i.cli(ctx, []string{"plugin", "install", ref}); err != nil {
			return err
		}
		if _, err := i.cli(ctx, []string{"plugin", "update", ref}); err != nil {
			return err
		}
	}
	if len(i.whole) > 0 {
		list, err := i.listing(ctx)
		if err != nil {
			return err
		}
		i.installed = nil
		for _, plugin := range list.Installed {
			if plugin.Scope == "user" && slices.Contains(i.whole, marketplace(plugin.ID)) {
				i.installed = append(i.installed, plugin.InstallPath)
			}
		}
	}
	if len(unknown) > 0 {
		var names []string
		for _, dependency := range unknown {
			names = append(names, dependency.Ref())
		}
		return errors.NewNotFound(nil, "marketplace without a known source: "+strings.Join(names, ", "))
	}
	return nil
}

// replaceMoved removes each marketplace the config has from another source: the CLI refuses to
// add it again from the new one.
func (i *Installer) replaceMoved(ctx context.Context, marketplaces []string) error {
	output, err := i.cli(ctx, []string{"plugin", "marketplace", "list", "--json"})
	if err != nil {
		return err
	}
	var added []struct {
		Name string `json:"name"`
		Repo string `json:"repo"`
	}
	if err := json.Unmarshal([]byte(output), &added); err != nil {
		return errors.NewServiceUnavailable(err, "claude plugin marketplace list --json")
	}
	for _, name := range marketplaces {
		for _, entry := range added {
			if entry.Name == name && entry.Repo != i.sources[name] {
				if _, err := i.cli(ctx, []string{"plugin", "marketplace", "remove", name}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// wholePlugins returns name@marketplace of every plugin the whole marketplaces list.
func (i *Installer) wholePlugins(ctx context.Context) ([]string, error) {
	if len(i.whole) == 0 {
		return nil, nil
	}
	list, err := i.listing(ctx)
	if err != nil {
		return nil, err
	}
	var refs, found []string
	for _, plugin := range list.Installed {
		refs = append(refs, plugin.ID)
	}
	for _, plugin := range list.Available {
		refs = append(refs, plugin.PluginID)
	}
	for _, ref := range refs {
		if slices.Contains(i.whole, marketplace(ref)) {
			found = appendOnce(found, ref)
		}
	}
	return found, nil
}

// listing returns {installed, available}; without --available the CLI prints only the
// installed list.
func (i *Installer) listing(ctx context.Context) (listing, error) {
	var list listing
	output, err := i.cli(ctx, []string{"plugin", "list", "--available", "--json"})
	if err != nil {
		return list, err
	}
	if err := json.Unmarshal([]byte(output), &list); err != nil {
		return list, errors.NewServiceUnavailable(err, "claude plugin list --available --json")
	}
	return list, nil
}

func marketplace(ref string) string {
	return ref[strings.LastIndex(ref, "@")+1:]
}

func appendOnce(list []string, item string) []string {
	if slices.Contains(list, item) {
		return list
	}
	return append(list, item)
}
