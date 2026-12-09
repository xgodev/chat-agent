package proxy

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	boosterrors "github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

// clock is a time the tests move.
type clock struct{ at time.Time }

func (c *clock) now() time.Time { return c.at }

func bot() *Proxy {
	return New(Config{URL: "http://bot/credentials", EgressURL: "http://127.0.0.1:8089", Hosts: Hosts})
}

func TestSecrets(t *testing.T) {
	kinds := entity.Builtins(nil)
	kinds["gcp"] = entity.CredentialKind{Name: "gcp", Env: GCPEnv}
	kinds["wiki"] = entity.CredentialKind{Name: "wiki", Env: "WIKI", OAuth: &entity.OAuthServer{MCPURL: "https://wiki.example.com/mcp"}}
	kinds["broken"] = entity.CredentialKind{Name: "broken", Env: "BROKEN", OAuth: &entity.OAuthServer{MCPURL: "::"}}
	kinds["gitlab"] = entity.CredentialKind{Name: "gitlab", Env: "GITLAB_TOKEN", Sample: "glpat-"}
	kinds["jira"] = entity.CredentialKind{Name: "jira", Env: "JIRA", Hosts: []string{"jira.example.com"}, Sample: "atl"}
	kinds["notes"] = entity.CredentialKind{Name: "notes", Env: "NOTES"}
	kinds["login"] = entity.CredentialKind{Name: "login"}
	assert.Equal(t, []Secret{
		{Env: "BROKEN"},
		{Env: "CLAUDE_CODE_OAUTH_TOKEN", Hosts: []string{entity.ClaudeHost}, Sample: "sk-ant-oat"},
		{Env: GCPEnv, Hosts: GoogleHosts, Mint: MintGCP},
		{Env: "CHAT_AGENT_GEMINI_CREDENTIALS", Hosts: GoogleHosts, Mint: MintGemini},
		{Env: "GITLAB_TOKEN", Hosts: []string{"gitlab.com"}, Sample: "glpat-"},
		{Env: "JIRA", Hosts: []string{"jira.example.com"}, Sample: "atl"},
		{Env: "NOTES"},
		{Env: "WIKI", Hosts: []string{"wiki.example.com"}},
	}, bot().Secrets(kinds))
}

func TestOpenWithoutSecrets(t *testing.T) {
	p := bot()
	env := map[string]string{"TOKEN": "x", "NOTES": "n"}
	agent, closer := p.Open(env, []Secret{{Env: "NOTES"}, {Env: "ABSENT", Hosts: []string{"a"}}}, ann)
	closer()
	assert.Empty(t, agent)
	assert.Equal(t, map[string]string{"TOKEN": "x"}, env, "a credential with no hosts never reaches the agent")
	assert.Empty(t, p.open)
}

func TestOpenGit(t *testing.T) {
	p := bot()
	env := map[string]string{"GITLAB_TOKEN": "g", "BITBUCKET_TOKEN": "b", "TOKEN": "x"}
	secrets := []Secret{{Env: "GITLAB_TOKEN", Hosts: []string{"gitlab.com"}, Sample: "glpat-"}, {Env: "BITBUCKET_TOKEN"}}
	agent, closer := p.Open(env, secrets, ann)
	assert.Equal(t, map[string]string{"TOKEN": "x"}, env)
	token := agent["GIT_CONFIG_VALUE_2"][len("Authorization: Bearer "):]
	standIn := agent["GITLAB_TOKEN"]
	assert.True(t, strings.HasPrefix(standIn, "glpat-chatagent"), standIn)
	assert.Equal(t, map[string]string{
		"GIT_CONFIG_KEY_0":    "url.http://bot/credentials/git/gitlab/.insteadOf",
		"GIT_CONFIG_VALUE_0":  "https://gitlab.com/",
		"GIT_CONFIG_KEY_1":    "url.http://bot/credentials/git/bitbucket/.insteadOf",
		"GIT_CONFIG_VALUE_1":  "https://bitbucket.org/",
		"GIT_CONFIG_KEY_2":    "http.http://bot/credentials/.extraHeader",
		"GIT_CONFIG_VALUE_2":  "Authorization: Bearer " + token,
		"GIT_CONFIG_COUNT":    "3",
		"GIT_TERMINAL_PROMPT": "0",
		"GITLAB_TOKEN":        standIn,
		"HTTPS_PROXY":         "http://127.0.0.1:8089",
		"https_proxy":         "http://127.0.0.1:8089",
		"NO_PROXY":            "127.0.0.1,localhost",
		"no_proxy":            "127.0.0.1,localhost",
		"NODE_USE_ENV_PROXY":  "1",
		CAEnv:                 p.CA(),
	}, agent)
	assert.Len(t, p.standsFor("gitlab.com", ann), 1)

	upstream, err := p.Git(token, "gitlab", ann)
	require.NoError(t, err)
	assert.Equal(t, Upstream{URL: "https://gitlab.com", User: "oauth2", Password: "g"}, upstream)
	_, err = p.Git(token, "github", ann)
	assert.True(t, boosterrors.IsNotFound(err))
	_, _, err = p.GKE(context.Background(), token, ann, "p", "l", "c")
	assert.True(t, boosterrors.IsForbidden(err))

	closer()
	_, err = p.Git(token, "gitlab", ann)
	assert.True(t, boosterrors.IsUnauthorized(err))
	_, _, err = p.GKE(context.Background(), token, ann, "p", "l", "c")
	assert.True(t, boosterrors.IsUnauthorized(err))
	assert.Empty(t, p.standsFor("gitlab.com", ann))
}

func TestQuestionsApart(t *testing.T) {
	p := bot()
	annEnv, closeAnn := p.Open(map[string]string{"GITLAB_TOKEN": "ann", "JIRA": "j"},
		[]Secret{{Env: "GITLAB_TOKEN"}, {Env: "JIRA", Hosts: []string{"jira.example.com"}}}, ann)
	defer closeAnn()
	bobEnv, closeBob := p.Open(map[string]string{"BITBUCKET_TOKEN": "bob", "JIRA": "k"},
		[]Secret{{Env: "BITBUCKET_TOKEN"}, {Env: "JIRA", Hosts: []string{"jira.example.com"}}}, bob)
	defer closeBob()
	annToken := annEnv["GIT_CONFIG_VALUE_1"][len("Authorization: Bearer "):]
	bobToken := bobEnv["GIT_CONFIG_VALUE_1"][len("Authorization: Bearer "):]
	assert.NotEqual(t, annToken, bobToken)
	upstream, err := p.Git(annToken, "gitlab", ann)
	require.NoError(t, err)
	assert.Equal(t, "ann", upstream.Password)
	_, err = p.Git(annToken, "bitbucket", ann)
	assert.True(t, boosterrors.IsForbidden(err))
	_, err = p.Git("", "gitlab", ann)
	assert.True(t, boosterrors.IsUnauthorized(err))
	_, err = p.Git(bobToken, "bitbucket", ann)
	assert.True(t, boosterrors.IsUnauthorized(err), "bob's token sent by ann's user is refused")
	_, _, err = p.GKE(context.Background(), bobToken, ann, "p", "l", "c")
	assert.True(t, boosterrors.IsUnauthorized(err))
	upstream, err = p.Git(bobToken, "bitbucket", bob)
	require.NoError(t, err)
	assert.Equal(t, "bob", upstream.Password)
	annStands, bobStands := p.standsFor("jira.example.com", ann), p.standsFor("jira.example.com", bob)
	assert.Equal(t, []string{annEnv["JIRA"]}, keys(annStands), "ann's user may send only ann's stand-in")
	assert.Equal(t, []string{bobEnv["JIRA"]}, keys(bobStands))
}

func keys(stands map[string]*stand) []string {
	var result []string
	for key := range stands {
		result = append(result, key)
	}
	return result
}

func TestOpenLogins(t *testing.T) {
	p := bot()
	env := map[string]string{GCPEnv: `{"type": "authorized_user"}`, "CHAT_AGENT_GEMINI_CREDENTIALS": `{"refresh_token": "r"}`}
	agent, closer := p.Open(env, []Secret{
		{Env: GCPEnv, Hosts: GoogleHosts, Mint: MintGCP},
		{Env: "CHAT_AGENT_GEMINI_CREDENTIALS", Hosts: GoogleHosts, Mint: MintGemini},
	}, ann)
	defer closer()
	assert.Empty(t, env)
	assert.Equal(t, "http://bot/credentials", agent[URLEnv])
	assert.NotEmpty(t, agent[TokenEnv])
	assert.NotContains(t, agent, "GIT_CONFIG_COUNT")
	assert.True(t, strings.HasPrefix(agent[GCPEnv], "chatagent"))
	var gemini map[string]any
	require.NoError(t, json.Unmarshal([]byte(agent["CHAT_AGENT_GEMINI_CREDENTIALS"]), &gemini))
	assert.NotContains(t, gemini, "refresh_token")
	assert.Equal(t, "Bearer", gemini["token_type"])
	assert.Equal(t, float64(4102444800000), gemini["expiry_date"])
	assert.Len(t, p.standsFor("oauth2.googleapis.com", ann), 2)
	assert.Empty(t, p.standsFor("googleapis.com.evil.example", ann))
}

func TestGKE(t *testing.T) {
	c := &clock{at: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	minted, found := 0, 0
	var mintErr, findErr error
	p := New(Config{URL: "http://bot/credentials", Now: c.now,
		Mint: Minters{MintGCP: func(_ context.Context, login string) (Token, error) {
			if mintErr != nil {
				return Token{}, mintErr
			}
			minted++
			assert.Equal(t, "login", login)
			return Token{Value: "access" + string(rune('0'+minted)), Expiry: c.at.Add(time.Hour)}, nil
		}},
		Clusters: func(_ context.Context, access, project, location, name string) (Cluster, error) {
			if findErr != nil {
				return Cluster{}, findErr
			}
			found++
			return Cluster{URL: "https://" + project + "-" + location + "-" + name + "-" + access, CA: x509.NewCertPool()}, nil
		}})
	agent, closer := p.Open(map[string]string{GCPEnv: "login"}, []Secret{{Env: GCPEnv, Hosts: GoogleHosts, Mint: MintGCP}}, ann)
	defer closer()
	token := agent[TokenEnv]

	cluster, access, err := p.GKE(context.Background(), token, ann, "p", "l", "c")
	require.NoError(t, err)
	assert.Equal(t, "https://p-l-c-access1", cluster.URL)
	assert.Equal(t, "access1", access)
	c.at = c.at.Add(56 * time.Minute)
	cluster, access, err = p.GKE(context.Background(), token, ann, "p", "l", "c")
	require.NoError(t, err)
	assert.Equal(t, "https://p-l-c-access1", cluster.URL, "a cluster is looked up once")
	assert.Equal(t, "access2", access, "the token is made again near its expiry")
	assert.Equal(t, 1, found)

	findErr = boosterrors.NewNotFound(nil, "no cluster")
	_, _, err = p.GKE(context.Background(), token, ann, "p", "l", "other")
	assert.Equal(t, findErr, err)
	mintErr = errors.New("refused")
	c.at = c.at.Add(time.Hour)
	_, _, err = p.GKE(context.Background(), token, ann, "p", "l", "c")
	assert.EqualError(t, err, "refused")
}

func TestStandResolve(t *testing.T) {
	c := &clock{at: time.Now()}
	s := &stand{value: "v"}
	value, err := s.resolve(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "v", value)
	assert.Equal(t, "v", s.known())

	login := &stand{login: "l", now: c.now, mint: func(context.Context, string) (Token, error) {
		return Token{Value: "a", Expiry: c.at.Add(time.Hour)}, nil
	}}
	assert.Empty(t, login.known(), "nothing sent yet")
	value, err = login.resolve(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "a", value)
	assert.Equal(t, "a", login.known())
}

func TestCovers(t *testing.T) {
	hosts := []string{"api.example.com", ".googleapis.com"}
	assert.True(t, covers(hosts, "API.example.com"))
	assert.True(t, covers(hosts, "oauth2.googleapis.com"))
	assert.False(t, covers(hosts, "googleapis.com"))
	assert.False(t, covers(hosts, "example.com"))
	assert.False(t, covers(nil, "example.com"))
}
