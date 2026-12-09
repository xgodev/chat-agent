package proxy

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	boosterrors "github.com/xgodev/boost/model/errors"
)

// clock is a time the tests move.
type clock struct{ at time.Time }

func (c *clock) now() time.Time { return c.at }

func TestOpenWithoutLogin(t *testing.T) {
	p := New("http://bot/credentials", nil, time.Now, Hosts...)
	env := map[string]string{"TOKEN": "x"}
	agent, closer := p.Open(env)
	closer()
	assert.Empty(t, agent)
	assert.Equal(t, map[string]string{"TOKEN": "x"}, env)
	assert.Empty(t, p.open)
}

func TestOpenGit(t *testing.T) {
	p := New("http://bot/credentials", nil, time.Now, Hosts...)
	env := map[string]string{"GITLAB_TOKEN": "g", "BITBUCKET_TOKEN": "b", "TOKEN": "x"}
	agent, closer := p.Open(env)
	assert.Equal(t, map[string]string{"TOKEN": "x"}, env)
	token := agent["GIT_CONFIG_VALUE_2"][len("Authorization: Bearer "):]
	assert.Equal(t, map[string]string{
		"GIT_CONFIG_KEY_0":    "url.http://bot/credentials/git/gitlab/.insteadOf",
		"GIT_CONFIG_VALUE_0":  "https://gitlab.com/",
		"GIT_CONFIG_KEY_1":    "url.http://bot/credentials/git/bitbucket/.insteadOf",
		"GIT_CONFIG_VALUE_1":  "https://bitbucket.org/",
		"GIT_CONFIG_KEY_2":    "http.http://bot/credentials/.extraHeader",
		"GIT_CONFIG_VALUE_2":  "Authorization: Bearer " + token,
		"GIT_CONFIG_COUNT":    "3",
		"GIT_TERMINAL_PROMPT": "0",
	}, agent)
	for _, value := range agent {
		assert.NotEqual(t, "g", value)
		assert.NotEqual(t, "b", value)
	}

	upstream, err := p.Git(token, "gitlab")
	require.NoError(t, err)
	assert.Equal(t, Upstream{URL: "https://gitlab.com", User: "oauth2", Password: "g"}, upstream)
	_, err = p.Git(token, "github")
	assert.True(t, boosterrors.IsNotFound(err))
	_, err = p.Google(context.Background(), token)
	assert.True(t, boosterrors.IsForbidden(err))

	closer()
	_, err = p.Git(token, "gitlab")
	assert.True(t, boosterrors.IsUnauthorized(err))
	_, err = p.Google(context.Background(), token)
	assert.True(t, boosterrors.IsUnauthorized(err))
}

func TestQuestionsApart(t *testing.T) {
	p := New("http://bot/credentials", nil, time.Now, Hosts...)
	ann, closeAnn := p.Open(map[string]string{"GITLAB_TOKEN": "ann"})
	defer closeAnn()
	bob, closeBob := p.Open(map[string]string{"BITBUCKET_TOKEN": "bob"})
	defer closeBob()
	annToken := ann["GIT_CONFIG_VALUE_1"][len("Authorization: Bearer "):]
	bobToken := bob["GIT_CONFIG_VALUE_1"][len("Authorization: Bearer "):]
	assert.NotEqual(t, annToken, bobToken)
	upstream, err := p.Git(annToken, "gitlab")
	require.NoError(t, err)
	assert.Equal(t, "ann", upstream.Password)
	_, err = p.Git(annToken, "bitbucket")
	assert.True(t, boosterrors.IsForbidden(err))
	_, err = p.Git(bobToken, "gitlab")
	assert.True(t, boosterrors.IsForbidden(err))
	_, err = p.Git("", "gitlab")
	assert.True(t, boosterrors.IsUnauthorized(err))
}

func TestGoogle(t *testing.T) {
	c := &clock{at: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	minted := 0
	fail := false
	p := New("http://bot/credentials", func(_ context.Context, credentials string) (Token, error) {
		if fail {
			return Token{}, errors.New("refused")
		}
		minted++
		assert.Equal(t, `{"type": "authorized_user"}`, credentials)
		return Token{Value: "access" + string(rune('0'+minted)), Expiry: c.at.Add(time.Hour)}, nil
	}, c.now, Hosts...)
	env := map[string]string{GCPEnv: `{"type": "authorized_user"}`}
	agent, closer := p.Open(env)
	defer closer()
	assert.Empty(t, env)
	assert.Equal(t, "http://bot/credentials", agent[URLEnv])
	assert.NotContains(t, agent, "GIT_CONFIG_COUNT")
	token := agent[TokenEnv]

	access, err := p.Google(context.Background(), token)
	require.NoError(t, err)
	assert.Equal(t, "access1", access.Value)
	c.at = c.at.Add(50 * time.Minute)
	access, err = p.Google(context.Background(), token)
	require.NoError(t, err)
	assert.Equal(t, "access1", access.Value)
	c.at = c.at.Add(6 * time.Minute)
	access, err = p.Google(context.Background(), token)
	require.NoError(t, err)
	assert.Equal(t, "access2", access.Value)

	_, err = p.Git(token, "gitlab")
	assert.True(t, boosterrors.IsForbidden(err))
	fail = true
	c.at = c.at.Add(time.Hour)
	_, err = p.Google(context.Background(), token)
	assert.EqualError(t, err, "refused")
}

func TestProvide(t *testing.T) {
	p := Provide(&Options{URL: "http://bot/credentials"}, nil)
	assert.Equal(t, "http://bot/credentials", p.url)
	assert.Len(t, p.hosts, len(Hosts))
}
