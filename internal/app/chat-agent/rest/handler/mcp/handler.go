// Package mcp serves POST /mcp/:server, the bot's MCP servers for the agent's CLI.
package mcp

import (
	"io"
	"net/http"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/peer"
)

// userOf returns the uid that opened the connection of a request: a question's token works
// only from its own user. Tests replace it.
var userOf = peer.Of

// Handler hands each MCP message to the door.
type Handler struct {
	door *mcp.Door
}

// New provides the handler.
// @Provide(index=0)
func New(door *mcp.Door) *Handler {
	return &Handler{door: door}
}

// Serve answers one MCP message sent with Bearer <the question's token>.
// @REST(method=POST, path=/mcp/:server, app=chat-agent)
// @REST(method=POST, path=/mcp/:server, server=web, app=chat-agent-web)
func (h *Handler) Serve(c echo.Context) error {
	body, err := io.ReadAll(c.Request().Body)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"detail": "unreadable body"})
	}
	token := strings.TrimPrefix(c.Request().Header.Get(echo.HeaderAuthorization), "Bearer ")
	status, reply := h.door.Handle(c.Request().Context(), c.Param("server"), token, userOf(c.Request()), body)
	if reply == nil {
		return c.NoContent(status)
	}
	return c.JSON(status, reply)
}
