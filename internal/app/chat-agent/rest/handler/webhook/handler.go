// Package webhook serves POST /webhook, where other systems send messages through the bot.
package webhook

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/webhook/sender"
)

// bearer starts the Authorization header of a system.
const bearer = "Bearer "

// Handler posts what the systems send.
type Handler struct {
	sender sender.Sender
}

// New provides the handler.
// @Provide(index=0)
func New(webhook sender.Sender) *Handler {
	return &Handler{sender: webhook}
}

// Send posts {"to": "spaces/..." or an email, "text": "..."} sent with Bearer <token>.
// @REST(method=POST, path=/webhook, app=chat-agent)
// @REST(method=POST, path=/webhook, server=web, app=chat-agent-web)
func (h *Handler) Send(c echo.Context) error {
	var raw any
	if err := json.NewDecoder(c.Request().Body).Decode(&raw); err != nil {
		return detail(c, http.StatusBadRequest, "the body is not JSON")
	}
	body, _ := raw.(map[string]any)
	to, isText := body["to"].(string)
	text, alsoText := body["text"].(string)
	if !isText || !alsoText {
		return detail(c, http.StatusBadRequest, "expected {to, text} as text")
	}
	token := ""
	if authorization := c.Request().Header.Get(echo.HeaderAuthorization); strings.HasPrefix(authorization, bearer) {
		token = strings.TrimPrefix(authorization, bearer)
	}
	message, err := h.sender.Send(c.Request().Context(), token, to, text)
	if err != nil {
		return detail(c, status(err), err.Error())
	}
	return c.JSON(http.StatusOK, map[string]string{"message": message})
}

// status is the HTTP status of a send error.
func status(err error) int {
	switch {
	case errors.IsUnauthorized(err):
		return http.StatusUnauthorized
	case errors.IsNotValid(err), errors.IsBadRequest(err):
		return http.StatusBadRequest
	case errors.IsNotFound(err):
		return http.StatusNotFound
	case errors.IsServiceUnavailable(err):
		return http.StatusServiceUnavailable
	}
	return http.StatusBadGateway
}

func detail(c echo.Context, code int, text string) error {
	return c.JSON(code, map[string]string{"detail": text})
}
