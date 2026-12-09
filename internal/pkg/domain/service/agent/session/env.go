// Package session is what runs on the agent's side: one question's CLI, with the user's
// credentials.
//
// The bot starts the agent-session program (behind the image's wrapper, which switches to the
// agent user, whose traffic to the metadata server the pod refuses) as the CLI of each question
// and of each claude plugin command. Everything of a question is created here, by that user,
// and deleted at the end.
package session

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
)

// BotPrefixes start the bot's own settings (its tokens among them): the session drops every
// var that starts with one, but the ones below that the bot hands to the session.
var BotPrefixes = []string{"CHAT_AGENT_", "INTERNAL_PKG_", "BOOST_"}

// The env vars the bot hands to the session.
const (
	// InstructionsFileEnv is the bot's instructions in the downloaded marketplace, copied into
	// each question's folder as CLAUDE.md or GEMINI.md.
	InstructionsFileEnv = "CHAT_AGENT_INSTRUCTIONS_FILE"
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
	proxy.URLEnv: true, proxy.TokenEnv: true, SessionDirEnv: true, SessionIDEnv: true, OutputEnv: true, IAEnv: true,
	GeminiLoginEnv: true, InstructionsEnv: true, SkillsEnv: true, GeminiSettingsEnv: true,
	GeminiProjectEnv: true, InstructionsFileEnv: true, QuestionEnv: true,
}

// Programs the session puts first in PATH for Google Cloud.
const (
	// gkePlugin is kubectl's credential plugin of GKE clusters.
	gkePlugin = "gke-gcloud-auth-plugin"
	// gcloud is the Google Cloud CLI.
	gcloud = "gcloud"
)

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

// questionEnv returns, through f, the env of one question: with a credential proxy for Google
// Cloud (proxy.URLEnv), gcloud and kubectl set up to ask it for the person's access token.
//
// The person's logins never reach this user: the bot keeps them and hands only a token of the
// question; git comes set up by the bot. gcloud and kubectl get a config and a kubeconfig of the
// question's own, so no question sees another user's login nor the pod's account.
func questionEnv(f *files, env map[string]string, secrets string) map[string]string {
	result := make(map[string]string, len(env))
	for key, value := range env {
		result[key] = value
	}
	url, token := take(result, proxy.URLEnv), take(result, proxy.TokenEnv)
	if url != "" {
		for key, value := range gcpEnv(f, url, token, secrets, result["PATH"]) {
			result[key] = value
		}
	}
	return result
}

// gcpEnv writes, first in PATH, a gke-gcloud-auth-plugin that answers kubectl with the proxy's
// ExecCredential and, when gcloud is in path, a gcloud that writes a fresh access token to its
// access token file before each run.
func gcpEnv(f *files, url, token, secrets, path string) map[string]string {
	bin := filepath.Join(secrets, "bin")
	access := filepath.Join(secrets, "access_token")
	fetch := func(endpoint string) string {
		return "curl -fsS -H " + quote("Authorization: Bearer "+token) + " " + quote(url+endpoint)
	}
	f.mkdir(bin, 0o755)
	f.write(filepath.Join(bin, gkePlugin), "#!/bin/sh\nexec "+fetch(proxy.GCPKubernetesPath)+"\n", 0o755)
	env := map[string]string{
		"CLOUDSDK_CONFIG": filepath.Join(secrets, "gcloud"),
		"KUBECONFIG":      filepath.Join(secrets, "kubeconfig"),
		"PATH":            bin + string(os.PathListSeparator) + path,
	}
	if real := which(gcloud, path); real != "" {
		f.write(filepath.Join(bin, gcloud), "#!/bin/sh\n"+fetch(proxy.GCPTokenPath)+" -o "+quote(access)+
			" || exit 1\nexec "+quote(real)+" \"$@\"\n", 0o755)
		env["CLOUDSDK_AUTH_ACCESS_TOKEN_FILE"] = access
	}
	return env
}

// quote returns s as one shell word.
func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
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
