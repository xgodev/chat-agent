// Package health serves GET /healthz, the probe of the indexer's deploy.
package health

import (
	"net/http"

	"github.com/labstack/echo/v4"
)

// Healthz answers that the indexer is up.
// @REST(method=GET, path=/healthz, app=chat-agent-indexer)
func Healthz(c echo.Context) error {
	return c.JSON(http.StatusOK, map[string]string{"status": "ok"})
}
