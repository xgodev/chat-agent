package gemini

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

func market(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range map[string]string{
		".claude-plugin/marketplace.json": `{"plugins": [{"source": "./ops"}]}`,
		"ops/.claude-plugin/plugin.json":  `{"name": "ops"}`,
		"ops/README.md":                   "https://wiki.example.org",
	} {
		path := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	return root
}

// cli is a fake Runner: it records what it got, writes the outgoing transcript and prints lines.
type cli struct {
	args     []string
	env      map[string]string
	lines    []string
	code     int
	stderr   string
	err      error
	outgoing string
}

func (c *cli) run(_ context.Context, _ string, args []string, env map[string]string, line func(string)) (int, string, error) {
	c.args, c.env = args, env
	if dir := env[session.SessionDirEnv]; dir != "" && c.outgoing != "" {
		_ = os.WriteFile(filepath.Join(dir, session.Outgoing), []byte(c.outgoing), 0o600)
	}
	for _, text := range c.lines {
		line(text)
	}
	return c.code, c.stderr, c.err
}

func ask(t *testing.T, c *cli, deps Deps, question entity.Question) (entity.Answer, error) {
	t.Helper()
	if deps.Root == nil {
		root := market(t)
		deps.Root = func() string { return root }
	}
	deps.Proxy = proxy.New(proxy.Config{URL: "http://bot/credentials"})
	deps.CLI, deps.Run = "agent-session", c.run
	return New(deps).Ask(context.Background(), question)
}

var said = []string{
	"not json",
	`{"type":"init","session_id":"g1"}`,
	`{"type":"message","role":"assistant","content":"let me look"}`,
	`{"type":"tool_use","tool_name":"run_shell_command"}`,
	`{"type":"tool_result","status":"error","error":{"type":"exec"},"output":"x\nExit Code: 2\n"}`,
	`{"type":"tool_result","status":"success","output":"ok"}`,
	`{"type":"message","role":"user","content":"ignored"}`,
	`{"type":"message","role":"assistant","content":"the answer "}`,
	`{"type":"message","role":"assistant","content":"is 42"}`,
	`{"type":"result","status":"success","stats":{"duration_ms":10,"tool_calls":1}}`,
}

func TestAsk(t *testing.T) {
	c := &cli{lines: said}
	door := mcp.New("http://door/mcp", mcp.Server{Name: "chat"})
	answer, err := ask(t, c, Deps{Browser: "browser-mcp", Door: door, Installed: func() []string { return []string{"/dev/plugin"} }},
		entity.Question{
			Command: entity.Command{Model: "pro", SystemPrompt: "be nice",
				Tokens: map[string]entity.CredentialKind{"jira": {Env: "JIRA", OAuth: &entity.OAuthServer{MCPURL: "https://jira/mcp"}}}},
			Text: "why?", Context: "saved: jira", Env: map[string]string{"JIRA": "j", session.GeminiProjectEnv: "p1"},
		})
	require.NoError(t, err)
	assert.Equal(t, "the answer is 42", answer.Text)
	assert.Nil(t, answer.Session)
	assert.Equal(t, []string{"--model=gemini-2.5-pro", "--approval-mode=yolo", "--output-format=stream-json"}, c.args)
	assert.Equal(t, session.Gemini, c.env[session.IAEnv])
	assert.Equal(t, "be nice\n\nsaved: jira", c.env[session.InstructionsEnv])
	assert.Equal(t, "why?", c.env[session.QuestionEnv])
	assert.Equal(t, "p1", c.env[session.GeminiProjectEnv])
	skills := strings.Split(c.env[session.SkillsEnv], string(os.PathListSeparator))
	assert.Equal(t, "/dev/plugin", skills[1])
	assert.NotContains(t, c.env, "JIRA")
	var settings struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	require.NoError(t, json.Unmarshal([]byte(c.env[session.GeminiSettingsEnv]), &settings))
	jira := settings.MCPServers["jira"]
	assert.Equal(t, "https://jira/mcp", jira["httpUrl"])
	assert.Regexp(t, "^Bearer chatagent", jira["headers"].(map[string]any)["Authorization"], "the agent gets a stand-in")
	assert.Equal(t, "http://door/mcp/chat", settings.MCPServers["chat"]["httpUrl"])
	assert.Equal(t, []any{"--allowed-origins", "https://wiki.example.org"}, settings.MCPServers["browser"]["args"])
}

func TestAskSessions(t *testing.T) {
	c := &cli{lines: said, outgoing: "new"}
	answer, err := ask(t, c, Deps{}, entity.Question{Command: entity.Command{Model: "flash"}, Session: &entity.Session{ID: "s1", IA: "gemini"}})
	require.NoError(t, err)
	assert.Equal(t, "--session-id=s1", c.args[len(c.args)-1])
	assert.Equal(t, &entity.Session{ID: "g1", Transcript: []byte("new"), IA: "gemini"}, answer.Session)

	c = &cli{lines: said[2:], outgoing: "newer"}
	answer, err = ask(t, c, Deps{}, entity.Question{Session: &entity.Session{ID: "s1", Transcript: []byte("old"), IA: "gemini"}})
	require.NoError(t, err)
	assert.Equal(t, "--resume=s1", c.args[len(c.args)-1])
	assert.Equal(t, "s1", answer.Session.ID)
}

func TestAskFailures(t *testing.T) {
	_, err := ask(t, &cli{}, Deps{Root: func() string { return t.TempDir() }}, entity.Question{})
	assert.ErrorContains(t, err, "invalid marketplace")

	_, err = ask(t, &cli{err: context.Canceled}, Deps{}, entity.Question{})
	assert.ErrorIs(t, err, context.Canceled)

	_, err = ask(t, &cli{code: 1, lines: []string{`{"type":"result","status":"error","error":{"message":"quota"}}`}}, Deps{}, entity.Question{})
	assert.True(t, errors.IsInternal(err))
	assert.EqualError(t, err, "Gemini failed: quota")

	_, err = ask(t, &cli{code: 1}, Deps{}, entity.Question{})
	assert.EqualError(t, err, "Gemini exited with error 1")

	_, err = ask(t, &cli{}, Deps{}, entity.Question{})
	assert.EqualError(t, err, "Gemini ended without a result")

	_, err = ask(t, &cli{lines: []string{`{"type":"result","status":"error"}`}}, Deps{}, entity.Question{})
	assert.EqualError(t, err, "Gemini ended with an error")

	_, err = ask(t, &cli{lines: []string{`{"type":"message","role":"assistant","content":" "}`, `{"type":"result","status":"success"}`}}, Deps{}, entity.Question{})
	assert.EqualError(t, err, "Gemini answered nothing")
}

func TestFailure(t *testing.T) {
	reason, tail := failure(nil, "pro", 1, "x\nModelNotFoundError: gone\n", "")
	assert.Equal(t, "the model pro is not available in Gemini. Switch it with /model (e.g. /model flash).", reason)
	assert.Equal(t, "x | ModelNotFoundError: gone", tail)

	reason, _ = failure(nil, "pro", 1, "", "quota")
	assert.Equal(t, "Gemini failed: quota", reason)

	stderr := "Error: login expired\n    at run (cli.js:1)\n{\n  code: 401\n}\nFatal Python error: Aborted\nlater line\n"
	reason, _ = failure(nil, "pro", 1, stderr, "")
	assert.Equal(t, "Error: login expired", reason)

	reason, _ = failure(nil, "pro", 9, "Thread 0x0001 (most recent call first):\nanything\n", "")
	assert.Equal(t, "Gemini exited with error 9", reason)

	_, tail = failure(nil, "pro", 1, strings.Repeat("line\n", 30)+"last\n", "")
	assert.Equal(t, 20, len(strings.Split(tail, " | ")))
	assert.True(t, strings.HasSuffix(tail, "last"))
}
