package session

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

// Handoff files of a session's transcript.
const (
	// Incoming is the saved transcript, written by the bot for the agent user.
	Incoming = "incoming.jsonl"
	// Outgoing is the transcript after the question, written by the agent user.
	Outgoing = "outgoing.jsonl"
)

//go:embed instructions.md
var defaultInstructions string

var geminiUserSettings = `{"security": {"auth": {"selectedType": "oauth-personal"}}}`

// readFile reads an attachment; tests replace it to fail a read whatever the file mode.
var readFile = os.ReadFile

// Instructions returns the bot's instructions: the file at path (the marketplace's copy) when
// it can be read, else the program's own. Read on every question, so a new marketplace commit
// changes the next question without a new image.
func Instructions(path string) string {
	if path != "" {
		if text, err := os.ReadFile(path); err == nil {
			return string(text)
		}
	}
	return defaultInstructions
}

// Process runs one question's CLI.
//
// CLI is the program to run; empty runs claude, or gemini with IAEnv, found in the question's
// PATH. Stop is the bot's pipe: when it ends, the CLI gets SIGTERM (the bot cannot signal this
// process, which runs as another user). Stdout and Stderr are the CLI's.
type Process struct {
	// CLI is the program to run, empty for the one IAEnv names.
	CLI string
	// Stop ends when the bot stops the question.
	Stop io.Reader
	// Stdout is where the CLI writes its events.
	Stdout io.Writer
	// Stderr is where the CLI writes its errors.
	Stderr io.Writer
	// Self is this program, which the gcloud wrapper runs to rewrite the kubeconfig.
	Self string
}

// Run runs the CLI with args in an empty folder of its own and returns its exit code.
//
// The folder gets the bot's instructions (that it runs on a server, not on the asking user's
// machine) and, in attachments/, a copy of the files the bot left in the folder named by
// AttachmentsEnv, so they belong to this user. The CLI's stdin gets only QuestionEnv. SIGTERM
// and SIGINT go to the CLI, so the folders are deleted when the bot stops it.
//
// With a session handoff (SessionDirEnv and SessionIDEnv), the saved transcript goes where the
// CLI resumes from, and at the end the new one goes back to the handoff folder; the CLI's copy
// is deleted. With IAEnv = gemini, the Gemini CLI runs instead, resuming from
// session-*-<first 8 of the id>.jsonl, the name it looks for.
func (p Process) Run(args []string, env map[string]string) int {
	code, err := p.run(args, env)
	if err != nil {
		_, _ = fmt.Fprintf(p.Stderr, "agent-session: %v\n", err)
		return 1
	}
	return code
}

func (p Process) run(args []string, env map[string]string) (int, error) {
	userEnv := AgentEnv(env)
	handoff, session := take(userEnv, SessionDirEnv), take(userEnv, SessionIDEnv)
	gemini := take(userEnv, IAEnv) == Gemini
	text := Instructions(take(userEnv, InstructionsFileEnv))
	question := take(userEnv, QuestionEnv)
	root, err := os.MkdirTemp("", "question-")
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.RemoveAll(root) }()
	workdir, secrets := filepath.Join(root, "work"), filepath.Join(root, "secrets")
	f := &files{}
	f.mkdir(workdir, 0o755)
	f.mkdir(secrets, 0o700)
	if attachments := env[AttachmentsEnv]; attachments != "" {
		f.copyDir(attachments, filepath.Join(workdir, entity.FilesFolder))
	}
	full := questionEnv(f, userEnv, secrets, p.Self)
	temp := filepath.Join(root, "tmp")
	f.mkdir(temp, 0o700)
	full["TMPDIR"] = temp
	if config := take(full, MCPConfigEnv); config != "" {
		file := filepath.Join(secrets, "mcp.json")
		f.write(file, config, 0o600)
		args = append(append([]string{}, args...), "--mcp-config", file)
	}
	program, project, saved := p.CLI, "", ""
	if gemini {
		project = geminiSetup(f, full, workdir, secrets, text)
		program = or(program, which(Gemini, full["PATH"]), Gemini)
		saved = "session-resumed-" + prefix(session, 8) + ".jsonl"
	} else {
		if question == "" {
			// A plugin command of the bot: it installs where the questions read.
			defer share(full["HOME"])
		} else {
			claudeHome(f, full, secrets)
		}
		f.write(filepath.Join(workdir, "CLAUDE.md"), text, 0o644)
		project = filepath.Join(projects(full), ProjectKey(workdir))
		program = or(program, which("claude", full["PATH"]), "claude")
		saved = session + ".jsonl"
	}
	if handoff != "" && session != "" {
		if content, err := os.ReadFile(filepath.Join(handoff, Incoming)); err == nil {
			f.mkdir(project, 0o700)
			f.write(filepath.Join(project, saved), string(content), 0o600)
		}
		defer handBack(project, handoff)
	}
	if f.err != nil {
		return 0, f.err
	}
	return p.start(program, args, workdir, full, question)
}

func (p Process) start(program string, args []string, workdir string, env map[string]string, question string) (int, error) {
	child := exec.Command(program, args...) //nolint:gosec // reason: runs the agent's CLI
	child.Dir = workdir
	child.Env = list(env)
	child.Stdin = strings.NewReader(question)
	child.Stdout, child.Stderr = p.Stdout, p.Stderr
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	if err := child.Start(); err != nil {
		return 0, err
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case sig := <-signals:
				_ = child.Process.Signal(sig)
			case <-done:
				return
			}
		}
	}()
	if p.Stop != nil {
		go func() {
			_, _ = io.Copy(io.Discard, p.Stop)
			select {
			case <-done:
			default:
				_ = child.Process.Signal(syscall.SIGTERM)
			}
		}()
	}
	_ = child.Wait()
	return child.ProcessState.ExitCode(), nil
}

// geminiSetup sets one Gemini question up; it returns where its transcripts go.
//
// The user's login goes to a HOME of its own in secrets. The question's folder gets GEMINI.md
// (the bot's instructions plus InstructionsEnv), .gemini/settings.json and a link in
// .gemini/skills to every skill of the plugins, named <plugin>-<skill>.
func geminiSetup(f *files, env map[string]string, workdir, secrets, instructions string) string {
	home := filepath.Join(secrets, "home")
	config := filepath.Join(home, ".gemini")
	skills := filepath.Join(workdir, ".gemini", "skills")
	if extra := take(env, InstructionsEnv); extra != "" {
		instructions = strings.TrimRight(instructions, " \t\r\n") + "\n\n" + extra + "\n"
	}
	f.mkdir(config, 0o700)
	f.mkdir(skills, 0o755)
	f.write(filepath.Join(config, "oauth_creds.json"), take(env, GeminiLoginEnv), 0o600)
	f.write(filepath.Join(config, "settings.json"), geminiUserSettings, 0o600)
	f.write(filepath.Join(workdir, "GEMINI.md"), instructions, 0o644)
	f.write(filepath.Join(workdir, ".gemini", "settings.json"), or(take(env, GeminiSettingsEnv), "{}"), 0o600)
	for _, plugin := range filepath.SplitList(take(env, SkillsEnv)) {
		// A plugin that only brings MCP servers has no skills.
		entries, _ := os.ReadDir(filepath.Join(plugin, "skills"))
		name := pluginName(plugin)
		for _, skill := range entries {
			f.link(filepath.Join(plugin, "skills", skill.Name()), filepath.Join(skills, name+"-"+skill.Name()))
		}
	}
	if project := take(env, GeminiProjectEnv); project != "" {
		env["GOOGLE_CLOUD_PROJECT"] = project
	}
	env["HOME"] = home
	env["GEMINI_CLI_TRUST_WORKSPACE"] = "true"
	// The CLI relaunches itself with a bigger heap: a second node start (~14 s).
	env["GEMINI_CLI_NO_RELAUNCH"] = "true"
	return filepath.Join(config, "tmp", filepath.Base(workdir), "chats")
}

// claudeHome gives a Claude question a HOME of its own in secrets: each question runs as a
// user of its own, which cannot write the agent's HOME, and a HOME the questions shared would
// let one leave settings for the next. The plugins and the user settings that the bot's plugin
// commands installed in the agent's HOME are linked, to be read.
func claudeHome(f *files, env map[string]string, secrets string) {
	agent := filepath.Join(env["HOME"], ".claude")
	config := filepath.Join(secrets, "home", ".claude")
	f.mkdir(config, 0o700)
	for _, name := range shared {
		if _, err := os.Lstat(filepath.Join(agent, name)); err == nil {
			f.link(filepath.Join(agent, name), filepath.Join(config, name))
		}
	}
	env["HOME"] = filepath.Dir(config)
}

// shared are what the questions read of the agent's Claude config.
var shared = []string{"plugins", "settings.json"}

// share lets the question users (group agent) read what a plugin command installed in home:
// passing through home and its .claude, and the plugins and the user settings (a program stays
// one they can run). Nothing else of home.
func share(home string) {
	config := filepath.Join(home, ".claude")
	for _, folder := range []string{home, config} {
		if info, err := os.Stat(folder); err == nil {
			_ = os.Chmod(folder, info.Mode().Perm()|0o010)
		}
	}
	for _, name := range shared {
		_ = filepath.Walk(filepath.Join(config, name), func(path string, info fs.FileInfo, err error) error {
			if err != nil || info.Mode()&fs.ModeSymlink != 0 {
				return nil //nolint:nilerr // reason: what cannot be read stays as it is
			}
			mode := fs.FileMode(0o040)
			if info.IsDir() || info.Mode()&0o100 != 0 {
				mode = 0o050
			}
			_ = os.Chmod(path, info.Mode().Perm()|mode)
			return nil
		})
	}
}

// pluginName returns the name in the plugin's manifest, else its folder's name. An installed
// plugin sits in a folder named after its version.
func pluginName(plugin string) string {
	var manifest struct {
		Name *string `json:"name"`
	}
	data, err := os.ReadFile(filepath.Join(plugin, ".claude-plugin", "plugin.json"))
	if err == nil && json.Unmarshal(data, &manifest) == nil && manifest.Name != nil {
		return *manifest.Name
	}
	return filepath.Base(plugin)
}

// projects returns where the Claude CLI with env keeps transcripts, one folder per working
// directory.
func projects(env map[string]string) string {
	if config := env["CLAUDE_CONFIG_DIR"]; config != "" {
		return filepath.Join(config, "projects")
	}
	home := env["HOME"]
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, ".claude", "projects")
}

var unsafe = regexp.MustCompile(`[^a-zA-Z0-9]`)

// maxKey is the longest project folder name before the CLI cuts it and adds a hash.
const maxKey = 200

// ProjectKey returns the folder name the Claude CLI keeps the transcripts of dir in.
func ProjectKey(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	key := unsafe.ReplaceAllString(dir, "-")
	if len(key) <= maxKey {
		return key
	}
	return key[:maxKey] + "-" + hash(dir)
}

// hash is the CLI's 32-bit string hash in base 36.
func hash(s string) string {
	var h int32
	for _, char := range s {
		h = (h << 5) - h + int32(char)
	}
	value := int64(h)
	if value < 0 {
		value = -value
	}
	return strconv.FormatInt(value, 36)
}

// handBack copies the newest transcript of the question's folder to the bot and deletes the
// CLI's copy. The folder is new for each question, so it only holds this session (a resume that
// forks writes a new file, hence the newest).
func handBack(project, handoff string) {
	defer func() { _ = os.RemoveAll(project) }()
	transcripts, _ := filepath.Glob(filepath.Join(project, "*.jsonl"))
	newest, when := "", time.Time{}
	for _, transcript := range transcripts {
		if info, err := os.Stat(transcript); err == nil && !info.ModTime().Before(when) {
			newest, when = transcript, info.ModTime()
		}
	}
	content, err := os.ReadFile(newest)
	if err != nil {
		return
	}
	outgoing := filepath.Join(handoff, Outgoing)
	if os.WriteFile(outgoing, content, 0o644) == nil { //nolint:gosec // reason: the bot, another user, reads it
		_ = os.Chmod(outgoing, 0o644)
	}
}

// files does the file work of a question, keeping the first error: after it, nothing is done.
type files struct {
	err error
}

func (f *files) mkdir(path string, mode os.FileMode) {
	if f.err == nil {
		f.err = os.MkdirAll(path, mode)
	}
}

func (f *files) write(path, text string, mode os.FileMode) {
	if f.err == nil {
		f.err = os.WriteFile(path, []byte(text), mode)
	}
}

func (f *files) link(target, path string) {
	if f.err == nil {
		f.err = os.Symlink(target, path)
	}
}

// copyDir copies the regular files of from (and its folders) into to.
func (f *files) copyDir(from, to string) {
	if f.err == nil {
		f.err = walk(from, to)
	}
}

// walk copies the regular files of from (and its folders) into to.
func walk(from, to string) error {
	return filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(from, path)
		target := filepath.Join(to, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		content, err := readFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, content, 0o644)
	})
}

func take(env map[string]string, key string) string {
	value := env[key]
	delete(env, key)
	return value
}

// or returns the first value that is not empty, else the last.
func or(values ...string) string {
	for _, value := range values[:len(values)-1] {
		if value != "" {
			return value
		}
	}
	return values[len(values)-1]
}

func prefix(s string, n int) string {
	if len(s) < n {
		return s
	}
	return s[:n]
}

func list(env map[string]string) []string {
	result := make([]string, 0, len(env))
	for key, value := range env {
		result = append(result, key+"="+value)
	}
	sort.Strings(result)
	return result
}
