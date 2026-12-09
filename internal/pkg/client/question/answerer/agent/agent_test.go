package agent

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/session"
)

// bot is the credential proxy of the tests.
var bot = proxy.New(proxy.Config{URL: "http://bot/credentials", EgressURL: "http://127.0.0.1:8089", Hosts: proxy.Hosts})

// stored are the credential kinds of the tests: a git host token and a Google Cloud login.
var stored = entity.Command{Tokens: map[string]entity.CredentialKind{
	"gitlab": {Name: "gitlab", Env: "GITLAB_TOKEN"},
	"gcp":    {Name: "gcp", Env: proxy.GCPEnv},
}}

// market makes a marketplace with one plugin that mentions a site.
func market(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range map[string]string{
		".claude-plugin/marketplace.json": `{"name": "acme", "plugins": [{"source": "./ops"}]}`,
		"ops/.claude-plugin/plugin.json":  `{"name": "ops"}`,
		"ops/README.md":                   "https://wiki.example.org/x",
	} {
		path := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	return root
}

func TestPrepare(t *testing.T) {
	root := market(t)
	w, err := Prepare(root, entity.Question{
		Env:     map[string]string{entity.RequesterEnv: "ann@example.com", "TOKEN": "x", "GITLAB_TOKEN": "g", proxy.GCPEnv: "{}"},
		Files:   []entity.File{{Name: "../a.txt", Content: []byte("a")}},
		Command: stored,
	}, bot)
	require.NoError(t, err)
	assert.Equal(t, "ann@example.com", w.Requester)
	assert.Equal(t, strconv.Itoa(w.User), w.Env[UserEnv], "the question runs as a user of its own")
	assert.Equal(t, "x", w.Env["TOKEN"])
	assert.NotEqual(t, "g", w.Env["GITLAB_TOKEN"], "the agent gets a stand-in")
	assert.NotEqual(t, "{}", w.Env[proxy.GCPEnv], "the agent gets a stand-in")
	assert.Equal(t, "2", w.Env["GIT_CONFIG_COUNT"])
	assert.Equal(t, bot.CA(), w.Env[proxy.CAEnv])
	assert.Equal(t, "http://bot/credentials", w.Env[proxy.URLEnv])
	token := w.Env[proxy.TokenEnv]
	_, err = bot.Git(token, "gitlab", w.User)
	require.NoError(t, err)
	assert.NotContains(t, w.Env, entity.RequesterEnv)
	assert.Equal(t, filepath.Join(root, entity.DefaultInstructions), w.Env[session.InstructionsFileEnv])
	assert.Len(t, w.Paths, 1)
	content, err := os.ReadFile(filepath.Join(w.Env[session.AttachmentsEnv], "a.txt"))
	require.NoError(t, err)
	assert.Equal(t, "a", string(content))
	info, err := os.Stat(w.Env[session.OutputEnv])
	require.NoError(t, err)
	assert.Equal(t, HandoffMode, info.Mode()&(os.ModePerm|os.ModeSticky))
	assert.Nil(t, w.Outgoing())
	w.Close()
	assert.NoDirExists(t, w.Env[session.OutputEnv])
	_, err = bot.Git(token, "gitlab", w.User)
	assert.Error(t, err)

	w, err = Prepare(root, entity.Question{Command: entity.Command{Instructions: "mine.md"}}, bot)
	require.NoError(t, err)
	defer w.Close()
	other, err := Prepare(root, entity.Question{}, bot)
	require.NoError(t, err)
	defer other.Close()
	assert.NotEqual(t, w.User, other.User, "two questions never share a user")
	assert.Equal(t, filepath.Join(root, "mine.md"), w.Env[session.InstructionsFileEnv])
	assert.NotContains(t, w.Env, session.AttachmentsEnv)
}

func TestPrepareFailures(t *testing.T) {
	_, err := Prepare(t.TempDir(), entity.Question{}, bot)
	assert.ErrorContains(t, err, "invalid marketplace")

	root := market(t)
	_, err = Prepare(root, entity.Question{Files: []entity.File{{Name: ""}}}, bot)
	assert.Error(t, err)

	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	_, err = Prepare(root, entity.Question{}, bot)
	assert.Error(t, err)
}

func TestHandoff(t *testing.T) {
	root := market(t)
	w, err := Prepare(root, entity.Question{Session: &entity.Session{ID: "s1", Transcript: []byte("old")}}, bot)
	require.NoError(t, err)
	defer w.Close()
	folder := w.Env[session.SessionDirEnv]
	assert.Equal(t, "s1", w.Env[session.SessionIDEnv])
	content, err := os.ReadFile(filepath.Join(folder, session.Incoming))
	require.NoError(t, err)
	assert.Equal(t, "old", string(content))
	assert.Nil(t, w.Outgoing())
	require.NoError(t, os.WriteFile(filepath.Join(folder, session.Outgoing), []byte("new"), 0o600))
	assert.Equal(t, "new", string(w.Outgoing()))

	fresh, err := Prepare(root, entity.Question{Session: &entity.Session{ID: "s2"}}, bot)
	require.NoError(t, err)
	defer fresh.Close()
	assert.NoFileExists(t, filepath.Join(fresh.Env[session.SessionDirEnv], session.Incoming))

	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	assert.Error(t, w.hand(&entity.Session{ID: "s3"}))
}

func TestProduced(t *testing.T) {
	w, err := Prepare(market(t), entity.Question{}, bot)
	require.NoError(t, err)
	defer w.Close()
	output := w.Env[session.OutputEnv]
	write := func(name string, size int) {
		require.NoError(t, os.WriteFile(filepath.Join(output, name), bytes.Repeat([]byte("x"), size), 0o600))
	}
	for _, name := range []string{"1.png", "2.PNG", "3.png", "4.png", "5.png"} {
		write(name, 1)
	}
	write("big.png", MaxImageBytes+1)
	write("big.pdf", MaxFileBytes+1)
	write("report.pdf", 2)
	secret := filepath.Join(t.TempDir(), "secret")
	require.NoError(t, os.WriteFile(secret, []byte("s"), 0o600))
	require.NoError(t, os.Symlink(secret, filepath.Join(output, "link.txt")))
	require.NoError(t, os.Mkdir(filepath.Join(output, "dir"), 0o755))

	images, files := w.Produced()
	assert.Len(t, images, MaxImages)
	assert.Equal(t, []entity.File{{Name: "report.pdf", Content: []byte("xx")}}, files)
}

func TestOAuth(t *testing.T) {
	env := map[string]string{"A_TOKEN": "a", "PASTED": "p"}
	servers := OAuth(map[string]entity.CredentialKind{
		"a":      {Env: "A_TOKEN", OAuth: &entity.OAuthServer{MCPURL: "https://a/mcp"}},
		"b":      {Env: "B_TOKEN", OAuth: &entity.OAuthServer{MCPURL: "https://b/mcp"}},
		"pasted": {Env: "PASTED"},
	}, env)
	assert.Equal(t, map[string]Endpoint{"a": {URL: "https://a/mcp", Token: "a"}}, servers)
	assert.Equal(t, map[string]string{"PASTED": "p"}, env)
}

func TestOrigins(t *testing.T) {
	root := market(t)
	var origins Origins
	paths := []string{filepath.Join(root, "ops")}
	assert.Equal(t, "https://tenant.example.com;https://wiki.example.org",
		origins.Allowed([]string{"https://tenant.example.com"}, root, paths))
	assert.Equal(t, "https://wiki.example.org", origins.Allowed(nil, root, nil))
}

// script writes an executable shell script.
func script(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cli")
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o700)) //nolint:gosec // reason: test program
	return path
}

func TestRun(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "bot")
	t.Setenv("INTERNAL_PKG_SECRET", "bot")
	t.Setenv("LANG", "bot")
	t.Setenv("TZ", "bot")
	cli := script(t, `echo "$1"
echo "key=${ANTHROPIC_API_KEY:-none} secret=${INTERNAL_PKG_SECRET:-none} lang=$LANG tz=$TZ mine=$MINE"
echo oops >&2
exit 3
`)
	var lines []string
	code, stderr, err := Run(context.Background(), cli, []string{"arg"}, map[string]string{"MINE": "m", "TZ": "me"},
		func(line string) { lines = append(lines, line) })
	require.NoError(t, err)
	assert.Equal(t, 3, code)
	assert.Equal(t, "oops\n", stderr)
	assert.Equal(t, []string{"arg", "key=none secret=none lang=bot tz=me mine=m"}, lines)
}

// TestRunEnv checks that the CLI gets no var of the bot's env outside the allow-list.
func TestRunEnv(t *testing.T) {
	t.Setenv("INTERNAL_PKG_CLIENT_MARKETPLACE_TOKEN", "secret")
	t.Setenv("BOOST_FACTORY_ECHO_PORT", "8080")
	t.Setenv("OTHER_SECRET", "secret")
	cli := script(t, "env\n")
	var lines []string
	_, _, err := Run(context.Background(), cli, nil, map[string]string{"MINE": "m"},
		func(line string) { lines = append(lines, line) })
	require.NoError(t, err)
	for _, line := range lines {
		key, _, _ := strings.Cut(line, "=")
		// the shell itself sets PWD, SHLVL and _.
		if key == "MINE" || key == "PWD" || key == "SHLVL" || key == "_" {
			continue
		}
		assert.True(t, allowed[key], "unexpected var %s", key)
	}
	assert.Contains(t, lines, "MINE=m")
}

func TestRunMissing(t *testing.T) {
	_, _, err := Run(context.Background(), filepath.Join(t.TempDir(), "none"), nil, nil, func(string) {})
	assert.Error(t, err)
}

func TestRunCancel(t *testing.T) {
	cli := script(t, "echo started\nsleep 30\n")
	ctx, cancel := context.WithCancel(context.Background())
	started := time.Now()
	_, _, err := Run(ctx, cli, nil, nil, func(string) { cancel() })
	assert.ErrorIs(t, err, context.Canceled)
	assert.Less(t, time.Since(started), 10*time.Second)
}
