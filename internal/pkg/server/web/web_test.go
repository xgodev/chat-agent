package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	boostecho "github.com/xgodev/boost/factory/contrib/labstack/echo/v4"
	"github.com/xgodev/boost/factory/contrib/labstack/echo/v4/plugins/extra/auth/saml"
	"github.com/xgodev/boost/factory/contrib/labstack/echo/v4/plugins/local/wrapper/log"
	"github.com/xgodev/boost/factory/contrib/labstack/echo/v4/plugins/native/recover"
)

func TestPublic(t *testing.T) {
	assert.Equal(t, []string{"/", "/static/web/app.js", "/static/web/style.css", "/healthz", "/bot.png",
		"/oauth/callback", "/webhook", "/mcp/chat", "/mcp/learn", "/mcp/docs"}, Public())
}

func TestPlugins(t *testing.T) {
	name := func(p boostecho.Plugin) uintptr { return reflect.ValueOf(p).Pointer() }
	plugins := Plugins()
	assert.Len(t, plugins, 12)
	assert.Equal(t, name(recover.Register), name(plugins[0]))
	assert.Equal(t, name(log.Register), name(plugins[2]))
	assert.Equal(t, name(Register), name(plugins[5]), "the public paths come before the login methods")
	assert.Equal(t, name(saml.Register), name(plugins[11]))
}

func TestRegisterServesOnlyThePublicPathsWithoutLogin(t *testing.T) {
	server := boostecho.NewServerWithOptions(context.Background(), &boostecho.Options{}, Register)
	ok := func(c echo.Context) error { return c.NoContent(http.StatusOK) }
	server.GET("/healthz", ok)
	server.GET("/static/web/:file", ok)
	server.GET("/api/me", ok)
	server.GET("/credentials/git/:host/*", ok)
	server.GET("/credentials/gke/p/l/c/api", ok)
	for path, want := range map[string]int{
		"/healthz":             http.StatusOK,
		"/static/web/app.js":   http.StatusOK,
		"/static/web/other.js": http.StatusInternalServerError,
		"/api/me":              http.StatusInternalServerError,
		"/credentials/git/gitlab/group/repo.git/info/refs": http.StatusOK,
		"/credentials/gke/p/l/c/api":                       http.StatusOK,
	} {
		rec := httptest.NewRecorder()
		server.Instance().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, want, rec.Code, path)
	}
}
