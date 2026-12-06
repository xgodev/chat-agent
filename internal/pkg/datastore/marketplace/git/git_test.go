package git

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"
)

// origin is a repository with a main branch, as the marketplace host.
type origin struct {
	t   *testing.T
	dir string
}

func newOrigin(t *testing.T) origin {
	o := origin{t: t, dir: t.TempDir()}
	o.git("init", "-q", "-b", "main")
	o.git("config", "user.email", "bot@example.com")
	o.git("config", "user.name", "bot")
	o.commit("one")
	return o
}

func (o origin) git(args ...string) string {
	o.t.Helper()
	output, err := exec.Command("git", append([]string{"-C", o.dir}, args...)...).CombinedOutput()
	require.NoError(o.t, err, string(output))
	return strings.TrimSpace(string(output))
}

func (o origin) commit(text string) string {
	require.NoError(o.t, os.WriteFile(filepath.Join(o.dir, "file"), []byte(text), 0o600))
	o.git("add", ".")
	o.git("commit", "-q", "-m", text)
	return o.git("rev-parse", "HEAD")
}

func (o origin) url() string {
	return "file://" + o.dir
}

func TestAuthHeader(t *testing.T) {
	header := AuthHeader("t0k")
	pair, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(header, "Authorization: Basic "))
	assert.Equal(t, "x-access-token:t0k", string(pair))
}

func TestRefresh(t *testing.T) {
	o := newOrigin(t)
	base := filepath.Join(t.TempDir(), "market")
	g := New(base, o.url(), "main", "secret")
	assert.Empty(t, g.Root())
	ctx := context.Background()

	first, err := g.Refresh(ctx)
	require.NoError(t, err)
	assert.Equal(t, o.git("rev-parse", "HEAD"), first)
	assert.Equal(t, filepath.Join(base, first), g.Root())
	content, _ := os.ReadFile(filepath.Join(g.Root(), "file"))
	assert.Equal(t, "one", string(content))
	assert.NoDirExists(t, filepath.Join(g.Root(), ".git"))

	again, err := g.Refresh(ctx)
	require.NoError(t, err)
	assert.Equal(t, first, again)

	second := o.commit("two")
	commit, _ := g.Refresh(ctx)
	assert.Equal(t, second, commit)
	assert.DirExists(t, filepath.Join(base, first), "the previous version stays")
	third := o.commit("three")
	_, _ = g.Refresh(ctx)
	assert.NoDirExists(t, filepath.Join(base, first), "older ones are deleted")
	entries, _ := os.ReadDir(base)
	assert.Len(t, entries, 2)
	assert.Equal(t, filepath.Join(base, third), g.Root())

	reloaded := New(base, o.url(), "main", "")
	commit, err = reloaded.Refresh(ctx)
	require.NoError(t, err)
	assert.Equal(t, third, commit, "a folder already there is not cloned again")
}

func TestCloneOverAFile(t *testing.T) {
	o := newOrigin(t)
	base := t.TempDir()
	head := o.git("rev-parse", "HEAD")
	require.NoError(t, os.WriteFile(filepath.Join(base, head), nil, 0o600))
	g := New(base, o.url(), "main", "")
	commit, err := g.Refresh(context.Background())
	require.NoError(t, err)
	assert.Equal(t, head, commit)
	assert.NoDirExists(t, filepath.Join(base, staging))
}

func TestFailures(t *testing.T) {
	o := newOrigin(t)
	ctx := context.Background()
	_, err := New(t.TempDir(), "file:///nowhere", "main", "").Refresh(ctx)
	assert.True(t, errors.IsServiceUnavailable(err))
	assert.ErrorContains(t, err, "git ls-remote failed")

	_, err = New(t.TempDir(), o.url(), "other", "").Refresh(ctx)
	assert.True(t, errors.IsNotFound(err))

	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	_, err = New(filepath.Join(file, "market"), o.url(), "main", "").Refresh(ctx)
	assert.ErrorContains(t, err, "marketplace folder")

	g := New(t.TempDir(), o.url(), "main", "")
	exec := g.run
	g.run = func(ctx context.Context, action string, args ...string) (string, error) {
		if action == "clone" {
			return "", errors.ServiceUnavailablef("git clone failed")
		}
		return exec(ctx, action, args...)
	}
	_, err = g.Refresh(ctx)
	assert.ErrorContains(t, err, "git clone failed")
	g.run = func(ctx context.Context, action string, args ...string) (string, error) {
		if action == "-C" {
			return "", errors.ServiceUnavailablef("git -C failed")
		}
		return exec(ctx, action, args...)
	}
	_, err = g.Refresh(ctx)
	assert.ErrorContains(t, err, "git -C failed")
	assert.Empty(t, g.Root())
}
