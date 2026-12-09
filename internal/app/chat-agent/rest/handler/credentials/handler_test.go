package credentials

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	boosterrors "github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
)

// expiry is when the tests' access tokens expire.
var expiry = time.Date(2026, 1, 1, 1, 0, 0, 0, time.FixedZone("x", 3600))

// router serves the handler's routes as the apps do.
func router(credentials *proxy.Proxy) *echo.Echo {
	e := echo.New()
	h := New(credentials)
	e.GET("/credentials/git/:host/*", h.Git)
	e.POST("/credentials/git/:host/*", h.Git)
	e.GET("/credentials/gcp/token", h.Token)
	e.GET("/credentials/gcp/kubernetes", h.Kubernetes)
	return e
}

func call(e *echo.Echo, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader("body"))
	if token != "" {
		req.Header.Set(echo.HeaderAuthorization, "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func TestGit(t *testing.T) {
	var got *http.Request
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		if r.URL.Path == "/moved" {
			w.Header().Set(echo.HeaderLocation, "http://"+r.Host+"/group/repo.git/info/refs")
			w.WriteHeader(http.StatusMovedPermanently)
			return
		}
		_, _ = w.Write([]byte("refs"))
	}))
	defer upstream.Close()
	credentials := proxy.New("http://bot/credentials", nil, time.Now,
		proxy.Host{Name: "git", URL: upstream.URL, User: "oauth2", Env: "GIT_TOKEN"},
		proxy.Host{Name: "other", URL: upstream.URL, User: "x", Env: "OTHER_TOKEN"})
	env, closer := credentials.Open(map[string]string{"GIT_TOKEN": "secret"})
	defer closer()
	token := strings.TrimPrefix(env["GIT_CONFIG_VALUE_1"], "Authorization: Bearer ")
	e := router(credentials)

	rec := call(e, http.MethodPost, "/credentials/git/git/group/repo.git/git-upload-pack?x=1", token)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "refs", rec.Body.String())
	assert.Equal(t, "/group/repo.git/git-upload-pack", got.URL.Path)
	assert.Equal(t, "x=1", got.URL.RawQuery)
	user, password, ok := got.BasicAuth()
	assert.True(t, ok)
	assert.Equal(t, "oauth2", user)
	assert.Equal(t, "secret", password)
	assert.NotContains(t, got.Header.Get(echo.HeaderAuthorization), token)

	rec = call(e, http.MethodGet, "/credentials/git/git/moved", token)
	assert.Equal(t, http.StatusMovedPermanently, rec.Code)
	assert.Equal(t, "/credentials/git/git/group/repo.git/info/refs", rec.Header().Get(echo.HeaderLocation))

	assert.Equal(t, http.StatusUnauthorized, call(e, http.MethodGet, "/credentials/git/git/x", "").Code)
	assert.Equal(t, http.StatusUnauthorized, call(e, http.MethodGet, "/credentials/git/git/x", "nope").Code)
	assert.Equal(t, http.StatusForbidden, call(e, http.MethodGet, "/credentials/git/other/x", token).Code)
	assert.Equal(t, http.StatusNotFound, call(e, http.MethodGet, "/credentials/git/github/x", token).Code)
}

func TestGoogle(t *testing.T) {
	credentials := proxy.New("http://bot/credentials", func(context.Context, string) (proxy.Token, error) {
		return proxy.Token{Value: "access", Expiry: expiry}, nil
	}, time.Now)
	env, closer := credentials.Open(map[string]string{proxy.GCPEnv: "{}"})
	defer closer()
	token := env[proxy.TokenEnv]
	e := router(credentials)

	rec := call(e, http.MethodGet, "/credentials/gcp/token", token)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "access", rec.Body.String())

	rec = call(e, http.MethodGet, "/credentials/gcp/kubernetes", token)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"apiVersion": "client.authentication.k8s.io/v1beta1", "kind": "ExecCredential",
		"status": {"token": "access", "expirationTimestamp": "2026-01-01T00:00:00Z"}}`, rec.Body.String())

	assert.Equal(t, http.StatusUnauthorized, call(e, http.MethodGet, "/credentials/gcp/token", "nope").Code)
	assert.Equal(t, http.StatusUnauthorized, call(e, http.MethodGet, "/credentials/gcp/kubernetes", "nope").Code)

	for name, mint := range map[int]error{
		http.StatusBadRequest: boosterrors.NewNotValid(nil, "no login"),
		http.StatusBadGateway: errors.New("refused"),
	} {
		other := proxy.New("http://bot/credentials", func(context.Context, string) (proxy.Token, error) {
			return proxy.Token{}, mint
		}, time.Now)
		env, closeOther := other.Open(map[string]string{proxy.GCPEnv: "{}"})
		rec = call(router(other), http.MethodGet, "/credentials/gcp/token", env[proxy.TokenEnv])
		closeOther()
		assert.Equal(t, name, rec.Code)
	}
}
