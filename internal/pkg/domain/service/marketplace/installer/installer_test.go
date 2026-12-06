package installer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"
)

type fakeInner struct {
	root   string
	commit string
	err    error
}

func (f *fakeInner) Root() string { return f.root }

func (f *fakeInner) Refresh(context.Context) (string, error) { return f.commit, f.err }

// fakeCLI answers by command and records every call.
type fakeCLI struct {
	calls   []string
	answers map[string]string
	fail    string
}

func (c *fakeCLI) run(_ context.Context, args []string) (string, error) {
	call := strings.Join(args, " ")
	c.calls = append(c.calls, call)
	if c.fail != "" && strings.HasPrefix(call, c.fail) {
		return "", errors.Internalf("claude %s failed", call)
	}
	return c.answers[call], nil
}

const (
	marketList = "plugin marketplace list --json"
	pluginList = "plugin list --available --json"
)

// market writes a marketplace "own" with one plugin depending on deps.
func market(t *testing.T, deps string) string {
	root := t.TempDir()
	write := func(path, content string) {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, path), []byte(content), 0o600))
	}
	write(".claude-plugin/marketplace.json", `{"name": "own", "plugins": [{"source": "./a"}]}`)
	write("a/.claude-plugin/plugin.json", `{"name": "a", "dependencies": `+deps+`}`)
	return root
}

var sources = map[string]string{"sp": "obra/superpowers", "dev": "xgodev/marketplace", "unused": "x/y"}

func TestRefresh(t *testing.T) {
	inner := &fakeInner{root: market(t, `[{"name": "brain", "marketplace": "sp"}, {"name": "go", "marketplace": "dev"},
		{"name": "gone", "marketplace": "dev"}, {"name": "b"}, {"name": "c", "marketplace": "nowhere"}]`), commit: "abc"}
	cli := &fakeCLI{answers: map[string]string{
		marketList: `[{"name": "dev", "repo": "xgodev/old"}, {"name": "sp", "repo": "obra/superpowers"}]`,
		pluginList: `{"installed": [{"id": "go@dev", "scope": "user", "installPath": "/p/go"},
			{"id": "brain@sp", "scope": "user", "installPath": "/p/brain"},
			{"id": "lint@dev", "scope": "project", "installPath": "/p/lint"}],
			"available": [{"pluginId": "go@dev"}, {"pluginId": "docs@dev"}]}`}}
	i := New(inner, sources, []string{"dev", "nothing"}, cli.run)
	assert.Equal(t, inner.root, i.Root())
	commit, err := i.Refresh(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "abc", commit)
	assert.Equal(t, []string{
		marketList, "plugin marketplace remove dev",
		"plugin marketplace add obra/superpowers", "plugin marketplace add xgodev/marketplace",
		"plugin marketplace update", pluginList,
		"plugin install brain@sp", "plugin update brain@sp",
		"plugin install go@dev", "plugin update go@dev", "plugin install lint@dev", "plugin update lint@dev",
		"plugin install docs@dev", "plugin update docs@dev", pluginList,
	}, cli.calls)
	assert.Equal(t, []string{"/p/go"}, i.Installed())

	commit, err = i.Download(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "abc", commit)
}

func TestNothingToInstall(t *testing.T) {
	cli := &fakeCLI{}
	i := New(&fakeInner{root: market(t, `[]`)}, sources, nil, cli.run)
	_, err := i.Refresh(context.Background())
	require.NoError(t, err)
	assert.Empty(t, cli.calls)
	assert.Nil(t, i.Installed())
}

func TestInnerFails(t *testing.T) {
	i := New(&fakeInner{err: errors.ServiceUnavailablef("git down")}, sources, nil, (&fakeCLI{}).run)
	_, err := i.Refresh(context.Background())
	assert.ErrorContains(t, err, "git down")
}

func TestInstallFailures(t *testing.T) {
	ctx := context.Background()
	bad := &fakeInner{root: t.TempDir()}
	assert.Error(t, New(bad, sources, nil, (&fakeCLI{}).run).install(ctx, bad.root))

	deps := `[{"name": "brain", "marketplace": "sp"}]`
	listed := `{"installed": [], "available": [{"pluginId": "x@dev"}]}`
	for _, fail := range []string{marketList, "plugin marketplace remove", "plugin marketplace add",
		"plugin marketplace update", pluginList, "plugin install", "plugin update"} {
		cli := &fakeCLI{fail: fail, answers: map[string]string{marketList: `[{"name": "sp", "repo": "old"}]`, pluginList: listed}}
		i := New(&fakeInner{}, sources, []string{"dev"}, cli.run)
		root := market(t, deps)
		assert.ErrorContains(t, i.install(ctx, root), "failed", fail)
		commit, err := New(&fakeInner{root: root, commit: "c"}, sources, []string{"dev"}, cli.run).Refresh(ctx)
		require.NoError(t, err, "a failed install is logged")
		assert.Equal(t, "c", commit)
	}

	for answers, want := range map[[2]string]string{
		{"nope", listed}: "claude plugin marketplace list --json",
		{"[]", "nope"}:   "claude plugin list --available --json",
	} {
		cli := &fakeCLI{answers: map[string]string{marketList: answers[0], pluginList: answers[1]}}
		err := New(&fakeInner{}, sources, []string{"dev"}, cli.run).install(ctx, market(t, deps))
		assert.True(t, errors.IsServiceUnavailable(err), want)
		assert.ErrorContains(t, err, want)
	}

	// the last listing fails only after the installs
	cli := &fakeCLI{answers: map[string]string{marketList: "[]", pluginList: listed}}
	calls := 0
	run := func(ctx context.Context, args []string) (string, error) {
		if strings.Join(args, " ") == pluginList {
			if calls++; calls == 2 {
				return "", errors.Internalf("second listing failed")
			}
		}
		return cli.run(ctx, args)
	}
	err := New(&fakeInner{}, sources, []string{"dev"}, run).install(ctx, market(t, deps))
	assert.ErrorContains(t, err, "second listing failed")
}

func TestUnknownSource(t *testing.T) {
	err := New(&fakeInner{}, sources, nil, (&fakeCLI{answers: map[string]string{marketList: "[]"}}).run).
		install(context.Background(), market(t, `[{"name": "c", "marketplace": "nowhere"}, {"name": "d", "marketplace": "else"}]`))
	assert.True(t, errors.IsNotFound(err))
	assert.EqualError(t, err, "marketplace without a known source: c@nowhere, d@else")
}
