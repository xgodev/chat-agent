// Package avatar serves GET /bot.png, the chat app avatar (the chat needs a public https URL).
package avatar

import (
	_ "embed"
	"net/http"

	"github.com/labstack/echo/v4"
)

//go:embed bot.png
var png []byte

// Avatar answers the avatar image.
// @REST(method=GET, path=/bot.png, app=chat-agent)
func Avatar(c echo.Context) error {
	return c.Blob(http.StatusOK, "image/png", png)
}
