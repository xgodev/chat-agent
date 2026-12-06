package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google/googletest"
	"github.com/xgodev/chat-agent/internal/pkg/datastore/credential/memory"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
)

var now = time.Unix(100_000, 0)

const registered = `{"client_id": "c1"}`

// fakeStore fails by kind.
type fakeStore struct {
	credential.Repository
	getErr, saveErr map[string]error
	lost            bool
}

func (f *fakeStore) Get(ctx context.Context, user, kind string) (string, error) {
	if err := f.getErr[kind]; err != nil {
		return "", err
	}
	if f.lost {
		return "", errors.NotFoundf("%s", kind)
	}
	return f.Repository.Get(ctx, user, kind)
}

func (f *fakeStore) Save(ctx context.Context, user, kind, token string) error {
	if err := f.saveErr[kind]; err != nil {
		return err
	}
	return f.Repository.Save(ctx, user, kind, token)
}

type fixture struct {
	s     *Service
	store *fakeStore
	api   *googletest.API
	ctx   context.Context
}

func setup(t *testing.T, scope, resource string, replies ...googletest.Reply) fixture {
	api := googletest.Serve(t, replies...)
	store := &fakeStore{Repository: memory.New(), getErr: map[string]error{}, saveErr: map[string]error{}}
	server := &entity.OAuthServer{MCPURL: "https://mcp", Authorize: "https://auth/authorize", Token: api.Server.URL + "/token",
		Register: api.Server.URL + "/register", Scope: scope, Resource: resource, Params: map[string]string{"audience": "x"}}
	s := New(store, map[string]entity.CredentialKind{"jira": {OAuth: server}, "plain": {}}, "https://bot/", api.Server.Client())
	s.now = func() time.Time { return now }
	return fixture{s: s, store: store, api: api, ctx: context.Background()}
}

func TestNew(t *testing.T) {
	kinds := map[string]entity.CredentialKind{"jira": {OAuth: &entity.OAuthServer{}}}
	assert.Nil(t, New(memory.New(), map[string]entity.CredentialKind{"plain": {}}, "https://bot", nil))
	assert.Nil(t, New(memory.New(), kinds, "", nil))
	s := Provide(memory.New(), &entity.Command{Tokens: kinds}, &Options{PublicURL: "https://bot", Timeout: time.Second})
	require.NotNil(t, s)
	assert.Equal(t, "https://bot/oauth/callback", s.callback)
}

func TestLinkAndComplete(t *testing.T) {
	f := setup(t, "read", "https://res", googletest.Reply{Body: registered},
		googletest.Reply{Body: `{"access_token": "a", "refresh_token": "r", "expires_in": 60}`})
	link, err := f.s.Link(f.ctx, "ana", "jira")
	require.NoError(t, err)
	parsed, _ := url.Parse(link)
	assert.Equal(t, "https://auth/authorize", strings.Split(link, "?")[0])
	query := parsed.Query()
	for name, want := range map[string]string{"audience": "x", "response_type": "code", "client_id": "c1",
		"redirect_uri": "https://bot/oauth/callback", "code_challenge_method": "S256", "resource": "https://res", "scope": "read"} {
		assert.Equal(t, want, query.Get(name), name)
	}
	assert.Equal(t, "/register", f.api.Calls[0].URL)
	assert.JSONEq(t, `{"client_name": "chat-agent", "redirect_uris": ["https://bot/oauth/callback"],
		"grant_types": ["authorization_code", "refresh_token"], "response_types": ["code"],
		"token_endpoint_auth_method": "none", "scope": "read"}`, f.api.Calls[0].Body)

	user, kind, err := f.s.Complete(f.ctx, "code1", query.Get("state"))
	require.NoError(t, err)
	assert.Equal(t, []string{"ana", "jira"}, []string{user, kind})
	form, _ := url.ParseQuery(f.api.Calls[1].Body)
	assert.Equal(t, "application/x-www-form-urlencoded", f.api.Calls[1].Header.Get("Content-Type"))
	assert.Equal(t, "authorization_code", form.Get("grant_type"))
	assert.Equal(t, "code1", form.Get("code"))
	assert.Equal(t, "c1", form.Get("client_id"))
	assert.Equal(t, "https://res", form.Get("resource"))
	digest := sha256.Sum256([]byte(form.Get("code_verifier")))
	assert.Equal(t, query.Get("code_challenge"), encode(digest[:]))
	raw, _ := f.store.Repository.Get(f.ctx, "ana", "jira")
	assert.JSONEq(t, `{"access_token": "a", "refresh_token": "r", "expires_at": 100060, "client_id": "c1"}`, raw)
	assert.Len(t, f.api.Calls, 2, "the client registers once")
}

func TestCompleteFailures(t *testing.T) {
	f := setup(t, "", "", googletest.Reply{Body: registered}, googletest.Reply{Status: http.StatusBadRequest},
		googletest.Reply{Status: http.StatusBadGateway}, googletest.Reply{Body: "nope"})
	link, err := f.s.Link(f.ctx, "ana", "jira")
	require.NoError(t, err)
	parsed, _ := url.Parse(link)
	assert.NotContains(t, parsed.Query(), "scope")
	assert.NotContains(t, parsed.Query(), "resource")
	state := parsed.Query().Get("state")
	_, _, err = f.s.Complete(f.ctx, "c", state)
	assert.True(t, errors.IsUnauthorized(err))
	assert.ErrorContains(t, err, "jira refused the authorization")
	_, _, err = f.s.Complete(f.ctx, "c", state)
	assert.True(t, errors.IsServiceUnavailable(err))
	assert.ErrorContains(t, err, "HTTP 502")
	_, _, err = f.s.Complete(f.ctx, "c", state)
	assert.ErrorContains(t, err, "answer without a token")
}

func TestState(t *testing.T) {
	f := setup(t, "", "", googletest.Reply{Body: registered})
	key, err := f.s.stateKey(f.ctx)
	require.NoError(t, err)
	state := func(data string) string {
		payload := encode([]byte(data))
		return payload + "." + sign(key, payload)
	}
	for text, want := range map[string]string{
		"x.y":                                    "invalid signature",
		state("nope"):                            "unreadable state",
		state(`{"u": "a", "k": "jira", "e": 1}`): "the link expired",
		state(`{"u": "a", "k": "x", "e": 200000}`): "unknown credential",
	} {
		_, _, err := f.s.Complete(f.ctx, "c", text)
		assert.True(t, errors.IsNotValid(err), text)
		assert.ErrorContains(t, err, want)
	}
	f.api.Replies = []googletest.Reply{{Status: http.StatusForbidden}}
	_, _, err = f.s.Complete(f.ctx, "c", state(`{"u": "a", "k": "jira", "e": 200000}`))
	assert.ErrorContains(t, err, "client registration: HTTP 403")
}

func TestStateKey(t *testing.T) {
	f := setup(t, "", "")
	f.store.getErr[StateKeyKind] = errors.ServiceUnavailablef("store down")
	_, err := f.s.Link(f.ctx, "ana", "jira")
	assert.ErrorContains(t, err, "store down")
	_, _, err = f.s.Complete(f.ctx, "c", "x.y")
	assert.ErrorContains(t, err, "store down")
	delete(f.store.getErr, StateKeyKind)
	f.store.saveErr[StateKeyKind] = errors.ServiceUnavailablef("save down")
	_, err = f.s.stateKey(f.ctx)
	assert.ErrorContains(t, err, "save down")
	delete(f.store.saveErr, StateKeyKind)
	f.store.lost = true
	_, err = f.s.stateKey(f.ctx)
	assert.True(t, errors.IsNotFound(err))
	f.store.lost = false
	first, err := f.s.stateKey(f.ctx)
	require.NoError(t, err)
	again, _ := f.s.stateKey(f.ctx)
	assert.Equal(t, first, again)
	assert.Len(t, first, 43)
}

func TestRegistration(t *testing.T) {
	f := setup(t, "", "", googletest.Reply{Body: "{}"})
	_, err := f.s.Link(f.ctx, "ana", "jira")
	assert.ErrorContains(t, err, "answer without a client id")
	f.s.servers["jira"] = entity.OAuthServer{Register: "http://bad host"}
	_, err = f.s.registered(f.ctx, "jira")
	assert.ErrorContains(t, err, "bad OAuth endpoint")
	f.s.servers["jira"] = entity.OAuthServer{Register: "http://127.0.0.1:1"}
	_, err = f.s.registered(f.ctx, "jira")
	assert.ErrorContains(t, err, "OAuth server unreachable")
	f.s.servers["jira"] = entity.OAuthServer{Token: "http://127.0.0.1:1"}
	_, err = f.s.token(f.ctx, "jira", url.Values{})
	assert.ErrorContains(t, err, "OAuth server unreachable")
}

func (f fixture) put(t *testing.T, login saved) {
	content, _ := json.Marshal(login)
	require.NoError(t, f.store.Repository.Save(f.ctx, "ana", "jira", string(content)))
}

func TestAccessToken(t *testing.T) {
	f := setup(t, "", "https://res", googletest.Reply{Body: `{"access_token": "b"}`},
		googletest.Reply{Status: http.StatusUnauthorized}, googletest.Reply{Status: http.StatusServiceUnavailable})
	repository := f.s.Wrap(f.store)
	_, err := repository.Get(f.ctx, "ana", "jira")
	assert.True(t, errors.IsNotFound(err))
	require.NoError(t, repository.Save(f.ctx, "ana", "plain", "p"))
	token, err := repository.Get(f.ctx, "ana", "plain")
	require.NoError(t, err)
	assert.Equal(t, "p", token)

	require.NoError(t, f.store.Repository.Save(f.ctx, "ana", "jira", "nope"))
	_, err = repository.Get(f.ctx, "ana", "jira")
	assert.ErrorContains(t, err, "invalid saved jira login")

	f.put(t, saved{AccessToken: "a", RefreshToken: "r", ExpiresAt: 100_301, ClientID: "c1"})
	token, err = repository.Get(f.ctx, "ana", "jira")
	require.NoError(t, err)
	assert.Equal(t, "a", token)

	f.put(t, saved{AccessToken: "a", ExpiresAt: 100_300, ClientID: "c1"})
	_, err = repository.Get(f.ctx, "ana", "jira")
	assert.ErrorContains(t, err, "jira login expired")

	f.put(t, saved{AccessToken: "a", RefreshToken: "r", ExpiresAt: 100_300, ClientID: "c1"})
	token, err = repository.Get(f.ctx, "ana", "jira")
	require.NoError(t, err)
	assert.Equal(t, "b", token)
	form, _ := url.ParseQuery(f.api.Calls[0].Body)
	assert.Equal(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"r"}, "client_id": {"c1"},
		"resource": {"https://res"}}, form)
	raw, _ := f.store.Repository.Get(f.ctx, "ana", "jira")
	assert.JSONEq(t, `{"access_token": "b", "refresh_token": "r", "expires_at": 103600, "client_id": "c1"}`, raw)

	f.put(t, saved{AccessToken: "a", RefreshToken: "r", ExpiresAt: 1, ClientID: "c1"})
	_, err = repository.Get(f.ctx, "ana", "jira")
	assert.ErrorContains(t, err, "jira login refused")
	_, err = repository.Get(f.ctx, "ana", "jira")
	assert.True(t, errors.IsServiceUnavailable(err))
}
