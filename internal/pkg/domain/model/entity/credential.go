package entity

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// TokenCommand is the slash command that saves a user's token.
const TokenCommand = "token"

// Inline returns line between backticks, right after the text that introduces it.
func Inline(line string) string {
	return " `" + line + "`"
}

// OAuthServer is a remote MCP server each person logs into with OAuth 2.1, from the chat.
//
// The bot registers itself as a public client (Register, no secret), sends the person to
// Authorize (PKCE S256, Scope, Resource and any extra Params the server wants in the query),
// trades the code at Token on its own callback and refreshes the token there. The agent
// reaches MCPURL with the person's access token as a Bearer header.
type OAuthServer struct {
	// MCPURL is the MCP server the agent reaches.
	MCPURL string
	// Authorize is the authorization endpoint.
	Authorize string
	// Token is the token endpoint.
	Token string
	// Register is the dynamic client registration endpoint.
	Register string
	// Scope is the scope asked for, empty for none.
	Scope string
	// Resource is the resource indicator, empty for none.
	Resource string
	// Params are extra query parameters of the authorization link.
	Params map[string]string
}

// NotAFile is the problem of a pasted value that is not a JSON file.
const NotAFile = "this is not the content of the file (it must start with { and end with })."

// Incomplete is the problem of a pasted JSON file that misses a field.
const Incomplete = "the file came incomplete: copy all of it."

// TokenCheck is what a pasted token must look like.
//
// Equals (field: value) and Required (non-empty fields) make the token a JSON object; Pattern
// is a regex the whole (trimmed) token must match. Message, when set, is the one answer for
// every problem.
type TokenCheck struct {
	// Required are the fields the JSON token must hold, not empty.
	Required []string
	// Equals are the fields the JSON token must hold with these values.
	Equals map[string]string
	// Pattern is the regex the whole token must match, empty for any.
	Pattern *regexp.Regexp
	// Message replaces every problem, empty to keep each one's own.
	Message string
}

// Problem returns why token is not usable, empty when it is.
func (c TokenCheck) Problem(token string) string {
	found := c.problem(token)
	if found != "" && c.Message != "" {
		return c.Message
	}
	return found
}

func (c TokenCheck) problem(token string) string {
	if c.Pattern != nil && !c.Pattern.MatchString(strings.TrimSpace(token)) {
		return "this does not look like the token the steps make."
	}
	if len(c.Required) == 0 && len(c.Equals) == 0 {
		return ""
	}
	var data any
	if json.Unmarshal([]byte(token), &data) != nil {
		return NotAFile
	}
	object, ok := data.(map[string]any)
	if !ok {
		return "this is not the file the steps make."
	}
	for key, value := range c.Equals {
		if text, ok := object[key].(string); !ok || text != value {
			return "this is not the file the steps make."
		}
	}
	for _, key := range c.Required {
		if !truthy(object[key]) {
			return Incomplete
		}
	}
	return ""
}

// truthy tells whether a JSON value is neither missing, null, false, zero nor empty.
func truthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	}
	// A JSON number.
	return value != 0.0
}

// RefreshTokenPlaceholder is the placeholder of the refresh token in a TokenRefresh body.
const RefreshTokenPlaceholder = "{refresh_token}"

// TokenRefresh is a pasted login the bot renews with its refresh token before it expires.
//
// The person pastes a JSON login (access_token, and refresh_token and expires_in in seconds to
// be renewable), URL-encoded or not, maybe as a cookie <Cookie>=<value>; or a bare access token
// matching Bare (not renewable). The bot renews it by POSTing Body (JSON, or a form with Form)
// to URL, every string {refresh_token} in it replaced; the new login sits at Answer (dot path,
// empty: the whole answer; a string there is a JSON login). Renewed Margin seconds before it
// expires, and once right when saved (OnSave), since a single-use refresh token the person's
// browser also holds would be spent by whichever renews first.
type TokenRefresh struct {
	// URL is where the renewal is POSTed.
	URL string
	// Body is the renewal body, with {refresh_token} placeholders.
	Body map[string]any
	// Form sends Body as a form instead of JSON.
	Form bool
	// Answer is the dot path of the new login in the renewal answer.
	Answer string
	// Margin is how many seconds before it expires the login is renewed.
	Margin int
	// OnSave renews the login right when it is saved.
	OnSave bool
	// Cookie is the cookie name the login may be pasted with.
	Cookie string
	// Bare is the regex of a bare access token, nil when none is accepted.
	Bare *regexp.Regexp
}

// Parse returns the login in a pasted value, nil when it holds none.
func (r TokenRefresh) Parse(value string) map[string]any {
	text := strings.TrimSpace(value)
	if r.Cookie != "" {
		text = strings.TrimPrefix(text, r.Cookie+"=")
	}
	if decoded, err := url.PathUnescape(text); err == nil && strings.HasPrefix(decoded, "{") {
		text = decoded
	}
	if !strings.HasPrefix(text, "{") {
		if r.Bare != nil && r.Bare.MatchString(text) {
			return map[string]any{"access_token": text}
		}
		return nil
	}
	var data any
	if json.Unmarshal([]byte(text), &data) != nil {
		return nil
	}
	return Login(data)
}

// Filled returns Body with every string {refresh_token} replaced by refreshToken.
func (r TokenRefresh) Filled(refreshToken string) map[string]any {
	filled, _ := fill(r.Body, refreshToken).(map[string]any)
	return filled
}

// Renewed returns the login in the renewal answer, nil when it holds none.
func (r TokenRefresh) Renewed(answer any) map[string]any {
	found := answer
	for _, key := range strings.Split(r.Answer, ".") {
		if key == "" {
			continue
		}
		object, _ := found.(map[string]any)
		found = object[key]
	}
	if text, ok := found.(string); ok {
		if json.Unmarshal([]byte(text), &found) != nil {
			return nil
		}
	}
	return Login(found)
}

// Login returns data when it is a JSON login: an object with a string access_token.
func Login(data any) map[string]any {
	object, ok := data.(map[string]any)
	if !ok {
		return nil
	}
	if _, ok := object["access_token"].(string); !ok {
		return nil
	}
	return object
}

func fill(value any, refreshToken string) any {
	switch v := value.(type) {
	case string:
		return strings.ReplaceAll(v, RefreshTokenPlaceholder, refreshToken)
	case map[string]any:
		filled := make(map[string]any, len(v))
		for key, item := range v {
			filled[key] = fill(item, refreshToken)
		}
		return filled
	case []any:
		filled := make([]any, len(v))
		for i, item := range v {
			filled[i] = fill(item, refreshToken)
		}
		return filled
	}
	return value
}

// CredentialKind is a kind of user credential: the env var the agent gets it in, and how to
// make one.
//
// Title, Steps and Sample are shown to the user as they are, written for them; every command
// they run goes through Inline. Sample is how the token starts, to show where it goes. Use tells
// the agent what the credential lets it do (empty: nothing to tell). Check returns why a pasted
// value is not usable, empty when it is. EmailEnv, when set, is the env var that gets the asking
// user's email next to the token. OAuth kinds are never pasted: the person authorizes in the
// browser through a link made for them. Refresh kinds are a pasted login the bot keeps and
// renews: the agent gets only its access token.
type CredentialKind struct {
	// Name is the kind, as /token names it.
	Name string
	// Env is the env var the agent gets the credential in.
	Env string
	// Title heads the steps.
	Title string
	// Steps are how the user makes the credential.
	Steps []string
	// Sample is how the token starts.
	Sample string
	// Use tells the agent what the credential lets it do.
	Use string
	// Check returns why a pasted value is not usable, empty when it is; nil accepts all.
	Check func(token string) string
	// Button is the label of the login button of a kind made by login.
	Button string
	// Account is the account the login button signs in with.
	Account string
	// EmailEnv is the env var of the asking user's email, empty for none.
	EmailEnv string
	// OAuth is the MCP server of an oauth kind, nil for a pasted one.
	OAuth *OAuthServer
	// Refresh renews a pasted login, nil when it is kept as pasted.
	Refresh *TokenRefresh
}

// Problem returns why a pasted token is not usable, empty when it is.
func (k CredentialKind) Problem(token string) string {
	if k.Check == nil {
		return ""
	}
	return k.Check(token)
}

// LoginGuide is the step of a kind made by login: which account to enter with.
func (k CredentialKind) LoginGuide() string {
	return fmt.Sprintf("*%s*: sign in with %s.", k.Button, k.Account)
}

// Guide returns the numbered steps to make the token, ending with the /token message to send.
// An oauth kind ends with link instead, the authorization made for the user.
func (k CredentialKind) Guide(link string) string {
	last := fmt.Sprintf("Here, in a private message to me, send /%s %s followed by the token,"+
		" like this:", TokenCommand, k.Name) +
		Inline(fmt.Sprintf("/%s %s %s...", TokenCommand, k.Name, k.Sample))
	if k.OAuth != nil {
		last = "Open this link (only yours, valid for 1 hour) and authorize: " + link
	}
	steps := append(append([]string{}, k.Steps...), last)
	lines := make([]string, len(steps))
	for i, step := range steps {
		lines[i] = fmt.Sprintf("%d. %s", i+1, step)
	}
	return fmt.Sprintf("*%s*\n%s", k.Title, strings.Join(lines, "\n"))
}

// GeminiCLI is the command that runs the Gemini CLI.
const GeminiCLI = "npx -y @google/gemini-cli"

// GeminiProjectKind is the credential kind of the person's own Google Cloud project, the one
// their Gemini answers run on (Gemini Code Assist answers a company account only through a
// project where that person may use it).
const GeminiProjectKind = "gemini_project"

// GeminiProjectEnv is the env var the agent session gets the person's project in.
const GeminiProjectEnv = "CHAT_AGENT_GEMINI_PROJECT"

// ProjectPlaceholder stands for the person's project in the Gemini login command until they
// save it.
const ProjectPlaceholder = "my-project-id"

// projectID is a Google Cloud project ID: 6 to 30 lowercase letters, digits and inner hyphens,
// starting with a letter, maybe after a legacy domain prefix (example.com:).
var projectID = regexp.MustCompile(`^([a-z0-9.-]+:)?[a-z][a-z0-9-]{4,28}[a-z0-9]$`)

// Builtins returns the AI logins, claude and gemini, and the person's Gemini project.
func Builtins() map[string]CredentialKind {
	claude := CredentialKind{
		Name:  "claude",
		Env:   "CLAUDE_CODE_OAUTH_TOKEN",
		Title: "Claude token (answers use your own Claude subscription)",
		Steps: []string{
			"Install Claude Code on your computer (Windows, Mac or Linux): https://claude.com/claude-code",
			"Open the terminal (on Windows, PowerShell; on Mac, the Terminal app) and run:" +
				Inline("claude setup-token"),
			"The browser opens: sign in with your Claude account and authorize.",
			"Back in the terminal, copy the token it shows (it starts with sk-ant-oat and lasts 1 year).",
		},
		Sample:  "sk-ant-oat",
		Button:  "Use Claude",
		Account: "your Claude account (it needs a Claude subscription)",
	}
	project := CredentialKind{
		Name:  GeminiProjectKind,
		Env:   GeminiProjectEnv,
		Title: "Your Google Cloud project for Gemini (answers run on your own project)",
		Steps: []string{
			"Open https://console.cloud.google.com and, in the project picker at the top, choose the" +
				" Google Cloud project where you use Gemini Code Assist.",
			"Copy its project ID (the ID column, like my-project-123; not the project name).",
			"You need the role Gemini for Google Cloud User (roles/cloudaicompanion.user) on that" +
				" project; if Gemini answers permission denied, ask your Google Cloud admin for it.",
		},
		Sample: "my-project-123",
		Check:  checkProject,
	}
	gemini := GeminiLogin("")
	return map[string]CredentialKind{claude.Name: claude, gemini.Name: gemini, project.Name: project}
}

// GeminiLogin returns the gemini kind, whose login command runs in project, the person's
// saved project (empty: ProjectPlaceholder, to replace with theirs).
func GeminiLogin(project string) CredentialKind {
	return CredentialKind{
		Name:  "gemini",
		Env:   "CHAT_AGENT_GEMINI_CREDENTIALS",
		Title: "Gemini login (answers use your own Google account)",
		Steps: []string{
			"Install Node.js on your computer: https://nodejs.org",
			geminiLogin(project),
			"Choose Sign in with Google, sign in with your company Google account and, when it shows" +
				" Plan: Gemini Code Assist, leave with /quit.",
			"Copy the whole content of the login file. On Mac and Linux:" +
				Inline("cat ~/.gemini/oauth_creds.json") + "\nOn Windows (PowerShell):" +
				Inline(`Get-Content $env:USERPROFILE\.gemini\oauth_creds.json`),
		},
		Sample:  "{",
		Check:   checkGemini,
		Button:  "Use Gemini",
		Account: "your company Google account",
	}
}

// geminiLogin is the step that runs the Gemini CLI in the person's Google Cloud project, as a
// company account logs in only through one.
func geminiLogin(project string) string {
	intro := "Open the terminal and run the command below. On Mac and Linux:"
	if project == "" {
		project = ProjectPlaceholder
		intro = fmt.Sprintf("Open the terminal and run the command below, with your project ID"+
			" (/%s %s) in place of %s. On Mac and Linux:", TokenCommand, GeminiProjectKind, project)
	}
	return intro + Inline(fmt.Sprintf("GOOGLE_CLOUD_PROJECT=%s %s", project, GeminiCLI)) +
		"\nOn Windows (PowerShell):" +
		Inline(fmt.Sprintf(`$env:GOOGLE_CLOUD_PROJECT="%s"; %s`, project, GeminiCLI))
}

// checkProject wants a Google Cloud project ID.
func checkProject(token string) string {
	if !projectID.MatchString(strings.TrimSpace(token)) {
		return "this is not a Google Cloud project ID (like my-project-123: lowercase letters," +
			" digits and hyphens)."
	}
	return ""
}

// checkGemini wants the oauth_creds.json the Gemini CLI writes after the login.
func checkGemini(token string) string {
	var data any
	if json.Unmarshal([]byte(token), &data) != nil {
		return NotAFile
	}
	object, _ := data.(map[string]any)
	if !truthy(object["refresh_token"]) {
		return Incomplete
	}
	return ""
}
