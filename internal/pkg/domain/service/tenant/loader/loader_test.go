package loader

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

// base is a minimal valid tenant entry.
func base() map[string]any {
	return map[string]any{
		"models":        map[string]any{"claude": "opus", "gemini": "pro"},
		"tools":         []any{"Read"},
		"max_turns":     5,
		"system_prompt": "be brief",
		"credentials":   []any{},
	}
}

func tenant(t *testing.T, entry map[string]any) []byte {
	t.Helper()
	data, err := json.Marshal(map[string]any{"acme": entry})
	require.NoError(t, err)
	return data
}

func with(changes map[string]any) map[string]any {
	entry := base()
	for key, value := range changes {
		if value == nil {
			delete(entry, key)
			continue
		}
		entry[key] = value
	}
	return entry
}

func token(fields map[string]any) map[string]any {
	return with(map[string]any{"tokens": map[string]any{"jira": fields}})
}

func TestParseMinimal(t *testing.T) {
	command, err := Parse(tenant(t, base()))
	require.NoError(t, err)
	assert.Equal(t, "acme", command.Name)
	assert.Equal(t, entity.DefaultIA, command.IA)
	assert.Equal(t, "opus", command.Model)
	assert.Equal(t, []string{"Read"}, command.Tools)
	assert.Equal(t, 5, command.MaxTurns)
	assert.Equal(t, "be brief", command.SystemPrompt)
	assert.Equal(t, entity.DefaultInstructions, command.Instructions)
	assert.Empty(t, command.Tokens)
}

func TestParseFull(t *testing.T) {
	entry := with(map[string]any{
		"credentials":             []any{"jira", "claude"},
		"optional_credentials":    []any{"sso"},
		"instructions":            "do it",
		"allowed_sites":           []any{"example.com"},
		"dependency_marketplaces": map[string]any{"base": "https://git/base.git"},
		"whole_marketplaces":      []any{"base"},
		"issues_project":          "group/issues",
		"docs_path":               "docs",
		"tokens": map[string]any{
			"jira": map[string]any{
				"env": "JIRA_TOKEN", "title": "Jira", "steps": []any{"open", "copy"},
				"sample": "abc", "use": "issues", "email_env": "JIRA_EMAIL", "hosts": []any{"jira.example.com"},
				"check": map[string]any{
					"required": []any{"key"}, "equals": map[string]any{"kind": "jira"},
					"message": "paste the jira file",
				},
			},
			"sso": map[string]any{
				"env": "SSO",
				"refresh": map[string]any{
					"url": "https://sso/token", "body": map[string]any{"refresh": "{refresh_token}"},
					"form": true, "answer": "data", "margin": 60, "on_save": false,
					"cookie": "session", "bare": "[a-z]+",
				},
			},
			"wiki": map[string]any{
				"oauth": map[string]any{
					"mcp_url": "https://wiki/mcp", "authorize": "https://wiki/authorize",
					"token": "https://wiki/token", "register": "https://wiki/register",
					"scope": "read", "resource": "https://wiki", "params": map[string]any{"a": "b"},
				},
			},
		},
	})
	command, err := Parse(tenant(t, entry))
	require.NoError(t, err)
	assert.Equal(t, []string{"jira", "claude"}, command.Credentials)
	assert.Equal(t, []string{"sso"}, command.OptionalCredentials)
	assert.Equal(t, "do it", command.Instructions)
	assert.Equal(t, []string{"example.com"}, command.AllowedSites)
	assert.Equal(t, map[string]string{"base": "https://git/base.git"}, command.DependencyMarketplaces)
	assert.Equal(t, []string{"base"}, command.WholeMarketplaces)
	assert.Equal(t, "group/issues", command.IssuesProject)
	assert.Equal(t, "docs", command.DocsPath)

	jira := command.Tokens["jira"]
	assert.Equal(t, "JIRA_TOKEN", jira.Env)
	assert.Equal(t, "Jira", jira.Title)
	assert.Equal(t, []string{"open", "copy"}, jira.Steps)
	assert.Equal(t, "abc", jira.Sample)
	assert.Equal(t, []string{"jira.example.com"}, jira.Hosts)
	assert.Equal(t, "issues", jira.Use)
	assert.Equal(t, "JIRA_EMAIL", jira.EmailEnv)
	assert.Equal(t, "paste the jira file", jira.Check("nope"))
	assert.Empty(t, jira.Check(`{"kind": "jira", "key": "x"}`))

	sso := command.Tokens["sso"]
	require.NotNil(t, sso.Refresh)
	assert.Equal(t, "https://sso/token", sso.Refresh.URL)
	assert.True(t, sso.Refresh.Form)
	assert.False(t, sso.Refresh.OnSave)
	assert.Equal(t, 60, sso.Refresh.Margin)
	assert.Equal(t, "data", sso.Refresh.Answer)
	assert.Equal(t, "session", sso.Refresh.Cookie)
	assert.Equal(t, "Token sso", sso.Title)
	assert.Equal(t, "this is not a sso login: paste what the steps copy.", sso.Check("{bad"))
	assert.Empty(t, sso.Check("abc"))

	wiki := command.Tokens["wiki"]
	require.NotNil(t, wiki.OAuth)
	assert.Equal(t, "CHAT_AGENT_OAUTH_WIKI", wiki.Env)
	assert.Equal(t, "https://wiki/mcp", wiki.OAuth.MCPURL)
	assert.Equal(t, "https://wiki/authorize", wiki.OAuth.Authorize)
	assert.Equal(t, "https://wiki/token", wiki.OAuth.Token)
	assert.Equal(t, "https://wiki/register", wiki.OAuth.Register)
	assert.Equal(t, "read", wiki.OAuth.Scope)
	assert.Equal(t, "https://wiki", wiki.OAuth.Resource)
	assert.Equal(t, map[string]string{"a": "b"}, wiki.OAuth.Params)
}

func TestParseRefreshDefaults(t *testing.T) {
	command, err := Parse(tenant(t, token(map[string]any{
		"env":     "JIRA",
		"check":   map[string]any{"pattern": "x+"},
		"refresh": map[string]any{"url": "u", "body": map[string]any{}, "form": json.Number("0"), "on_save": "yes"},
	})))
	require.NoError(t, err)
	refresh := command.Tokens["jira"].Refresh
	assert.Equal(t, 300, refresh.Margin)
	assert.False(t, refresh.Form)
	assert.True(t, refresh.OnSave)
	assert.Nil(t, refresh.Bare)
}

func TestBoolean(t *testing.T) {
	p := &parser{}
	assert.True(t, p.boolean(nil, true))
	assert.False(t, p.boolean(false, true))
	assert.True(t, p.boolean(json.Number("1"), false))
	assert.False(t, p.boolean(json.Number("0"), true))
	assert.True(t, p.boolean("x", false))
	assert.False(t, p.boolean("", true))
	assert.True(t, p.boolean([]any{}, false))
}

func TestKindOf(t *testing.T) {
	for value, want := range map[any]string{"s": "string", true: "bool", 1.5: "number"} {
		assert.Equal(t, want, kindOf(value))
	}
	assert.Equal(t, "null", kindOf(nil))
	assert.Equal(t, "list", kindOf([]any{}))
	assert.Equal(t, "object", kindOf(map[string]any{}))
}

func TestParseInvalid(t *testing.T) {
	tests := map[string]struct {
		data string
		want string
	}{
		"not json":        {`[`, "tenant file"},
		"no entry":        {`{}`, "expected exactly one command, got: none"},
		"two entries":     {`{"a": {}, "b": {}}`, "expected exactly one command, got: a, b"},
		"bad name":        {`{"Acme": {}}`, `tenant name "Acme"`},
		"unknown field":   {string(tenant(t, with(map[string]any{"color": "red"}))), "unknown field: color"},
		"missing field":   {string(tenant(t, with(map[string]any{"tools": nil}))), "missing field: tools"},
		"models list":     {string(tenant(t, with(map[string]any{"models": []any{}}))), "expected an object, got list"},
		"unknown AI":      {string(tenant(t, with(map[string]any{"models": map[string]any{"claude": "a", "gemini": "b", "gpt": "c"}}))), "unknown AI: gpt"},
		"missing AI":      {string(tenant(t, with(map[string]any{"models": map[string]any{"claude": "a"}}))), "no default model for the AI gemini"},
		"tools string":    {string(tenant(t, with(map[string]any{"tools": "Read"}))), "expected a list, got string"},
		"max_turns":       {string(tenant(t, with(map[string]any{"max_turns": "many"}))), "expected an integer"},
		"credential":      {string(tenant(t, with(map[string]any{"credentials": []any{"jira"}}))), "unknown credential: jira"},
		"tokens list":     {string(tenant(t, with(map[string]any{"tokens": []any{}}))), "expected an object, got list"},
		"token null":      {string(tenant(t, with(map[string]any{"tokens": map[string]any{"jira": nil}}))), "expected an object, got null"},
		"token field":     {string(tenant(t, token(map[string]any{"env": "J", "color": 1}))), "token jira: unknown field: color"},
		"reserved":        {string(tenant(t, with(map[string]any{"tokens": map[string]any{"claude": map[string]any{"env": "C"}}}))), "token claude: reserved name"},
		"no env":          {string(tenant(t, token(map[string]any{}))), "token jira: env is required"},
		"check field":     {string(tenant(t, token(map[string]any{"env": "J", "check": map[string]any{"size": 1}}))), "token jira: unknown check field: size"},
		"check list":      {string(tenant(t, token(map[string]any{"env": "J", "check": []any{}}))), "expected an object, got list"},
		"check pattern":   {string(tenant(t, token(map[string]any{"env": "J", "check": map[string]any{"pattern": "("}}))), "token jira: check pattern"},
		"refresh list":    {string(tenant(t, token(map[string]any{"env": "J", "refresh": []any{}}))), "expected an object, got list"},
		"refresh field":   {string(tenant(t, token(map[string]any{"env": "J", "refresh": map[string]any{"url": "u", "body": map[string]any{}, "x": 1}}))), "token jira: unknown refresh field: x"},
		"refresh missing": {string(tenant(t, token(map[string]any{"env": "J", "refresh": map[string]any{}}))), "token jira: refresh needs url, body"},
		"oauth list":      {string(tenant(t, token(map[string]any{"oauth": []any{}}))), "expected an object, got list"},
		"oauth field":     {string(tenant(t, token(map[string]any{"oauth": map[string]any{"x": 1}}))), "token jira: unknown oauth field: x"},
		"oauth missing":   {string(tenant(t, token(map[string]any{"oauth": map[string]any{"mcp_url": "m"}}))), "token jira: oauth needs authorize, token, register"},
		"messages list":   {string(tenant(t, with(map[string]any{"messages": []any{}}))), "expected an object, got list"},
		"unknown message": {string(tenant(t, with(map[string]any{"messages": map[string]any{"hello": "x"}}))), "unknown message: hello"},
		"missing placeholder": {string(tenant(t, with(map[string]any{"messages": map[string]any{"synced": "ok"}}))),
			"message synced: placeholders none, want {commit}"},
		"extra placeholder": {string(tenant(t, with(map[string]any{"messages": map[string]any{"usage": "{x}"}}))),
			"message usage: placeholders {x}, want none"},
		"oauth refresh": {string(tenant(t, token(map[string]any{
			"oauth":   map[string]any{"mcp_url": "m", "authorize": "a", "token": "t", "register": "r"},
			"refresh": map[string]any{"url": "u", "body": map[string]any{}},
		}))), "token jira: oauth and refresh do not go together"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(test.data))
			require.Error(t, err)
			assert.True(t, errors.IsNotValid(err), err.Error())
			assert.Contains(t, err.Error(), test.want)
		})
	}
}

func TestNew(t *testing.T) {
	file := filepath.Join(t.TempDir(), "tenant.json")
	require.NoError(t, os.WriteFile(file, tenant(t, base()), 0o600))
	command, err := New(&Options{File: file})
	require.NoError(t, err)
	assert.Equal(t, "acme", command.Name)

	_, err = New(&Options{File: filepath.Join(t.TempDir(), "absent.json")})
	require.Error(t, err)
	assert.True(t, errors.IsNotValid(err))
	assert.True(t, strings.HasPrefix(err.Error(), "tenant file"), err.Error())
}

func TestParseMessages(t *testing.T) {
	entry := with(map[string]any{
		"messages": map[string]any{"synced": "Pronto: {commit}", "token_title": "Chave {kind}", "not_a_login": "{kind}?"},
		"tokens":   map[string]any{"jira": map[string]any{"env": "J"}},
	})
	command, err := Parse(tenant(t, entry))
	require.NoError(t, err)
	assert.Equal(t, "Pronto: abc", command.Texts.Say(entity.MsgSynced, "commit", "abc"))
	assert.Equal(t, entity.Texts(nil).Say(entity.MsgUsage), command.Texts.Say(entity.MsgUsage))
	jira := command.Kinds()["jira"]
	assert.Equal(t, "Chave jira", jira.Title)
	assert.Equal(t, "Chave jira", jira.Texts.Say(entity.MsgTokenTitle, "kind", "jira"))

	command, err = Parse(tenant(t, base()))
	require.NoError(t, err)
	assert.Empty(t, command.Texts)
}
