// Package git keeps the tenant's marketplace cloned from its git repository, on any git host.
package git

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/xgodev/boost/model/errors"
)

// staging is the folder a clone is made in before it gets its commit's name.
const staging = ".clone.tmp"

// AuthHeader is the HTTP header that hands token to the git host (GitHub, GitLab and others);
// hosts that take an access token as the password ignore the user name.
func AuthHeader(token string) string {
	return "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
}

// Git keeps one folder per commit under a base folder and points Root at the newest.
//
// A refresh clones the new commit into its own folder and only then swaps the pointer, so a
// question that already read Root keeps reading an untouched folder. Folders older than the
// previous version are deleted. The token travels in an HTTP header set through git's
// environment, never in the URL, a command line, the folder or an error.
type Git struct {
	base, url, ref, token string
	mu                    sync.Mutex
	loaded                []string
	// run runs one git command (g.exec); a field so a test can fail one.
	run func(ctx context.Context, action string, args ...string) (string, error)
}

// New returns the copy of ref of the repository at url, kept under base; token is empty for a
// public repository.
func New(base, url, ref, token string) *Git {
	g := &Git{base: base, url: url, ref: ref, token: token}
	g.run = g.exec
	return g
}

// Root returns the folder of the loaded commit, empty before the first refresh.
func (g *Git) Root() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.loaded) == 0 {
		return ""
	}
	return filepath.Join(g.base, g.loaded[len(g.loaded)-1])
}

// Refresh clones the head of the ref when it changed and returns the loaded commit.
func (g *Git) Refresh(ctx context.Context) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	commit, err := g.head(ctx)
	if err != nil {
		return "", err
	}
	if len(g.loaded) > 0 && g.loaded[len(g.loaded)-1] == commit {
		return commit, nil
	}
	if info, err := os.Stat(filepath.Join(g.base, commit)); err != nil || !info.IsDir() {
		if commit, err = g.clone(ctx); err != nil {
			return "", err
		}
	}
	g.loaded = append(g.loaded, commit)
	if len(g.loaded) > 2 {
		g.loaded = g.loaded[len(g.loaded)-2:]
	}
	g.prune()
	return commit, nil
}

func (g *Git) exec(ctx context.Context, action string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, "git", append([]string{action}, args...)...) //nolint:gosec // reason: runs git
	command.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if g.token != "" {
		// In the environment, not in -c: other users read command lines, not this.
		command.Env = append(command.Env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader",
			"GIT_CONFIG_VALUE_0="+AuthHeader(g.token))
	}
	var stdout, stderr strings.Builder
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		return "", errors.ServiceUnavailablef("git %s failed: %s", action, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func (g *Git) head(ctx context.Context) (string, error) {
	output, err := g.run(ctx, "ls-remote", g.url, "refs/heads/"+g.ref)
	if err != nil {
		return "", err
	}
	fields := strings.Fields(output)
	if len(fields) == 0 {
		return "", errors.NotFoundf("ref %s in the marketplace", g.ref)
	}
	return fields[0], nil
}

func (g *Git) clone(ctx context.Context) (string, error) {
	folder := filepath.Join(g.base, staging)
	if err := os.MkdirAll(g.base, 0o755); err != nil {
		return "", errors.NewServiceUnavailable(err, "marketplace folder")
	}
	_ = os.RemoveAll(folder)
	if _, err := g.run(ctx, "clone", "-q", "--depth", "1", "--branch", g.ref, g.url, folder); err != nil {
		return "", err
	}
	output, err := g.run(ctx, "-C", folder, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	commit := strings.TrimSpace(output)
	_ = os.RemoveAll(filepath.Join(folder, ".git"))
	target := filepath.Join(g.base, commit)
	if _, err := os.Stat(target); err == nil {
		return commit, os.RemoveAll(folder)
	}
	return commit, os.Rename(folder, target)
}

// prune deletes every folder that is not a loaded commit.
func (g *Git) prune() {
	entries, _ := os.ReadDir(g.base)
	for _, entry := range entries {
		if !slices.Contains(g.loaded, entry.Name()) {
			_ = os.RemoveAll(filepath.Join(g.base, entry.Name()))
		}
	}
}
