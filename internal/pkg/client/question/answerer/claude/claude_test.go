package claude

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/session"
)

func market(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	return root
}

var plugin = map[string]string{
	".claude-plugin/marketplace.json": `{"plugins": [{"source": "./ops"}]}`,
	"ops/.claude-plugin/plugin.json":  `{"name": "ops"}`,
	"ops/.mcp.json":                   `{"mcpServers": {"grafana": {}}}`,
	"ops/README.md":                   "https://wiki.example.org",
}

// cli is a fake Runner: it records what it got, writes the outgoing transcript and the
// produced files, and prints lines.
type cli struct {
	args     []string
	env      map[string]string
	lines    []string
	code     int
	stderr   string
	err      error
	outgoing string
	produced map[string]string
}

func (c *cli) run(_ context.Context, name string, args []string, env map[string]string, line func(string)) (int, string, error) {
	c.args, c.env = append([]string{name}, args...), env
	if dir := env[session.SessionDirEnv]; dir != "" && c.outgoing != "" {
		_ = os.WriteFile(filepath.Join(dir, session.Outgoing), []byte(c.outgoing), 0o600)
	}
	for file, content := range c.produced {
		_ = os.WriteFile(filepath.Join(env[session.OutputEnv], file), []byte(content), 0o600)
	}
	for _, text := range c.lines {
		line(text)
	}
	return c.code, c.stderr, c.err
}

func ask(t *testing.T, c *cli, deps Deps, question entity.Question) (entity.Answer, error) {
	t.Helper()
	if deps.Root == nil {
		root := market(t, plugin)
		deps.Root = func() string { return root }
	}
	deps.Proxy = proxy.New(proxy.Config{URL: "http://bot/credentials"})
	deps.CLI, deps.Run = "agent-session", c.run
	return New(deps).Ask(context.Background(), question)
}

const success = `{"type":"result","subtype":"success","result":"hi","session_id":"s9","usage":{"input_tokens":3}}`

func TestAsk(t *testing.T) {
	c := &cli{lines: []string{
		"not json",
		`{"type":"assistant","message":{"content":[{"type":"text"},{"type":"tool_use","name":"Bash"}]}}`,
		success,
	}, produced: map[string]string{"chart.png": "png", "report.pdf": "pdf"}}
	door := mcp.New("http://door/mcp", mcp.Server{Name: "chat"})
	answer, err := ask(t, c, Deps{Browser: "browser-mcp", Door: door}, entity.Question{
		Command: entity.Command{Model: "opus", Tools: []string{"Bash", "Skill"}, SystemPrompt: "be nice",
			MaxTurns: 7, AllowedSites: []string{"https://tenant.example.com"},
			Tokens: map[string]entity.CredentialKind{"jira": {Env: "JIRA", OAuth: &entity.OAuthServer{MCPURL: "https://jira/mcp"}}}},
		Text: "why?", Context: "saved: jira", Env: map[string]string{"JIRA": "j", entity.RequesterEnv: "ann@example.com"},
	})
	require.NoError(t, err)
	assert.Equal(t, "hi", answer.Text)
	assert.Nil(t, answer.Session)
	assert.Equal(t, [][]byte{[]byte("png")}, answer.Images)
	assert.Equal(t, []entity.File{{Name: "report.pdf", Content: []byte("pdf")}}, answer.Files)

	args := c.args
	assert.Equal(t, []string{"agent-session", "-p", "--output-format", "stream-json", "--verbose",
		"--system-prompt", "be nice", "--tools", "Bash,Skill"}, args[:9])
	flag := func(name string) string {
		for i, arg := range args {
			if arg == name {
				return args[i+1]
			}
		}
		return ""
	}
	allowed := strings.Split(flag("--allowedTools"), ",")
	assert.ElementsMatch(t, []string{"Bash", "Skill", "mcp__jira", "mcp__chat", "mcp__browser", "mcp__plugin_ops_grafana"}, allowed)
	assert.Equal(t, "7", flag("--max-turns"))
	assert.Equal(t, "opus", flag("--model"))
	assert.True(t, strings.HasSuffix(flag("--plugin-dir"), "ops"))
	assert.Equal(t, "--no-session-persistence", args[len(args)-1])
	var config struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	assert.NotContains(t, args, "--mcp-config", "the MCP config holds tokens: never on the command line")
	require.NoError(t, json.Unmarshal([]byte(c.env[session.MCPConfigEnv]), &config))
	jira := config.MCPServers["jira"]
	assert.Equal(t, "https://jira/mcp", jira["url"])
	assert.Regexp(t, "^Bearer chatagent", jira["headers"].(map[string]any)["Authorization"], "the agent gets a stand-in")
	assert.Equal(t, "http://door/mcp/chat", config.MCPServers["chat"]["url"])
	assert.Equal(t, []any{"--allowed-origins", "https://tenant.example.com;https://wiki.example.org"}, config.MCPServers["browser"]["args"])
	assert.Equal(t, "saved: jira\n\nwhy?", c.env[session.QuestionEnv])
	assert.NotContains(t, c.env, "JIRA")
}

func TestAskSessions(t *testing.T) {
	c := &cli{lines: []string{success}, outgoing: "new"}
	answer, err := ask(t, c, Deps{}, entity.Question{Text: "q", Session: &entity.Session{ID: "s1", IA: "claude"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"--session-id", "s1"}, c.args[len(c.args)-2:])
	assert.Equal(t, &entity.Session{ID: "s9", Transcript: []byte("new"), IA: "claude"}, answer.Session)
	assert.Equal(t, "q", c.env[session.QuestionEnv])
	assert.NotContains(t, c.args, "--max-turns")

	_, err = ask(t, c, Deps{}, entity.Question{Session: &entity.Session{ID: "s1", Transcript: []byte("old")}})
	require.NoError(t, err)
	assert.Equal(t, []string{"--resume", "s1"}, c.args[len(c.args)-2:])
}

func TestAskFailures(t *testing.T) {
	_, err := ask(t, &cli{}, Deps{Root: func() string { return t.TempDir() }}, entity.Question{})
	assert.ErrorContains(t, err, "invalid marketplace")

	broken := market(t, map[string]string{
		".claude-plugin/marketplace.json": `{"plugins": [{"source": "./ops"}]}`,
		"ops/.mcp.json":                   `nope`,
	})
	_, err = ask(t, &cli{}, Deps{Root: func() string { return broken }}, entity.Question{})
	assert.ErrorContains(t, err, "invalid .mcp.json")

	_, err = ask(t, &cli{err: context.Canceled}, Deps{}, entity.Question{})
	assert.ErrorIs(t, err, context.Canceled)

	_, err = ask(t, &cli{code: 1, stderr: "boom\nbang\n"}, Deps{}, entity.Question{})
	assert.True(t, errors.IsInternal(err))
	assert.EqualError(t, err, "the session ended without a result")

	_, err = ask(t, &cli{lines: []string{`{"type":"result","subtype":"error_max_turns","is_error":true}`}}, Deps{}, entity.Question{})
	assert.EqualError(t, err, "error_max_turns")

	_, err = ask(t, &cli{lines: []string{`{"type":"result","is_error":true,"errors":["a","b"]}`}}, Deps{}, entity.Question{})
	assert.EqualError(t, err, "a; b")
}
