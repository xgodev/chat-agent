package entity_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

func TestIA(t *testing.T) {
	assert.Equal(t, []string{"claude", "gemini"}, entity.IACredentials())
	assert.Equal(t, "claude", entity.DefaultIA)

	ia, ok := entity.PickIA("  Gemini ")
	require.True(t, ok)
	assert.Equal(t, "gemini", ia.Name)
	_, ok = entity.PickIA("gpt")
	assert.False(t, ok)

	assert.Equal(t, "Your AI: claude (default). To switch, send /ia and the name: claude or gemini.",
		entity.IAHelp(nil, entity.IAs[0], true))
	assert.Equal(t, "Your AI: gemini. To switch, send /ia and the name: claude or gemini.",
		entity.IAHelp(nil, entity.IAs[1], false))
}

func TestModel(t *testing.T) {
	claude := entity.IAs[0]
	model, ok := entity.PickModel(" Sonnet", claude)
	assert.True(t, ok)
	assert.Equal(t, "sonnet", model)
	_, ok = entity.PickModel("pro", claude)
	assert.False(t, ok)

	owner, ok := entity.ModelOwner("FLASH")
	require.True(t, ok)
	assert.Equal(t, "gemini", owner.Name)
	_, ok = entity.ModelOwner("gpt-5")
	assert.False(t, ok)

	assert.Equal(t, "Your model: opus (default). To switch, send /model and the name: opus, sonnet or haiku.",
		entity.ModelHelp(nil, "opus", true, claude))
	assert.Equal(t, "Your model: haiku. To switch, send /model and the name: opus, sonnet or haiku.",
		entity.ModelHelp(nil, "haiku", false, claude))
}

func TestTokenCheck(t *testing.T) {
	pattern := entity.TokenCheck{Pattern: regexp.MustCompile(`^(?:ab+)$`)}
	assert.Empty(t, pattern.Problem(" abb "))
	assert.Equal(t, "this does not look like the token the steps make.", pattern.Problem("x"))

	file := entity.TokenCheck{Required: []string{"key"}, Equals: map[string]string{"type": "sa"}}
	assert.Empty(t, file.Problem(`{"type": "sa", "key": "k"}`))
	assert.Equal(t, notAFile, file.Problem("nope"))
	assert.Equal(t, "this is not the file the steps make.", file.Problem(`[1]`))
	assert.Equal(t, "this is not the file the steps make.", file.Problem(`{"type": "user"}`))
	assert.Equal(t, incomplete, file.Problem(`{"type": "sa", "key": ""}`))

	one := entity.TokenCheck{Required: []string{"key"}, Message: "paste the file."}
	assert.Equal(t, "paste the file.", one.Problem("{}"))
	assert.Empty(t, one.Problem(`{"key": 1}`))

	for value, want := range map[string]string{
		`{"key": null}`: incomplete, `{"key": false}`: incomplete,
		`{"key": true}`: "", `{"key": 0}`: incomplete, `{"key": []}`: incomplete,
		`{"key": [1]}`: "", `{"key": {}}`: incomplete, `{"key": {"a": 1}}`: "",
	} {
		assert.Equal(t, want, entity.TokenCheck{Required: []string{"key"}}.Problem(value), value)
	}
}

func TestTokenRefresh(t *testing.T) {
	refresh := entity.TokenRefresh{
		URL: "https://example.com/token", Cookie: "session", Answer: "data.login",
		Body: map[string]any{"token": "{refresh_token}", "list": []any{"x{refresh_token}", 1.0},
			"nested": map[string]any{"a": "{refresh_token}"}, "n": 2.0},
		Bare: regexp.MustCompile(`^(?:at-\w+)$`),
	}
	assert.Equal(t, map[string]any{"access_token": "a"},
		refresh.Parse(`session=%7B%22access_token%22%3A%22a%22%7D`))
	assert.Equal(t, map[string]any{"access_token": "at-1"}, refresh.Parse(" at-1 "))
	assert.Nil(t, refresh.Parse("other"))
	assert.Nil(t, refresh.Parse("{broken"))
	assert.Nil(t, refresh.Parse(`{"access_token": 1}`))
	assert.Nil(t, entity.TokenRefresh{}.Parse("at-1"))

	assert.Equal(t, map[string]any{"token": "r", "list": []any{"xr", 1.0},
		"nested": map[string]any{"a": "r"}, "n": 2.0}, refresh.Filled("r"))

	assert.Equal(t, map[string]any{"access_token": "n"},
		refresh.Renewed(map[string]any{"data": map[string]any{"login": `{"access_token": "n"}`}}))
	assert.Equal(t, map[string]any{"access_token": "m"},
		refresh.Renewed(map[string]any{"data": map[string]any{"login": map[string]any{"access_token": "m"}}}))
	assert.Nil(t, refresh.Renewed(map[string]any{"data": map[string]any{"login": "{bad"}}))
	assert.Nil(t, refresh.Renewed("text"))
	assert.Equal(t, map[string]any{"access_token": "w"},
		entity.TokenRefresh{}.Renewed(map[string]any{"access_token": "w"}))
}

func TestCredentialKind(t *testing.T) {
	kinds := entity.Builtins(nil)
	claude, gemini, project := kinds["claude"], kinds["gemini"], kinds[entity.GeminiProjectKind]
	assert.Empty(t, claude.Problem("anything"))
	assert.Equal(t, notAFile, gemini.Problem("x"))
	assert.Equal(t, incomplete, gemini.Problem(`{"access_token": "a"}`))
	assert.Empty(t, gemini.Problem(`{"refresh_token": "r"}`))
	assert.Equal(t, "*Use Claude*: sign in with your Claude account (it needs a Claude subscription).",
		claude.LoginGuide())

	guide := claude.Guide("")
	assert.True(t, strings.HasPrefix(guide, "*Claude token (answers use your own Claude subscription)*\n1. Install"))
	assert.True(t, strings.HasSuffix(guide,
		"5. Here, in a private message to me, send /token claude followed by the token, like this: `/token claude sk-ant-oat...`"))
	unsaved := gemini.Guide("")
	assert.Contains(t, unsaved, "with your project ID (/token gemini_project) in place of my-project-id. On Mac and Linux:"+
		" `GOOGLE_CLOUD_PROJECT=my-project-id npx -y @google/gemini-cli`")
	assert.Contains(t, unsaved, "`$env:GOOGLE_CLOUD_PROJECT=\"my-project-id\"; npx -y @google/gemini-cli`")

	saved := entity.GeminiLogin(nil, "plan").Guide("")
	assert.Contains(t, saved, "Open the terminal and run the command below. On Mac and Linux:"+
		" `GOOGLE_CLOUD_PROJECT=plan npx -y @google/gemini-cli`")
	assert.Contains(t, saved, "`$env:GOOGLE_CLOUD_PROJECT=\"plan\"; npx -y @google/gemini-cli`")

	assert.Equal(t, entity.GeminiProjectEnv, project.Env)
	for _, id := range []string{"my-project-123", " acme-gemini ", "example.com:my-proj"} {
		assert.Empty(t, project.Problem(id), id)
	}
	for _, id := range []string{"", "My-Project", "1project", "short", "ends-with-", "has space"} {
		assert.Contains(t, project.Problem(id), "not a Google Cloud project ID", id)
	}
	assert.Contains(t, project.Guide(""), "`/token gemini_project my-project-123...`")

	oauth := entity.CredentialKind{Name: "docs", Title: "Docs", OAuth: &entity.OAuthServer{}}
	assert.Equal(t, "*Docs*\n1. Open this link (only yours, valid for 1 hour) and authorize: https://l",
		oauth.Guide("https://l"))
}

func TestCommand(t *testing.T) {
	command := entity.Command{Tokens: map[string]entity.CredentialKind{"jira": {Name: "jira"}}}
	kinds := command.Kinds()
	assert.Len(t, kinds, 4)
	assert.Equal(t, "jira", kinds["jira"].Name)

	on := command.On("gemini", "pro")
	assert.Equal(t, "gemini", on.IA)
	assert.Equal(t, "pro", on.Model)
	assert.Empty(t, command.IA)
}

var (
	notAFile   = entity.Texts(nil).Say(entity.MsgNotAFile)
	incomplete = entity.Texts(nil).Say(entity.MsgIncomplete)
)

func TestMessages(t *testing.T) {
	ids := map[string]bool{}
	for _, m := range entity.Messages {
		assert.False(t, ids[m.ID], m.ID)
		ids[m.ID] = true
		assert.NotEmpty(t, m.Default, m.ID)
	}
	assert.Equal(t, []string{"a", "b"}, entity.Placeholders("{b} {a} {b} {A} {}"))
	assert.Empty(t, entity.Placeholders("none"))
}

func TestCheckTexts(t *testing.T) {
	assert.NoError(t, entity.CheckTexts(nil))
	assert.NoError(t, entity.CheckTexts(map[string]string{
		entity.MsgUsage: "Use /x", entity.MsgSynced: "ok {commit}", entity.MsgSignedIn: "{ia} {ia} ok"}))
	assert.EqualError(t, entity.CheckTexts(map[string]string{"nope": "x"}), "unknown message: nope")
	assert.EqualError(t, entity.CheckTexts(map[string]string{entity.MsgSynced: "ok"}),
		"message synced: placeholders none, want {commit}")
	assert.EqualError(t, entity.CheckTexts(map[string]string{entity.MsgUsage: "{x}"}),
		"message usage: placeholders {x}, want none")
	assert.EqualError(t, entity.CheckTexts(map[string]string{entity.MsgTokenSaved: "{kind}"}),
		"message token_saved: placeholders {kind}, want {kind} {usage}")
}

func TestSay(t *testing.T) {
	var defaults entity.Texts
	assert.Equal(t, "Marketplace updated: abc.", defaults.Say(entity.MsgSynced, "commit", "abc"))
	custom := entity.Texts{entity.MsgSynced: "Pronto: {commit} ({commit})"}
	assert.Equal(t, "Pronto: {ia} ({ia})", custom.Say(entity.MsgSynced, "commit", "{ia}"))
	assert.Equal(t, "Pronto: v1 (v1)", custom.Say(entity.MsgSynced, "commit", "v1"))
	assert.Equal(t, defaults.Say(entity.MsgUsage), custom.Say(entity.MsgUsage))
	assert.Panics(t, func() { custom.Say("nope") })
	assert.Equal(t, "a", custom.Either([]string{"a"}))
	assert.Equal(t, "a, b or c", custom.Either([]string{"a", "b", "c"}))
	or := entity.Texts{entity.MsgListOr: "{items} ou {last}"}
	assert.Equal(t, "a, b ou c", or.Either([]string{"a", "b", "c"}))
}

func TestOverrides(t *testing.T) {
	texts := entity.Texts{entity.MsgLoginGuide: "Botão {button}, conta {account}"}
	command := entity.Command{Texts: texts}
	claude := command.Kinds()["claude"]
	assert.Equal(t, "Botão "+texts.Say(entity.MsgClaudeButton)+", conta "+texts.Say(entity.MsgClaudeAccount),
		claude.LoginGuide())
	help := entity.Texts{entity.MsgIAHelp: "IA {ia}{default}: {names}", entity.MsgDefaultMark: "*"}
	assert.Equal(t, "IA claude*: claude or gemini", entity.IAHelp(help, entity.IAs[0], true))
}
