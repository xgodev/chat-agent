package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func door() *Door {
	return New("http://bot/mcp", Server{Name: "chat", Tools: []Tool{{
		Name: "echo", Description: "repeats", Schema: map[string]any{"type": "object"},
		Call: func(_ context.Context, requester string, args map[string]any) Result {
			return Result{Text: requester + ": " + args["text"].(string), Error: args["text"] == "bad"}
		},
	}}})
}

func call(d *Door, server, token, body string) (int, string) {
	status, reply := d.Handle(context.Background(), server, token, 1002, []byte(body))
	if reply == nil {
		return status, ""
	}
	raw, _ := json.Marshal(reply)
	return status, string(raw)
}

func TestDoor(t *testing.T) {
	d := door()
	endpoints, closeIt := d.Open("ana@x.com", 1002)
	token := endpoints["chat"].Token
	assert.Equal(t, "http://bot/mcp/chat", endpoints["chat"].URL)

	status, _ := d.Handle(context.Background(), "chat", token, 1003, []byte(`{"jsonrpc": "2.0", "id": 1, "method": "ping"}`))
	assert.Equal(t, http.StatusUnauthorized, status, "the token sent by another question's user is refused")

	status, body := call(d, "chat", token, `{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": "2025-03-26"}}`)
	assert.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"jsonrpc": "2.0", "id": 1, "result": {"protocolVersion": "2025-03-26",
		"capabilities": {"tools": {}}, "serverInfo": {"name": "chat", "version": "1"}}}`, body)
	_, body = call(d, "chat", token, `{"jsonrpc": "2.0", "id": 2, "method": "initialize"}`)
	assert.Contains(t, body, defaultVersion)

	status, body = call(d, "chat", token, `{"jsonrpc": "2.0", "method": "notifications/initialized"}`)
	assert.Equal(t, http.StatusAccepted, status)
	assert.Empty(t, body)

	_, body = call(d, "chat", token, `{"jsonrpc": "2.0", "id": "p", "method": "ping"}`)
	assert.JSONEq(t, `{"jsonrpc": "2.0", "id": "p", "result": {}}`, body)

	_, body = call(d, "chat", token, `{"jsonrpc": "2.0", "id": 3, "method": "tools/list"}`)
	assert.JSONEq(t, `{"jsonrpc": "2.0", "id": 3, "result": {"tools": [
		{"name": "echo", "description": "repeats", "inputSchema": {"type": "object"}}]}}`, body)

	_, body = call(d, "chat", token, `{"jsonrpc": "2.0", "id": 4, "method": "tools/call", "params": {"name": "echo", "arguments": {"text": "hi"}}}`)
	assert.JSONEq(t, `{"jsonrpc": "2.0", "id": 4, "result": {"content": [{"type": "text", "text": "ana@x.com: hi"}], "isError": false}}`, body)
	_, body = call(d, "chat", token, `{"jsonrpc": "2.0", "id": 5, "method": "tools/call", "params": {"name": "echo", "arguments": {"text": "bad"}}}`)
	assert.Contains(t, body, `"isError":true`)

	_, body = call(d, "chat", token, `{"jsonrpc": "2.0", "id": 6, "method": "tools/call", "params": {"name": "nope"}}`)
	assert.JSONEq(t, `{"jsonrpc": "2.0", "id": 6, "error": {"code": -32602, "message": "unknown tool nope"}}`, body)
	_, body = call(d, "chat", token, `{"jsonrpc": "2.0", "id": 7, "method": "resources/list"}`)
	assert.JSONEq(t, `{"jsonrpc": "2.0", "id": 7, "error": {"code": -32601, "message": "method not found: resources/list"}}`, body)

	status, body = call(d, "chat", token, `nope`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.JSONEq(t, `{"jsonrpc": "2.0", "id": null, "error": {"code": -32700, "message": "parse error"}}`, body)

	status, _ = call(d, "docs", token, `{}`)
	assert.Equal(t, http.StatusNotFound, status)

	closeIt()
	status, body = call(d, "chat", token, `{"jsonrpc": "2.0", "id": 1, "method": "ping"}`)
	assert.Equal(t, http.StatusUnauthorized, status)
	assert.JSONEq(t, `{"detail": "invalid token"}`, body)
}
