package session

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
)

// script writes an executable shell script and returns its path.
func script(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cli")
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755)) //nolint:gosec // reason: test CLI
	return path
}

func read(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(content)
}

// claudeCLI records what it got in out, checks the restored transcript and writes a new one.
const claudeCLI = `out=$OUT
echo "$@" > $out/args
cat > $out/stdin
cp CLAUDE.md $out/claude.md
ls attachments > $out/attachments
env > $out/env
key=$(pwd -P | sed 's/[^a-zA-Z0-9]/-/g')
project=$HOME/.claude/projects/$key
cp $project/s1.jsonl $out/restored
sleep 0.01
echo new > $project/zz-new.jsonl
exit 3
`

func TestClaude(t *testing.T) {
	out, home, handoff, attachments := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(handoff, Incoming), []byte("old"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(attachments, "a.txt"), []byte("a"), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(attachments, "sub"), 0o755))
	require.NoError(t, os.Symlink("/etc/passwd", filepath.Join(attachments, "link")))
	instructions := filepath.Join(t.TempDir(), "instructions.md")
	require.NoError(t, os.WriteFile(instructions, []byte("be kind"), 0o600))
	var stderr bytes.Buffer
	code := Process{CLI: script(t, claudeCLI), Stdout: io.Discard, Stderr: &stderr}.Run([]string{"-p", "x"}, map[string]string{
		"OUT": out, "HOME": home, "PATH": os.Getenv("PATH"),
		"CHAT_AGENT_PLUGIN_TOKEN": "secret", "INTERNAL_PKG_DOMAIN_SERVICE_MARKETPLACE_LOADER_TOKEN": "secret",
		"BOOST_FACTORY_ECHO_PORT": "8080", proxy.URLEnv: "http://127.0.0.1:1/credentials", proxy.TokenEnv: "q",
		SessionDirEnv: handoff, SessionIDEnv: "s1", InstructionsFileEnv: instructions, QuestionEnv: "why?",
		AttachmentsEnv: attachments,
	})
	assert.Equal(t, 3, code, stderr.String())
	assert.Equal(t, "-p x\n", read(t, filepath.Join(out, "args")))
	assert.Equal(t, "why?", read(t, filepath.Join(out, "stdin")))
	assert.Equal(t, "be kind", read(t, filepath.Join(out, "claude.md")))
	assert.Equal(t, "a.txt\nsub\n", read(t, filepath.Join(out, "attachments")))
	assert.Equal(t, "old", read(t, filepath.Join(out, "restored")))
	assert.Equal(t, "new\n", read(t, filepath.Join(handoff, Outgoing)))
	env := read(t, filepath.Join(out, "env"))
	assert.NotContains(t, env, "CHAT_AGENT_")
	assert.NotContains(t, env, "INTERNAL_PKG_")
	assert.NotContains(t, env, "BOOST_")
	assert.NotContains(t, env, "GOOGLE_APPLICATION_CREDENTIALS=")
	assert.Contains(t, env, "KUBECONFIG=")
	assert.Contains(t, env, "CLOUDSDK_CONFIG=")
	entries, _ := os.ReadDir(filepath.Join(home, ".claude", "projects"))
	assert.Empty(t, entries)
}

const geminiCLI = `out=$OUT
cat > $out/stdin
cp GEMINI.md $out/gemini.md
cp .gemini/settings.json $out/settings.json
cp $HOME/.gemini/oauth_creds.json $out/login
ls .gemini/skills > $out/skills
env > $out/env
chats=$HOME/.gemini/tmp/work/chats
cp $chats/session-resumed-12345678.jsonl $out/restored
echo new > $chats/new.jsonl
`

func TestGemini(t *testing.T) {
	out, handoff, plugins := t.TempDir(), t.TempDir(), t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(handoff, Incoming), []byte("old"), 0o600))
	for _, dir := range []string{"ops/skills/deploy", "ops/.claude-plugin", "1.0.0/skills/review", "mcp-only"} {
		require.NoError(t, os.MkdirAll(filepath.Join(plugins, dir), 0o755))
	}
	require.NoError(t, os.WriteFile(filepath.Join(plugins, "ops/.claude-plugin/plugin.json"), []byte(`{"name": "operations"}`), 0o600))
	skills := strings.Join([]string{filepath.Join(plugins, "ops"), filepath.Join(plugins, "1.0.0"), filepath.Join(plugins, "mcp-only")}, string(os.PathListSeparator))
	code := Process{CLI: script(t, geminiCLI), Stdout: io.Discard, Stderr: io.Discard}.Run(nil, map[string]string{
		"OUT": out, "PATH": os.Getenv("PATH"), IAEnv: Gemini, GeminiLoginEnv: "login", InstructionsEnv: "extra",
		SkillsEnv: skills, GeminiSettingsEnv: `{"mcpServers": {}}`, GeminiProjectEnv: "proj",
		SessionDirEnv: handoff, SessionIDEnv: "1234567890", QuestionEnv: "why?",
	})
	assert.Equal(t, 0, code)
	assert.Equal(t, "why?", read(t, filepath.Join(out, "stdin")))
	assert.True(t, strings.HasSuffix(read(t, filepath.Join(out, "gemini.md")), "\n\nextra\n"))
	assert.Equal(t, `{"mcpServers": {}}`, read(t, filepath.Join(out, "settings.json")))
	assert.Equal(t, "login", read(t, filepath.Join(out, "login")))
	assert.Equal(t, "1.0.0-review\noperations-deploy\n", read(t, filepath.Join(out, "skills")))
	assert.Equal(t, "old", read(t, filepath.Join(out, "restored")))
	assert.Equal(t, "new\n", read(t, filepath.Join(handoff, Outgoing)))
	env := read(t, filepath.Join(out, "env"))
	assert.Contains(t, env, "GOOGLE_CLOUD_PROJECT=proj")
	assert.Contains(t, env, "GEMINI_CLI_NO_RELAUNCH=true")
}

func TestGeminiFromPath(t *testing.T) {
	bin, out := t.TempDir(), t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, Gemini), []byte("#!/bin/sh\ncat .gemini/settings.json > $OUT/s\n"), 0o755)) //nolint:gosec // reason: test CLI
	code := Process{Stdout: io.Discard, Stderr: io.Discard}.Run(nil, map[string]string{
		"OUT": out, "PATH": bin + ":/bin:/usr/bin", IAEnv: Gemini, SessionDirEnv: t.TempDir(), SessionIDEnv: "s",
	})
	assert.Equal(t, 0, code)
	assert.Equal(t, "{}", read(t, filepath.Join(out, "s")))
}

func TestClaudeFromPathAndGCP(t *testing.T) {
	bin, out, tools := t.TempDir(), t.TempDir(), t.TempDir()
	proxied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer it's q" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, r.URL.Path)
	}))
	defer proxied.Close()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\ngke-gcloud-auth-plugin > $OUT/gke\ngcloud a 'b c' > $OUT/gcloud\n"), 0o755)) //nolint:gosec // reason: test CLI
	require.NoError(t, os.WriteFile(filepath.Join(tools, gcloud), []byte("#!/bin/sh\necho \"$@\"\ncat $CLOUDSDK_AUTH_ACCESS_TOKEN_FILE\n"), 0o755))               //nolint:gosec // reason: test gcloud
	code := Process{Stdout: io.Discard, Stderr: io.Discard}.Run(nil, map[string]string{
		"OUT": out, "PATH": bin + ":" + tools + ":" + os.Getenv("PATH"), "HOME": t.TempDir(),
		proxy.URLEnv: proxied.URL + "/credentials", proxy.TokenEnv: "it's q",
	})
	assert.Equal(t, 0, code)
	assert.Equal(t, proxy.GCPKubernetesPath, strings.TrimPrefix(read(t, filepath.Join(out, "gke")), "/credentials"))
	assert.Equal(t, "a b c\n/credentials"+proxy.GCPTokenPath, read(t, filepath.Join(out, "gcloud")))
}

func TestGCPWithoutGcloud(t *testing.T) {
	secrets := t.TempDir()
	f := &files{}
	env := gcpEnv(f, "http://proxy", "q", secrets, t.TempDir())
	require.NoError(t, f.err)
	assert.NotContains(t, env, "CLOUDSDK_AUTH_ACCESS_TOKEN_FILE")
	assert.FileExists(t, filepath.Join(secrets, "bin", gkePlugin))
	assert.NoFileExists(t, filepath.Join(secrets, "bin", gcloud))
}

func TestStop(t *testing.T) {
	reader, writer := io.Pipe()
	go func() {
		time.Sleep(200 * time.Millisecond)
		_ = writer.Close()
	}()
	code := Process{CLI: script(t, "exec sleep 10\n"), Stop: reader, Stdout: io.Discard, Stderr: io.Discard}.Run(nil, map[string]string{"HOME": t.TempDir()})
	assert.Equal(t, -1, code)
}

func TestStopAfterEnd(t *testing.T) {
	reader, writer := io.Pipe()
	code := Process{CLI: script(t, "exit 0\n"), Stop: reader, Stdout: io.Discard, Stderr: io.Discard}.Run(nil, map[string]string{"HOME": t.TempDir()})
	assert.Equal(t, 0, code)
	_ = writer.Close()
	time.Sleep(50 * time.Millisecond)
}

func TestSignalForwarded(t *testing.T) {
	started := filepath.Join(t.TempDir(), "started")
	go func() {
		for {
			if _, err := os.Stat(started); err == nil {
				_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	code := Process{CLI: script(t, "touch "+started+"\nexec sleep 10\n"), Stdout: io.Discard, Stderr: io.Discard}.Run(nil, map[string]string{"HOME": t.TempDir()})
	assert.Equal(t, -1, code)
}

func TestFailures(t *testing.T) {
	var stderr bytes.Buffer
	assert.Equal(t, 1, Process{CLI: "/nonexistent", Stderr: &stderr}.Run(nil, map[string]string{"HOME": t.TempDir()}))
	assert.Contains(t, stderr.String(), "agent-session: ")

	unreadable := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(unreadable, "x"), []byte("x"), 0o644))
	readFile = func(string) ([]byte, error) { return nil, os.ErrPermission }
	t.Cleanup(func() { readFile = os.ReadFile })
	for _, attachments := range []string{"/nonexistent", unreadable} {
		assert.Equal(t, 1, Process{CLI: "/bin/true", Stderr: io.Discard}.Run(nil, map[string]string{AttachmentsEnv: attachments}))
	}

	plugins := t.TempDir()
	for _, dir := range []string{"a/skills/x", "b/skills/x", "a/.claude-plugin", "b/.claude-plugin"} {
		require.NoError(t, os.MkdirAll(filepath.Join(plugins, dir), 0o755))
	}
	for _, dir := range []string{"a", "b"} {
		require.NoError(t, os.WriteFile(filepath.Join(plugins, dir, ".claude-plugin/plugin.json"), []byte(`{"name": "same"}`), 0o600))
	}
	assert.Equal(t, 1, Process{CLI: "/bin/true", Stderr: io.Discard}.Run(nil, map[string]string{
		IAEnv: Gemini, SkillsEnv: filepath.Join(plugins, "a") + ":" + filepath.Join(plugins, "b"),
	}))

	t.Setenv("TMPDIR", "/nonexistent")
	assert.Equal(t, 1, Process{CLI: "/bin/true", Stderr: io.Discard}.Run(nil, map[string]string{}))
}

func TestHandBack(t *testing.T) {
	project, handoff := t.TempDir(), t.TempDir()
	handBack(project, handoff)
	_, err := os.Stat(filepath.Join(handoff, Outgoing))
	assert.True(t, os.IsNotExist(err))
	assert.NoDirExists(t, project)
}

func TestInstructions(t *testing.T) {
	assert.Contains(t, Instructions(""), "# Where you run")
	assert.Contains(t, Instructions("/nonexistent"), "# Where you run")
}

func TestProjects(t *testing.T) {
	assert.Equal(t, "/c/projects", projects(map[string]string{"CLAUDE_CONFIG_DIR": "/c"}))
	assert.Equal(t, "/h/.claude/projects", projects(map[string]string{"HOME": "/h"}))
	home, _ := os.UserHomeDir()
	assert.Equal(t, filepath.Join(home, ".claude", "projects"), projects(map[string]string{}))
}

func TestProjectKey(t *testing.T) {
	assert.Equal(t, "-no-such-dir-a-b", ProjectKey("/no/such/dir.a_b"))
	long := "/" + strings.Repeat("a", 250)
	assert.Equal(t, ProjectKey(long)[:200]+"-feo44x", ProjectKey(long))
	assert.Equal(t, "endwpj", hash("/"+strings.Repeat("b", 240)+"x"))
}

func TestEnviron(t *testing.T) {
	assert.Equal(t, map[string]string{"A": "1=2", "B": ""}, Environ([]string{"A=1=2", "B"}))
	assert.Equal(t, "", which("nothing", ""))
}
