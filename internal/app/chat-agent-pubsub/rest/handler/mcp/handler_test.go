package mcp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp"
)

func TestServe(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/mcp/chat", strings.NewReader(`{}`))
	req.Header.Set(echo.HeaderAuthorization, "Bearer nope")
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(req, rec)
	c.SetParamNames("server")
	c.SetParamValues("chat")
	_ = New(mcp.New("http://bot/mcp", mcp.Server{Name: "chat"})).Serve(c)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}
