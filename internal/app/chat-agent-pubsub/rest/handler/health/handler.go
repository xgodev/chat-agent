// Package health serves GET /healthz in the Pub/Sub app, the probe of the deploy.
package health

import (
	"github.com/labstack/echo/v4"

	chat "github.com/xgodev/chat-agent/internal/app/chat-agent/rest/handler/health"
)

// Healthz answers that the bot is up.
// @REST(method=GET, path=/healthz, app=chat-agent-pubsub)
func Healthz(c echo.Context) error {
	return chat.Healthz(c)
}
