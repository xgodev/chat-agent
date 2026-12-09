package credentials

import (
	"context"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	boosterrors "github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
)

// router serves the handler's routes as the apps do.
func router(credentials *proxy.Proxy) *echo.Echo {
	e := echo.New()
	h := New(credentials)
	e.GET("/credentials/git/:host/*", h.Git)
	e.POST("/credentials/git/:host/*", h.Git)
	e.GET("/credentials/gke/:project/:location/:cluster/*", h.GKE)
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

// questionToken is the token of the question in the agent's env.
func questionToken(env map[string]string) string {
	for _, value := range env {
		if strings.HasPrefix(value, "Authorization: Bearer ") {
			return strings.TrimPrefix(value, "Authorization: Bearer ")
		}
	}
	return env[proxy.TokenEnv]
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
	credentials := proxy.New(proxy.Config{URL: "http://bot/credentials", Hosts: []proxy.Host{
		{Name: "git", URL: upstream.URL, User: "oauth2", Env: "GIT_TOKEN"},
		{Name: "other", URL: upstream.URL, User: "x", Env: "OTHER_TOKEN"}}})
	env, closer := credentials.Open(map[string]string{"GIT_TOKEN": "secret"}, []proxy.Secret{{Env: "GIT_TOKEN"}}, ann)
	defer closer()
	token := questionToken(env)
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

	userOf = func(*http.Request) int { return bob }
	defer func() { userOf = func(*http.Request) int { return ann } }()
	assert.Equal(t, http.StatusUnauthorized, call(e, http.MethodPost, "/credentials/git/git/group/repo.git/git-upload-pack", token).Code,
		"the token sent by another question's user is refused")
}

// gke is a proxy whose Google login mints access with err and whose clusters are at address.
func gke(address string, pool *x509.CertPool, err error) (*proxy.Proxy, string, func()) {
	credentials := proxy.New(proxy.Config{URL: "http://bot/credentials",
		Mint: proxy.Minters{proxy.MintGCP: func(context.Context, string) (proxy.Token, error) {
			return proxy.Token{Value: "access", Expiry: time.Now().Add(time.Hour)}, err
		}},
		Clusters: func(_ context.Context, access, project, location, name string) (proxy.Cluster, error) {
			return proxy.Cluster{URL: address, CA: pool}, nil
		}})
	env, closer := credentials.Open(map[string]string{proxy.GCPEnv: "{}"},
		[]proxy.Secret{{Env: proxy.GCPEnv, Hosts: proxy.GoogleHosts, Mint: proxy.MintGCP}}, ann)
	return credentials, env[proxy.TokenEnv], closer
}

func TestGKE(t *testing.T) {
	var got *http.Request
	cluster := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		w.Header().Set("WWW-Authenticate", "Basic")
		_, _ = w.Write([]byte("pods"))
	}))
	defer cluster.Close()
	pool := x509.NewCertPool()
	pool.AddCert(cluster.Certificate())
	credentials, token, closer := gke(cluster.URL, pool, nil)
	defer closer()
	e := router(credentials)

	rec := call(e, http.MethodGet, "/credentials/gke/p/l/c/api/v1/pods?limit=1", token)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "pods", rec.Body.String())
	assert.Equal(t, "/api/v1/pods", got.URL.Path)
	assert.Equal(t, "limit=1", got.URL.RawQuery)
	assert.Equal(t, "Bearer access", got.Header.Get(echo.HeaderAuthorization))
	assert.Empty(t, rec.Header().Get("WWW-Authenticate"))
	assert.Equal(t, http.StatusUnauthorized, call(e, http.MethodGet, "/credentials/gke/p/l/c/api", "nope").Code)

	bad, badToken, closeBad := gke("::", pool, nil)
	defer closeBad()
	assert.Equal(t, http.StatusBadRequest, call(router(bad), http.MethodGet, "/credentials/gke/p/l/c/api", badToken).Code)

	for code, mint := range map[int]error{
		http.StatusBadRequest: boosterrors.NewNotValid(nil, "no login"),
		http.StatusBadGateway: errors.New("refused"),
	} {
		other, otherToken, closeOther := gke(cluster.URL, pool, mint)
		assert.Equal(t, code, call(router(other), http.MethodGet, "/credentials/gke/p/l/c/api", otherToken).Code)
		closeOther()
	}
}
