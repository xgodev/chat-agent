package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost"
	boostecho "github.com/xgodev/boost/factory/contrib/labstack/echo/v4"
	"go.uber.org/fx"

	app "github.com/xgodev/chat-agent/gen/builder/chat-agent"
)

const tenant = `{"acme": {"models": {"claude": "opus", "gemini": "pro"}, "tools": [],
	"max_turns": 5, "system_prompt": "be brief", "credentials": []}}`

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "chat-agent")
	if err != nil {
		panic(err)
	}
	file := filepath.Join(dir, "tenant.json")
	if err := os.WriteFile(file, []byte(tenant), 0o600); err != nil {
		panic(err)
	}
	_ = os.Setenv("INTERNAL_PKG_DOMAIN_SERVICE_TENANT_LOADER_FILE", file)
	boost.Start()
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// TestApp checks that every dependency of app chat-agent has a provider, then boots it and
// calls each route.
func TestApp(t *testing.T) {
	// The doors build once per process: both checks share one set of modules.
	modules := append(app.Modules(), fx.NopLogger)
	require.NoError(t, fx.ValidateApp(modules...))

	var srv *boostecho.Server
	require.NoError(t, fx.New(append(modules, fx.Populate(&srv))...).Err())

	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.Instance().ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}

	rec := call(http.MethodGet, "/healthz", "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `{"status":"ok"}`, rec.Body.String())

	rec = call(http.MethodGet, "/bot.png", "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "image/png", rec.Header().Get("Content-Type"))

	rec = call(http.MethodPost, "/", `{"type": "MESSAGE", "space": {"name": "spaces/a",
		"spaceType": "DIRECT_MESSAGE"}, "message": {"thread": {"name": "spaces/a/threads/t"},
		"argumentText": "/new"}, "user": {"email": "ana@example.com"}}`)
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `{"text":"Subject closed: the next question starts from scratch."}`, rec.Body.String())

	rec = call(http.MethodPost, "/webhook", `{"to": "spaces/a", "text": "hi"}`)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}
