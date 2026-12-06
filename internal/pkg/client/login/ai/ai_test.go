package ai

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google/googletest"
	"github.com/xgodev/chat-agent/internal/pkg/datastore/credential/memory"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/credential/login"
)

type fakeStore struct {
	credential.Repository
	getErr, saveErr error
}

func (f *fakeStore) Get(ctx context.Context, user, kind string) (string, error) {
	if f.getErr != nil {
		return "", f.getErr
	}
	return f.Repository.Get(ctx, user, kind)
}

func (f *fakeStore) Save(ctx context.Context, user, kind, token string) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	return f.Repository.Save(ctx, user, kind, token)
}

var app = Gemini{Client: "gc", Secret: "gs"}

type fixture struct {
	logins map[string]login.Login
	store  *fakeStore
	api    *googletest.API
	clock  *time.Time
	ctx    context.Context
}

func setup(t *testing.T, replies ...googletest.Reply) fixture {
	api := googletest.Serve(t, replies...)
	store := &fakeStore{Repository: memory.New()}
	clock := time.Unix(100_000, 0)
	logins := New(store, app, api.Server.Client(), func() time.Time { return clock })
	logins["claude"].(*claudeLogin).token = api.Server.URL + "/claude"
	logins["gemini"].(*geminiLogin).token = api.Server.URL + "/gemini"
	return fixture{logins: logins, store: store, api: api, clock: &clock, ctx: context.Background()}
}

func (f fixture) link(t *testing.T, ai string) url.Values {
	link, err := f.logins[ai].Link(f.ctx, "ana")
	require.NoError(t, err)
	parsed, _ := url.Parse(link)
	return parsed.Query()
}

func (f fixture) pending(ai string) pending {
	raw, _ := f.store.Repository.Get(f.ctx, "ana", "login-"+ai)
	var link pending
	_ = json.Unmarshal([]byte(raw), &link)
	return link
}

func TestProvide(t *testing.T) {
	logins := Provide(memory.New(), &Options{Timeout: time.Second})
	assert.Len(t, logins, 1, "no Gemini login without its client")
	assert.Equal(t, time.Second, logins["claude"].(*claudeLogin).client.Timeout)
	logins = Provide(memory.New(), &Options{GeminiClient: "gc", GeminiSecret: "gs"})
	assert.Equal(t, app, logins["gemini"].(*geminiLogin).app)
}

func TestClaude(t *testing.T) {
	f := setup(t, googletest.Reply{Body: `{"access_token": "sk-ant-oat01"}`})
	query := f.link(t, "claude")
	link := f.pending("claude")
	assert.Len(t, link.Verifier, 43)
	assert.Equal(t, int64(103_600), link.Expires)
	digest := sha256.Sum256([]byte(link.Verifier))
	assert.Equal(t, url.Values{"code": {"true"}, "client_id": {ClaudeClient}, "response_type": {"code"},
		"redirect_uri": {ClaudeRedirect}, "scope": {ClaudeScope}, "code_challenge": {encode(digest[:])},
		"code_challenge_method": {"S256"}, "state": {link.State}}, query)

	token, err := f.logins["claude"].Exchange(f.ctx, "ana", " c1#"+link.State+"\n")
	require.NoError(t, err)
	assert.Equal(t, "sk-ant-oat01", token)
	assert.Equal(t, "/claude", f.api.Calls[0].URL)
	assert.Equal(t, "application/json", f.api.Calls[0].Header.Get("Content-Type"))
	assert.JSONEq(t, `{"grant_type": "authorization_code", "code": "c1", "redirect_uri": "`+ClaudeRedirect+`",
		"client_id": "`+ClaudeClient+`", "code_verifier": "`+link.Verifier+`", "state": "`+link.State+`",
		"expires_in": 31536000}`, f.api.Calls[0].Body)

	for _, code := range []string{"c1#other", "#" + link.State, "c1"} {
		_, err = f.logins["claude"].Exchange(f.ctx, "ana", code)
		assert.True(t, errors.IsUnauthorized(err), code)
		assert.EqualError(t, err, "this code is not from your latest link")
	}
}

func TestLinkReuse(t *testing.T) {
	f := setup(t)
	first := f.link(t, "claude").Get("state")
	*f.clock = f.clock.Add((LinkSeconds - ReuseMargin) * time.Second)
	assert.Equal(t, first, f.link(t, "claude").Get("state"), "reused while it lasts")
	*f.clock = f.clock.Add(time.Second)
	assert.NotEqual(t, first, f.link(t, "claude").Get("state"), "a new one near the end")

	require.NoError(t, f.store.Repository.Save(f.ctx, "ana", "login-claude", "nope"))
	assert.NotEmpty(t, f.link(t, "claude").Get("state"), "an unreadable one is replaced")
}

func TestExpired(t *testing.T) {
	f := setup(t)
	_, err := f.logins["claude"].Exchange(f.ctx, "ana", "c")
	assert.True(t, errors.IsUnauthorized(err))
	assert.EqualError(t, err, "the link expired")
	f.link(t, "claude")
	*f.clock = f.clock.Add((LinkSeconds + 1) * time.Second)
	_, err = f.logins["claude"].Exchange(f.ctx, "ana", "c")
	assert.EqualError(t, err, "the link expired")
}

func TestStoreDown(t *testing.T) {
	f := setup(t)
	f.store.saveErr = errors.ServiceUnavailablef("save down")
	_, err := f.logins["gemini"].Link(f.ctx, "ana")
	assert.ErrorContains(t, err, "save down")
	f.store.getErr = errors.ServiceUnavailablef("store down")
	_, err = f.logins["gemini"].Link(f.ctx, "ana")
	assert.ErrorContains(t, err, "store down")
	_, err = f.logins["gemini"].Exchange(f.ctx, "ana", "c")
	assert.ErrorContains(t, err, "store down")
}

func TestGemini(t *testing.T) {
	f := setup(t, googletest.Reply{Body: `{"access_token": "a", "refresh_token": "r", "expires_in": 60,
		"scope": "s", "token_type": "T", "id_token": "i"}`},
		googletest.Reply{Body: `{"access_token": "a", "refresh_token": "r", "expires_in": "120"}`},
		googletest.Reply{Body: `{"access_token": "a", "refresh_token": "r", "expires_in": "x"}`},
		googletest.Reply{Body: `{"access_token": "a"}`})
	query := f.link(t, "gemini")
	link := f.pending("gemini")
	digest := sha256.Sum256([]byte(link.Verifier))
	assert.Equal(t, url.Values{"client_id": {"gc"}, "redirect_uri": {GeminiRedirect}, "response_type": {"code"},
		"access_type": {"offline"}, "prompt": {"consent"}, "scope": {GeminiScope}, "code_challenge": {encode(digest[:])},
		"code_challenge_method": {"S256"}, "state": {link.State}}, query)

	creds, err := f.logins["gemini"].Exchange(f.ctx, "ana", "4/0code ")
	require.NoError(t, err)
	assert.JSONEq(t, `{"access_token": "a", "refresh_token": "r", "scope": "s", "token_type": "T", "id_token": "i",
		"expiry_date": 100060000}`, creds)
	form, _ := url.ParseQuery(f.api.Calls[0].Body)
	assert.Equal(t, url.Values{"grant_type": {"authorization_code"}, "code": {"4/0code"}, "redirect_uri": {GeminiRedirect},
		"client_id": {"gc"}, "client_secret": {"gs"}, "code_verifier": {link.Verifier}}, form)
	assert.Equal(t, "/gemini", f.api.Calls[0].URL)

	creds, _ = f.logins["gemini"].Exchange(f.ctx, "ana", "c")
	assert.JSONEq(t, `{"access_token": "a", "refresh_token": "r", "scope": "`+GeminiScope+`", "token_type": "Bearer",
		"expiry_date": 100120000}`, creds)
	creds, _ = f.logins["gemini"].Exchange(f.ctx, "ana", "c")
	assert.Contains(t, creds, `"expiry_date":103600000`)
	_, err = f.logins["gemini"].Exchange(f.ctx, "ana", "c")
	assert.True(t, errors.IsUnauthorized(err))
	assert.EqualError(t, err, "Google did not return the whole login")
}

func TestTokenEndpoint(t *testing.T) {
	f := setup(t, googletest.Reply{Status: http.StatusBadRequest}, googletest.Reply{Status: http.StatusBadGateway},
		googletest.Reply{Body: "nope"}, googletest.Reply{Body: "{}"})
	f.link(t, "gemini")
	_, err := f.logins["gemini"].Exchange(f.ctx, "ana", "c")
	assert.True(t, errors.IsUnauthorized(err))
	assert.EqualError(t, err, "the code was not accepted (already used or incomplete)")
	for _, want := range []string{"login gemini: HTTP 502", "login gemini: the answer is not JSON",
		"login gemini: answer without a token"} {
		_, err = f.logins["gemini"].Exchange(f.ctx, "ana", "c")
		assert.True(t, errors.IsServiceUnavailable(err), want)
		assert.ErrorContains(t, err, want)
	}

	f.link(t, "claude")
	state := f.pending("claude").State
	claude := f.logins["claude"].(*claudeLogin)
	claude.token = "http://bad host"
	_, err = claude.Exchange(f.ctx, "ana", "c#"+state)
	assert.ErrorContains(t, err, "login claude")
	claude.token = "http://127.0.0.1:1"
	_, err = claude.Exchange(f.ctx, "ana", "c#"+state)
	assert.True(t, errors.IsServiceUnavailable(err))
}
