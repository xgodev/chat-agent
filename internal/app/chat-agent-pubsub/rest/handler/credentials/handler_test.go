package credentials

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
)

func TestServe(t *testing.T) {
	h := New(proxy.New(proxy.Config{URL: "http://bot/credentials", Hosts: proxy.Hosts}))
	e := echo.New()
	e.GET("/credentials/git/:host/*", h.Git)
	e.GET("/credentials/gke/:project/:location/:cluster/*", h.GKE)
	for _, path := range []string{"/credentials/git/gitlab/x", "/credentials/gke/p/l/c/api"} {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusUnauthorized, rec.Code, path)
	}
}
