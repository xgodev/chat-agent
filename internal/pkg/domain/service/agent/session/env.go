// Package session is what runs on the agent's side: one question's CLI, with the user's
// credentials.
//
// The bot starts the agent-session program (behind the image's wrapper, which switches to the
// agent user, whose traffic to the metadata server the pod refuses) as the CLI of each question
// and of each claude plugin command. Everything of a question is created here, by that user,
// and deleted at the end.
package session

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

// BotPrefixes start the bot's own settings (its tokens among them): the session drops every
// var that starts with one, but the ones below that the bot hands to the session.
var BotPrefixes = []string{"CHAT_AGENT_", "INTERNAL_PKG_", "BOOST_"}

// The env vars the bot hands to the session.
const (
	// InstructionsFileEnv is the bot's instructions in the downloaded marketplace, copied into
	// each question's folder as CLAUDE.md or GEMINI.md.
	InstructionsFileEnv = "CHAT_AGENT_INSTRUCTIONS_FILE"
	// GCPEnv is the user's Google Cloud credential (application default credentials JSON).
	GCPEnv = "CHAT_AGENT_GCP_CREDENTIALS"
	// AttachmentsEnv is the folder, written by the bot, with the files attached to the message.
	AttachmentsEnv = "CHAT_AGENT_ATTACHMENTS"
	// SessionDirEnv is the handoff folder of the session's transcript.
	SessionDirEnv = "CHAT_AGENT_SESSION_DIR"
	// SessionIDEnv is the session id.
	SessionIDEnv = "CHAT_AGENT_SESSION_ID"
	// OutputEnv is the folder, created by the bot, where the agent leaves the files of the
	// answer.
	OutputEnv = "CHAT_AGENT_OUTPUT_DIR"
	// IAEnv is gemini to run the Gemini CLI; unset runs the Claude CLI.
	IAEnv = "CHAT_AGENT_AGENT_IA"
	// GeminiLoginEnv is the user's ~/.gemini/oauth_creds.json.
	GeminiLoginEnv = "CHAT_AGENT_GEMINI_CREDENTIALS"
	// InstructionsEnv is, for Gemini, the system prompt and context appended to GEMINI.md.
	InstructionsEnv = "CHAT_AGENT_INSTRUCTIONS"
	// SkillsEnv is, for Gemini, the plugin folders (os.PathListSeparator) whose skills the
	// question links.
	SkillsEnv = "CHAT_AGENT_SKILLS"
	// GeminiSettingsEnv is, for Gemini, the question folder's .gemini/settings.json.
	GeminiSettingsEnv = "CHAT_AGENT_GEMINI_SETTINGS"
	// GeminiProjectEnv is the asking person's Google Cloud project, whose Gemini Code Assist
	// answers (their gemini_project credential).
	GeminiProjectEnv = entity.GeminiProjectEnv
	// QuestionEnv is the question, which goes to the CLI's stdin: never on a command line,
	// which process monitors log.
	QuestionEnv = "CHAT_AGENT_QUESTION"
)

// Gemini is the IAEnv value of the Gemini CLI.
const Gemini = "gemini"

var kept = map[string]bool{
	GCPEnv: true, SessionDirEnv: true, SessionIDEnv: true, OutputEnv: true, IAEnv: true,
	GeminiLoginEnv: true, InstructionsEnv: true, SkillsEnv: true, GeminiSettingsEnv: true,
	GeminiProjectEnv: true, InstructionsFileEnv: true, QuestionEnv: true,
}

// gkePlugin is the kubectl credential plugin that needs a flag to read a credential file.
const gkePlugin = "gke-gcloud-auth-plugin"

var gitLogins = [][3]string{
	{"https://gitlab.com", "oauth2", "GITLAB_TOKEN"},
	{"https://bitbucket.org", "x-bitbucket-api-token-auth", "BITBUCKET_TOKEN"},
}

// AgentEnv returns env without the bot's own settings, which the bot process passes down; only
// the question's settings stay.
func AgentEnv(env map[string]string) map[string]string {
	result := make(map[string]string, len(env))
	for key, value := range env {
		if kept[key] || !bot(key) {
			result[key] = value
		}
	}
	return result
}

// bot tells whether key is one of the bot's own settings.
func bot(key string) bool {
	for _, prefix := range BotPrefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// questionEnv returns, through f, the env of one question: the user's tokens, with gcloud, kubectl and git set up
// to use them.
//
// The GCP credential goes to a file in secrets, with a gcloud config and a kubeconfig of their
// own, so no question sees another user's login nor the pod's account. The GKE plugin only reads
// that file with --use_application_default_credentials, so a wrapper that adds the flag comes
// first in PATH. Git gets a credential helper per host that answers with the user's token.
func questionEnv(f *files, env map[string]string, secrets string) map[string]string {
	result := make(map[string]string, len(env))
	for key, value := range env {
		result[key] = value
	}
	if credentials, ok := result[GCPEnv]; ok {
		delete(result, GCPEnv)
		for key, value := range gcpEnv(f, credentials, secrets, result["PATH"]) {
			result[key] = value
		}
	}
	count := 0
	for _, login := range gitLogins {
		if _, ok := result[login[2]]; !ok {
			continue
		}
		result["GIT_CONFIG_KEY_"+strconv.Itoa(count)] = "credential." + login[0] + ".helper"
		result["GIT_CONFIG_VALUE_"+strconv.Itoa(count)] = fmt.Sprintf(
			`!f() { test "$1" = get && printf 'username=%s\npassword=%%s\n' "$%s"; }; f`, login[1], login[2])
		count++
	}
	if count > 0 {
		result["GIT_CONFIG_COUNT"] = strconv.Itoa(count)
		result["GIT_TERMINAL_PROMPT"] = "0"
	}
	return result
}

func gcpEnv(f *files, credentials, secrets, path string) map[string]string {
	adc := filepath.Join(secrets, "application_default_credentials.json")
	f.write(adc, credentials, 0o600)
	env := map[string]string{
		"GOOGLE_APPLICATION_CREDENTIALS":         adc,
		"CLOUDSDK_AUTH_CREDENTIAL_FILE_OVERRIDE": adc,
		"CLOUDSDK_CONFIG":                        filepath.Join(secrets, "gcloud"),
		"KUBECONFIG":                             filepath.Join(secrets, "kubeconfig"),
	}
	if plugin := which(gkePlugin, os.Getenv("PATH")); plugin != "" {
		bin := filepath.Join(secrets, "bin")
		f.mkdir(bin, 0o755)
		f.write(filepath.Join(bin, gkePlugin), fmt.Sprintf("#!/bin/sh\nexec %q --use_application_default_credentials \"$@\"\n", plugin), 0o755)
		env["PATH"] = bin + string(os.PathListSeparator) + path
	}
	return env
}

// which returns the executable name in the folders of path, empty when none.
func which(name, path string) string {
	for _, dir := range filepath.SplitList(path) {
		file := filepath.Join(dir, name)
		if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return file
		}
	}
	return ""
}

// Environ returns the KEY=value lines of os.Environ as a map.
func Environ(lines []string) map[string]string {
	env := make(map[string]string, len(lines))
	for _, line := range lines {
		key, value, _ := strings.Cut(line, "=")
		env[key] = value
	}
	return env
}
