// Package health serves GET /healthz, the probe of the deploy.
package health

import (
	"net/http"

	"github.com/labstack/echo/v4"
)

// Healthz answers that the bot is up.
// @REST(method=GET, path=/healthz, app=chat-agent)
// @REST(method=GET, path=/healthz, server=web, app=chat-agent-web)
func Healthz(c echo.Context) error {
	return c.JSON(http.StatusOK, map[string]string{"status": "ok"})
}
