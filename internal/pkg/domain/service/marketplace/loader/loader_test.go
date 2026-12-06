package loader

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"
	"go.uber.org/fx/fxtest"

	"github.com/xgodev/chat-agent/internal/pkg/client/question/answerer/agent"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/marketplace/installer"
)

// origin returns the URL of a marketplace repository with one plugin.
func origin(t *testing.T) string {
	dir := t.TempDir()
	write := func(path, content string) {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, path)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, path), []byte(content), 0o600))
	}
	write(".claude-plugin/marketplace.json", `{"name": "own", "plugins": [{"source": "./a"}]}`)
	write("a/.claude-plugin/plugin.json", `{"name": "a", "dependencies": [{"name": "b", "marketplace": "sp"}]}`)
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."},
		{"-c", "user.email=bot@example.com", "-c", "user.name=bot", "commit", "-q", "-m", "one"}} {
		output, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		require.NoError(t, err, string(output))
	}
	return "file://" + dir
}

func TestFixed(t *testing.T) {
	lc := fxtest.NewLifecycle(t)
	loaded := Provide(lc, &Options{Root: "/market", URL: "https://x"}, &entity.Command{}, &agent.Options{})
	assert.Equal(t, "/market", loaded.Root())
	assert.Nil(t, loaded.Refresher)
	assert.Nil(t, loaded.Installed)
	assert.Empty(t, Provide(lc, &Options{}, &entity.Command{}, &agent.Options{}).Root())
}

func TestGitOnly(t *testing.T) {
	lc := fxtest.NewLifecycle(t)
	o := &Options{URL: origin(t), Ref: "main", Directory: t.TempDir(), RefreshEvery: time.Hour}
	loaded := Provide(lc, o, &entity.Command{}, &agent.Options{})
	assert.Empty(t, loaded.Root())
	lc.RequireStart()
	assert.FileExists(t, filepath.Join(loaded.Root(), ".claude-plugin", "marketplace.json"))
	assert.Nil(t, loaded.Installed)
	lc.RequireStop()
}

func TestStartFails(t *testing.T) {
	lc := fxtest.NewLifecycle(t)
	Provide(lc, &Options{URL: "file:///nowhere", Ref: "main", Directory: t.TempDir()}, &entity.Command{}, &agent.Options{})
	assert.ErrorContains(t, lc.Start(context.Background()), "git ls-remote failed")
}

func TestWithPlugins(t *testing.T) {
	var calls atomic.Int32
	run = func(_ context.Context, cli string, args []string, _ map[string]string, line func(string)) (int, string, error) {
		assert.Equal(t, "agent-session", cli)
		calls.Add(1)
		if strings.Join(args, " ") == "plugin marketplace list --json" {
			line("[]")
		}
		return 0, "", nil
	}
	t.Cleanup(func() { run = agent.Run })
	lc := fxtest.NewLifecycle(t)
	o := &Options{URL: origin(t), Ref: "main", Directory: t.TempDir(), RefreshEvery: 10 * time.Millisecond}
	command := &entity.Command{DependencyMarketplaces: map[string]string{"sp": "obra/superpowers"}}
	loaded := Provide(lc, o, command, &agent.Options{Program: "agent-session"})
	lc.RequireStart()
	assert.NotEmpty(t, loaded.Root())
	assert.Eventually(t, func() bool { return calls.Load() >= 10 }, 5*time.Second, 5*time.Millisecond,
		"the plugins are installed and refreshed")
	lc.RequireStop()
	assert.Empty(t, loaded.Installed())
}

type failing struct{ calls atomic.Int32 }

func (*failing) Root() string { return "" }

func (f *failing) Refresh(context.Context) (string, error) {
	f.calls.Add(1)
	return "", errors.ServiceUnavailablef("git down")
}

func TestKeepFreshLogsFailures(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	plugins := &failing{}
	done := make(chan struct{})
	go func() {
		keepFresh(ctx, plugins, time.Millisecond)
		close(done)
	}()
	assert.Eventually(t, func() bool { return plugins.calls.Load() >= 2 }, time.Second, time.Millisecond)
	cancel()
	<-done
}

func TestCLI(t *testing.T) {
	t.Cleanup(func() { run = agent.Run })
	var claude installer.CLI = cli("agent-session")
	ctx := context.Background()
	run = func(context.Context, string, []string, map[string]string, func(string)) (int, string, error) {
		return 0, "", context.DeadlineExceeded
	}
	_, err := claude(ctx, []string{"plugin", "list"})
	assert.True(t, errors.IsServiceUnavailable(err))
	assert.ErrorContains(t, err, "claude plugin list")

	run = func(_ context.Context, _ string, _ []string, _ map[string]string, line func(string)) (int, string, error) {
		line(strings.Repeat("x", 600))
		return 1, "", nil
	}
	_, err = claude(ctx, []string{"plugin", "install", "a@b"})
	assert.EqualError(t, err, "claude plugin install a@b: "+strings.Repeat("x", 500))

	run = func(_ context.Context, _ string, _ []string, _ map[string]string, line func(string)) (int, string, error) {
		line("partial")
		return 2, " refused\n", nil
	}
	_, err = claude(ctx, []string{"plugin", "update", "a@b"})
	assert.EqualError(t, err, "claude plugin update a@b: refused")

	run = func(_ context.Context, _ string, _ []string, _ map[string]string, line func(string)) (int, string, error) {
		line("one")
		line("two")
		return 0, "", nil
	}
	output, err := claude(ctx, []string{"plugin", "list"})
	require.NoError(t, err)
	assert.Equal(t, "one\ntwo\n", output)
}
