package refresh

import (
	"context"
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

var now = time.Unix(10_000, 0)

// failing fails the saves once err is set.
type failing struct {
	credential.Repository
	err error
}

func (f *failing) Save(ctx context.Context, user, kind, token string) error {
	if f.err != nil {
		return f.err
	}
	return f.Repository.Save(ctx, user, kind, token)
}

type fixture struct {
	s     *store
	inner *failing
	api   *googletest.API
	ctx   context.Context
}

func setup(t *testing.T, form, onSave bool, replies ...googletest.Reply) fixture {
	api := googletest.Serve(t, replies...)
	inner := &failing{Repository: memory.New()}
	kinds := map[string]entity.CredentialKind{"plain": {Name: "plain"}, "app": {Name: "app", Refresh: &entity.TokenRefresh{
		URL: api.Server.URL + "/renew", Body: map[string]any{"grant": "refresh", "token": "{refresh_token}"},
		Form: form, Answer: "data", Margin: 300, OnSave: onSave}}}
	s := New(inner, kinds, api.Server.Client()).(*store)
	s.now = func() time.Time { return now }
	return fixture{s: s, inner: inner, api: api, ctx: context.Background()}
}

func (f fixture) put(t *testing.T, login map[string]any) {
	content, _ := json.Marshal(login)
	require.NoError(t, f.inner.Repository.Save(f.ctx, "ana", "app", string(content)))
}

func (f fixture) saved(t *testing.T) map[string]any {
	raw, err := f.inner.Repository.Get(f.ctx, "ana", "app")
	require.NoError(t, err)
	var login map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &login))
	return login
}

func TestNoRefreshKinds(t *testing.T) {
	inner := memory.New()
	assert.Same(t, inner, New(inner, map[string]entity.CredentialKind{"plain": {}}, http.DefaultClient))
}

func TestPlainKinds(t *testing.T) {
	f := setup(t, false, true)
	require.NoError(t, f.s.Save(f.ctx, "ana", "plain", "x"))
	token, err := f.s.Get(f.ctx, "ana", "plain")
	require.NoError(t, err)
	assert.Equal(t, "x", token)
	assert.Empty(t, f.api.Calls)
}

func TestGetWithoutRenewal(t *testing.T) {
	f := setup(t, false, true)
	_, err := f.s.Get(f.ctx, "ana", "app")
	assert.True(t, errors.IsNotFound(err))

	require.NoError(t, f.inner.Repository.Save(f.ctx, "ana", "app", "bare"))
	token, err := f.s.Get(f.ctx, "ana", "app")
	require.NoError(t, err)
	assert.Equal(t, "bare", token)

	for _, login := range []map[string]any{
		{"access_token": "a"},
		{"access_token": "a", "refresh_token": "r"},
		{"access_token": "a", "refresh_token": "r", "expires_at": 10_301},
	} {
		f.put(t, login)
		token, err = f.s.Get(f.ctx, "ana", "app")
		require.NoError(t, err)
		assert.Equal(t, "a", token)
	}
	assert.Empty(t, f.api.Calls)
}

func TestGetRenews(t *testing.T) {
	f := setup(t, false, true, googletest.Reply{Body: `{"data": {"access_token": "b", "refresh_token": "r2", "expires_in": 3600}}`})
	f.put(t, map[string]any{"access_token": "a", "refresh_token": "r", "expires_at": 10_200, "extra": "kept"})
	token, err := f.s.Get(f.ctx, "ana", "app")
	require.NoError(t, err)
	assert.Equal(t, "b", token)
	assert.Equal(t, "/renew", f.api.Calls[0].URL)
	assert.Equal(t, "application/json", f.api.Calls[0].Header.Get("Content-Type"))
	assert.JSONEq(t, `{"grant": "refresh", "token": "r"}`, f.api.Calls[0].Body)
	assert.Equal(t, map[string]any{"access_token": "b", "refresh_token": "r2", "expires_in": 3600.0,
		"expires_at": 13_600.0, "extra": "kept"}, f.saved(t))
}

func TestGetKeepsOrDrops(t *testing.T) {
	f := setup(t, false, true,
		googletest.Reply{Status: http.StatusBadGateway},
		googletest.Reply{Body: `{"data": {}}`},
		googletest.Reply{Status: http.StatusBadRequest, Body: strings.Repeat("x", 300)},
		googletest.Reply{Status: http.StatusUnauthorized})
	f.put(t, map[string]any{"access_token": "a", "refresh_token": "r", "expires_at": 10_200})
	for range 3 {
		token, err := f.s.Get(f.ctx, "ana", "app")
		require.NoError(t, err)
		assert.Equal(t, "a", token)
	}
	f.put(t, map[string]any{"access_token": "a", "refresh_token": "r", "expires_at": 9_000})
	_, err := f.s.Get(f.ctx, "ana", "app")
	assert.True(t, errors.IsNotFound(err))
	assert.ErrorContains(t, err, "app token expired")
}

func TestGetUnreachable(t *testing.T) {
	f := setup(t, false, true)
	f.put(t, map[string]any{"access_token": "a", "refresh_token": "r", "expires_at": 9_000})
	refresh := f.s.kinds["app"]
	for _, address := range []string{"http://127.0.0.1:1", "http://bad host"} {
		refresh.URL = address
		f.s.kinds["app"] = refresh
		token, err := f.s.Get(f.ctx, "ana", "app")
		require.NoError(t, err)
		assert.Equal(t, "a", token)
	}
}

func TestGetSaveFails(t *testing.T) {
	f := setup(t, false, true, googletest.Reply{Body: `{"data": {"access_token": "b"}}`})
	f.put(t, map[string]any{"access_token": "a", "refresh_token": "r", "expires_at": 9_000})
	f.inner.err = errors.ServiceUnavailablef("store down")
	_, err := f.s.Get(f.ctx, "ana", "app")
	assert.ErrorContains(t, err, "store down")
}

func TestSaveRenews(t *testing.T) {
	f := setup(t, true, true, googletest.Reply{Body: `{"data": "{\"access_token\": \"b\", \"refresh_token\": \"r2\", \"expires_in\": \"60\"}"}`})
	require.NoError(t, f.s.Save(f.ctx, "ana", "app", `{"access_token": "a", "refresh_token": "r", "expires_at": 1}`))
	assert.Equal(t, "application/x-www-form-urlencoded", f.api.Calls[0].Header.Get("Content-Type"))
	form, _ := url.ParseQuery(f.api.Calls[0].Body)
	assert.Equal(t, url.Values{"grant": {"refresh"}, "token": {"r"}}, form)
	assert.Equal(t, map[string]any{"access_token": "b", "refresh_token": "r2", "expires_in": "60", "expires_at": 10_060.0}, f.saved(t))
}

func TestSaveAsPasted(t *testing.T) {
	f := setup(t, false, false)
	require.NoError(t, f.s.Save(f.ctx, "ana", "app", " bare \n"))
	assert.Equal(t, map[string]any{"access_token": "bare"}, f.saved(t))
	require.NoError(t, f.s.Save(f.ctx, "ana", "app", `{"access_token": "a", "refresh_token": "r"}`))
	assert.Equal(t, map[string]any{"access_token": "a", "refresh_token": "r"}, f.saved(t))
	assert.Empty(t, f.api.Calls)

	f = setup(t, false, true, googletest.Reply{Status: http.StatusInternalServerError})
	require.NoError(t, f.s.Save(f.ctx, "ana", "app", `{"access_token": "a", "refresh_token": "r"}`))
	assert.Equal(t, map[string]any{"access_token": "a", "refresh_token": "r"}, f.saved(t))
}
