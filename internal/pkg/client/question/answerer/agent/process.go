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

// allowed are the env vars of the bot that the wrapper and the agent session get: what a
// process needs to run (the image's PATH, locale, time zone, temp folder), the network setup
// the CLI needs to reach the internet (proxy, extra CAs) and the agent's HOME, which the
// wrapper reads. Every other var of the bot (its settings and their secrets) stays out: the
// session runs as the agent user, who can read its /proc/<pid>/environ.
var allowed = map[string]bool{
	"PATH": true, "HOME": true, "LANG": true, "LANGUAGE": true, "LC_ALL": true, "LC_CTYPE": true,
	"TZ": true, "TMPDIR": true, "CHAT_AGENT_AGENT_HOME": true,
	"HTTP_PROXY": true, "HTTPS_PROXY": true, "NO_PROXY": true,
	"http_proxy": true, "https_proxy": true, "no_proxy": true,
	"SSL_CERT_FILE": true, "SSL_CERT_DIR": true, "NODE_EXTRA_CA_CERTS": true,
}

// Runner runs the agent's CLI with args and env, over the allowed vars of the bot's own; line
// sees each stdout line as it comes. It returns the exit code and the stderr.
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

// merge returns the allowed lines of the bot's env that env does not set, then env.
func merge(environ []string, env map[string]string) []string {
	result := make([]string, 0, len(environ)+len(env))
	for _, entry := range environ {
		key, _, _ := strings.Cut(entry, "=")
		if _, set := env[key]; allowed[key] && !set {
			result = append(result, entry)
		}
	}
	for key, value := range env {
		result = append(result, key+"="+value)
	}
	return result
}
