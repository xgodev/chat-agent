package agent

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// lineLimit is the longest stdout line read (a tool's parameters come in one line).
const lineLimit = 16 << 20

// dropped are env vars of the bot the CLI must not get: the Claude CLI prefers them over the
// user's OAuth token.
var dropped = map[string]bool{"ANTHROPIC_API_KEY": true, "ANTHROPIC_AUTH_TOKEN": true}

// Runner runs the agent's CLI with args and env (over the bot's own); line sees each stdout
// line as it comes. It returns the exit code and the stderr.
type Runner func(ctx context.Context, cli string, args []string, env map[string]string, line func(string)) (int, string, error)

// Run is the Runner of a real process. Its stdin stays open while the question runs: the
// wrapper runs as another user and cannot be signalled, so closing it is what makes the agent
// session stop the CLI (and delete the question's folders). A cancelled ctx closes it, sends
// SIGTERM (a process of the same user stops by it) and returns ctx's error at once.
func Run(ctx context.Context, cli string, args []string, env map[string]string, line func(string)) (int, string, error) {
	command := exec.Command(cli, args...) //nolint:gosec // reason: runs the agent's CLI
	command.Env = merge(os.Environ(), env)
	stdin, _ := command.StdinPipe()
	stdout, _ := command.StdoutPipe()
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		return 0, "", err
	}
	done := make(chan struct{})
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64<<10), lineLimit)
		for scanner.Scan() {
			line(scanner.Text())
		}
		_ = command.Wait()
		close(done)
	}()
	select {
	case <-done:
		_ = stdin.Close()
		return command.ProcessState.ExitCode(), stderr.String(), nil
	case <-ctx.Done():
		_ = stdin.Close()
		_ = command.Process.Signal(syscall.SIGTERM)
		return 0, "", ctx.Err()
	}
}

// merge returns the bot's env lines without the dropped ones, then env.
func merge(environ []string, env map[string]string) []string {
	result := make([]string, 0, len(environ)+len(env))
	for _, entry := range environ {
		key, _, _ := strings.Cut(entry, "=")
		if _, set := env[key]; !dropped[key] && !set {
			result = append(result, entry)
		}
	}
	for key, value := range env {
		result = append(result, key+"="+value)
	}
	return result
}
