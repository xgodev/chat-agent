// Package mcp serves POST /mcp/:server in the Pub/Sub app: the bot's MCP servers for the
// agent's CLI, on the pod's own port, as the HTTP app serves them.
package mcp

import (
	"github.com/labstack/echo/v4"

	chat "github.com/xgodev/chat-agent/internal/app/chat-agent/rest/handler/mcp"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp"
)

// Handler hands each MCP message to the door.
type Handler struct {
	chat *chat.Handler
}

// New provides the handler.
// @Provide(index=0)
func New(door *mcp.Door) *Handler {
	return &Handler{chat: chat.New(door)}
}

// Serve answers one MCP message sent with Bearer <the question's token>.
// @REST(method=POST, path=/mcp/:server, app=chat-agent-pubsub)
func (h *Handler) Serve(c echo.Context) error {
	return h.chat.Serve(c)
}
