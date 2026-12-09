// Package mcp is the bot's own MCP servers (chat, docs, learn) over HTTP, for the agent's CLI,
// which runs in another process as another user.
//
// Each question gets a random token that carries the asking user's email and the uid the
// question runs as; the CLI sends it as Authorization: Bearer <token>, and it works only from
// that uid. The token exists only while its question runs, so a tool signs
// with the right email and the bot's own secrets stay in the bot.
package mcp

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"sync"
)

// Result is what a tool returns to the agent: a text, marked as an error or not.
type Result struct {
	// Text is the tool's answer.
	Text string
	// Error is true when the tool failed.
	Error bool
}

// Tool is one tool of a server: Call runs it for requester (the asking user's email).
type Tool struct {
	// Name is the tool name.
	Name string
	// Description tells the agent when to use it.
	Description string
	// Schema is the JSON schema of its arguments.
	Schema map[string]any
	// Call runs the tool.
	Call func(ctx context.Context, requester string, args map[string]any) Result
}

// Server is a named set of tools: mcp__<Name>__<tool> for the agent.
type Server struct {
	// Name is the server name.
	Name string
	// Tools are its tools.
	Tools []Tool
}

// Endpoint is how the CLI reaches one server during one question.
type Endpoint struct {
	// URL is the server's address.
	URL string
	// Token goes in Authorization: Bearer.
	Token string
}

// Door serves every server of the bot under url/<server>.
type Door struct {
	url     string
	servers map[string]Server
	mu      sync.Mutex
	open    map[string]opened
}

// opened is a question the door is open for.
type opened struct {
	requester string
	user      int
}

// New returns the door at url (http://127.0.0.1:<port>/mcp) for servers.
func New(url string, servers ...Server) *Door {
	byName := make(map[string]Server, len(servers))
	for _, server := range servers {
		byName[server.Name] = server
	}
	return &Door{url: url, servers: byName, open: map[string]opened{}}
}

// Open returns the endpoint of every server for one question of requester, run as user;
// closing it makes the token invalid.
func (d *Door) Open(requester string, user int) (map[string]Endpoint, func()) {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	token := base64.RawURLEncoding.EncodeToString(raw)
	d.mu.Lock()
	d.open[token] = opened{requester: requester, user: user}
	d.mu.Unlock()
	endpoints := make(map[string]Endpoint, len(d.servers))
	for name := range d.servers {
		endpoints[name] = Endpoint{URL: d.url + "/" + name, Token: token}
	}
	return endpoints, func() {
		d.mu.Lock()
		delete(d.open, token)
		d.mu.Unlock()
	}
}

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		ProtocolVersion string         `json:"protocolVersion"`
		Name            string         `json:"name"`
		Arguments       map[string]any `json:"arguments"`
	} `json:"params"`
}

// rpcError is a JSON-RPC error.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// defaultVersion is the MCP version answered when the client names none.
const defaultVersion = "2025-06-18"

// Handle answers one JSON-RPC message (stateless, JSON responses) for server with token, sent
// by user (a token of another user's question is refused); it returns the HTTP status and the body (nil: none).
func (d *Door) Handle(ctx context.Context, server, token string, user int, body []byte) (int, any) {
	d.mu.Lock()
	question, ok := d.open[token]
	d.mu.Unlock()
	if !ok || question.user != user {
		return http.StatusUnauthorized, map[string]string{"detail": "invalid token"}
	}
	tools, ok := d.servers[server]
	if !ok {
		return http.StatusNotFound, map[string]string{"detail": "unknown server " + server}
	}
	var call request
	if err := json.Unmarshal(body, &call); err != nil {
		return http.StatusBadRequest, reply(nil, nil, &rpcError{Code: -32700, Message: "parse error"})
	}
	if len(call.ID) == 0 {
		return http.StatusAccepted, nil
	}
	switch call.Method {
	case "initialize":
		version := call.Params.ProtocolVersion
		if version == "" {
			version = defaultVersion
		}
		return http.StatusOK, reply(call.ID, map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": server, "version": "1"},
		}, nil)
	case "ping":
		return http.StatusOK, reply(call.ID, map[string]any{}, nil)
	case "tools/list":
		listed := make([]map[string]any, len(tools.Tools))
		for i, tool := range tools.Tools {
			listed[i] = map[string]any{"name": tool.Name, "description": tool.Description, "inputSchema": tool.Schema}
		}
		return http.StatusOK, reply(call.ID, map[string]any{"tools": listed}, nil)
	case "tools/call":
		for _, tool := range tools.Tools {
			if tool.Name == call.Params.Name {
				result := tool.Call(ctx, question.requester, call.Params.Arguments)
				return http.StatusOK, reply(call.ID, map[string]any{
					"content": []map[string]string{{"type": "text", "text": result.Text}},
					"isError": result.Error,
				}, nil)
			}
		}
		return http.StatusOK, reply(call.ID, nil, &rpcError{Code: -32602, Message: "unknown tool " + call.Params.Name})
	}
	return http.StatusOK, reply(call.ID, nil, &rpcError{Code: -32601, Message: "method not found: " + call.Method})
}

func reply(id json.RawMessage, result any, err *rpcError) map[string]any {
	message := map[string]any{"jsonrpc": "2.0", "id": id}
	if err != nil {
		message["error"] = err
	} else {
		message["result"] = result
	}
	return message
}
