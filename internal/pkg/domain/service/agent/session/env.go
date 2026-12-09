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
	// MCPConfigEnv is, for Claude, the --mcp-config JSON (the MCP servers and their tokens),
	// which goes to a file of the question: never on a command line, which every user reads.
	MCPConfigEnv = "CHAT_AGENT_MCP_CONFIG"
	// QuestionEnv is the question, which goes to the CLI's stdin: never on a command line,
	// which process monitors log.
	QuestionEnv = "CHAT_AGENT_QUESTION"
)

// Gemini is the IAEnv value of the Gemini CLI.
const Gemini = "gemini"

var kept = map[string]bool{
	proxy.URLEnv: true, proxy.TokenEnv: true, proxy.CAEnv: true, proxy.GCPEnv: true, SessionDirEnv: true, SessionIDEnv: true, OutputEnv: true, IAEnv: true,
	GeminiLoginEnv: true, InstructionsEnv: true, SkillsEnv: true, GeminiSettingsEnv: true,
	GeminiProjectEnv: true, InstructionsFileEnv: true, QuestionEnv: true, MCPConfigEnv: true,
}

// gcloud is the Google Cloud CLI, which the session wraps.
const gcloud = "gcloud"

// KubeconfigCommand is the first argument that has agent-session rewrite the question's
// kubeconfig instead of running a CLI: the gcloud wrapper runs it after each gcloud.
const KubeconfigCommand = "--chat-agent-kubeconfig"

// Bundles are where the system's certificate authorities may be, the first found is used.
var Bundles = []string{"/etc/ssl/certs/ca-certificates.crt", "/etc/pki/tls/certs/ca-bundle.crt", "/etc/ssl/cert.pem"}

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

// questionEnv returns, through f, the env of one question, which self (this program) runs.
//
// The person's credentials never reach this user: the bot hands only stand-ins and the
// settings that send the agent's HTTPS through its egress proxy (proxy.CAEnv, the authority
// to trust), git through its git paths and, with a Google Cloud login (proxy.GCPEnv), gcloud
// with the stand-in of an access token and kubectl to GKE clusters through the bot. gcloud and
// kubectl get a config and a kubeconfig of the question's own, so no question sees another
// user's login nor the pod's account.
func questionEnv(f *files, env map[string]string, secrets, self string) map[string]string {
	result := make(map[string]string, len(env))
	for key, value := range env {
		result[key] = value
	}
	if ca := take(result, proxy.CAEnv); ca != "" {
		for key, value := range caEnv(f, ca, secrets) {
			result[key] = value
		}
	}
	url, token := take(result, proxy.URLEnv), take(result, proxy.TokenEnv)
	if access := take(result, proxy.GCPEnv); access != "" {
		for key, value := range gcpEnv(f, access, url, token, secrets, self, result["PATH"]) {
			result[key] = value
		}
	}
	return result
}

// caEnv writes the egress proxy's authority and a bundle of it with the system's, and returns
// the settings that have Node, Python, curl and gcloud trust them.
func caEnv(f *files, ca, secrets string) map[string]string {
	own, bundle := filepath.Join(secrets, "ca.pem"), filepath.Join(secrets, "ca-bundle.pem")
	f.write(own, ca, 0o644)
	system := ""
	for _, path := range Bundles {
		if content, err := os.ReadFile(path); err == nil {
			system = string(content)
			break
		}
	}
	f.write(bundle, system+"\n"+ca, 0o644)
	return map[string]string{
		"NODE_EXTRA_CA_CERTS": own, "SSL_CERT_FILE": bundle, "REQUESTS_CA_BUNDLE": bundle,
		"CURL_CA_BUNDLE": bundle, "CLOUDSDK_CORE_CUSTOM_CA_CERTS_FILE": bundle,
	}
}

// gcpEnv writes the stand-in of an access token where gcloud reads it and, when gcloud is in
// path, a gcloud first in PATH that, after each run, points the GKE clusters of the kubeconfig
// at the bot.
func gcpEnv(f *files, access, url, token, secrets, self, path string) map[string]string {
	bin := filepath.Join(secrets, "bin")
	file := filepath.Join(secrets, "access_token")
	kubeconfig := filepath.Join(secrets, "kubeconfig")
	f.mkdir(bin, 0o755)
	f.write(file, access, 0o600)
	env := map[string]string{
		"CLOUDSDK_CONFIG":                 filepath.Join(secrets, "gcloud"),
		"CLOUDSDK_AUTH_ACCESS_TOKEN_FILE": file,
		"KUBECONFIG":                      kubeconfig,
		"PATH":                            bin + string(os.PathListSeparator) + path,
	}
	if real := which(gcloud, path); real != "" {
		f.write(filepath.Join(bin, gcloud), "#!/bin/sh\n"+quote(real)+" \"$@\"\ncode=$?\n"+
			proxy.TokenEnv+"="+quote(token)+" "+quote(self)+" "+KubeconfigCommand+" "+quote(kubeconfig)+" "+quote(url)+
			"\nexit $code\n", 0o755)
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
