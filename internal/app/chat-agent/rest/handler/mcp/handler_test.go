package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp"
)

type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, errors.New("broken") }

func serve(door *mcp.Door, token string, body any) (int, string) {
	var req *http.Request
	if reader, ok := body.(failingBody); ok {
		req = httptest.NewRequest(http.MethodPost, "/mcp/chat", reader)
	} else {
		req = httptest.NewRequest(http.MethodPost, "/mcp/chat", strings.NewReader(body.(string)))
	}
	req.Header.Set(echo.HeaderAuthorization, "Bearer "+token)
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(req, rec)
	c.SetParamNames("server")
	c.SetParamValues("chat")
	_ = New(door).Serve(c)
	return rec.Code, strings.TrimSpace(rec.Body.String())
}

func TestServe(t *testing.T) {
	door := mcp.New("http://bot/mcp", mcp.Server{Name: "chat", Tools: []mcp.Tool{{
		Name: "x", Call: func(context.Context, string, map[string]any) mcp.Result { return mcp.Result{} },
	}}})
	endpoints, closeIt := door.Open("ana@x.com", 1002)
	defer closeIt()
	token := endpoints["chat"].Token

	code, body := serve(door, token, `{"jsonrpc": "2.0", "id": 1, "method": "ping"}`)
	assert.Equal(t, http.StatusOK, code)
	assert.JSONEq(t, `{"jsonrpc": "2.0", "id": 1, "result": {}}`, body)

	code, body = serve(door, token, `{"jsonrpc": "2.0", "method": "notifications/initialized"}`)
	assert.Equal(t, http.StatusAccepted, code)
	assert.Empty(t, body)

	code, _ = serve(door, "wrong", `{}`)
	assert.Equal(t, http.StatusUnauthorized, code)

	userOf = func(*http.Request) int { return 1003 }
	code, _ = serve(door, token, `{"jsonrpc": "2.0", "id": 1, "method": "ping"}`)
	userOf = func(*http.Request) int { return 1002 }
	assert.Equal(t, http.StatusUnauthorized, code, "the token sent by another question's user is refused")

	code, body = serve(door, token, failingBody{})
	assert.Equal(t, http.StatusBadRequest, code)
	assert.JSONEq(t, `{"detail": "unreadable body"}`, body)
}
