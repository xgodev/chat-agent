package credentials

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
)

func TestServe(t *testing.T) {
	h := New(proxy.New("http://bot/credentials", nil, time.Now, proxy.Hosts...))
	e := echo.New()
	e.GET("/credentials/git/:host/*", h.Git)
	e.GET("/credentials/gcp/token", h.Token)
	e.GET("/credentials/gcp/kubernetes", h.Kubernetes)
	for _, path := range []string{"/credentials/git/gitlab/x", "/credentials/gcp/token", "/credentials/gcp/kubernetes"} {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusUnauthorized, rec.Code, path)
	}
}
