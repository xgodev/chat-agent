package agent

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/session"
)

// dump has the agent write its env and every file it can read in its question's folders and
// its home.
const dump = `env > $OUT/env
find "$HOME" "$(pwd -P)/.." -type f -exec cat {} + > $OUT/files 2>/dev/null
exit 0
`

// TestNoCredentialReachesTheAgent walks every kind of credential a tenant may configure (the
// built-in AI logins, a token with hosts, one without, an oauth MCP server, a Google Cloud login
// and the git hosts' tokens) through the bot and the agent's session: none of their values is
// in the agent's env nor in any file it can read, with Claude and with Gemini.
func TestNoCredentialReachesTheAgent(t *testing.T) {
	command := entity.Command{Tokens: map[string]entity.CredentialKind{
		"jira":      {Name: "jira", Env: "JIRA_TOKEN", Hosts: []string{"jira.example.com"}},
		"notes":     {Name: "notes", Env: "NOTES_TOKEN"},
		"wiki":      {Name: "wiki", Env: "WIKI_TOKEN", OAuth: &entity.OAuthServer{MCPURL: "https://wiki.example.com/mcp"}},
		"gcp":       {Name: "gcp", Env: proxy.GCPEnv},
		"gitlab":    {Name: "gitlab", Env: "GITLAB_TOKEN"},
		"bitbucket": {Name: "bitbucket", Env: "BITBUCKET_TOKEN"},
	}}
	values := map[string]string{}
	env := map[string]string{entity.RequesterEnv: "ann@example.com"}
	for name, kind := range command.Kinds() {
		if kind.Plain {
			env[kind.Env] = "my-project"
			continue
		}
		value := "real-" + name + "-credential"
		if name == "gemini" {
			value = `{"access_token": "real-gemini-access", "refresh_token": "real-gemini-refresh"}`
			values["gemini-access"], values["gemini-refresh"] = "real-gemini-access", "real-gemini-refresh"
		} else if kind.Env == proxy.GCPEnv {
			value = `{"type": "authorized_user", "refresh_token": "real-gcp-refresh"}`
			values["gcp-refresh"] = "real-gcp-refresh"
		} else {
			values[name] = value
		}
		env[kind.Env] = value
	}
	require.Len(t, values, 9, "every kind is checked")

	for _, ia := range []string{"claude", session.Gemini} {
		t.Run(ia, func(t *testing.T) {
			question := entity.Question{Env: map[string]string{}, Command: command}
			for name, value := range env {
				question.Env[name] = value
			}
			w, err := Prepare(market(t), question, bot)
			require.NoError(t, err)
			defer w.Close()
			agentEnv := map[string]string{"OUT": t.TempDir(), "HOME": t.TempDir(), "PATH": os.Getenv("PATH"), session.IAEnv: ia}
			for name, value := range w.Env {
				agentEnv[name] = value
			}
			if ia == session.Gemini {
				agentEnv[session.GeminiLoginEnv] = w.Env["CHAT_AGENT_GEMINI_CREDENTIALS"]
			}
			script := filepath.Join(t.TempDir(), "cli")
			require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\n"+dump), 0o755)) //nolint:gosec // reason: test CLI
			code := session.Process{CLI: script, Stdout: io.Discard, Stderr: io.Discard, Self: script}.Run(nil, agentEnv)
			require.Equal(t, 0, code)
			seen := read(t, filepath.Join(agentEnv["OUT"], "env")) + read(t, filepath.Join(agentEnv["OUT"], "files"))
			assert.Contains(t, seen, "chatagent", "the agent got the stand-ins")
			assert.Contains(t, seen, "BEGIN CERTIFICATE", "the files were read")
			for name, value := range values {
				assert.NotContains(t, seen, value, name)
			}
		})
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	return strings.TrimSpace(string(content))
}
