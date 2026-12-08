// Package page serves the web chat page: plain HTML, JavaScript and CSS shipped in the binary,
// with no build step. The page talks only to the chat API and the login routes of this server.
package page

import (
	"embed"
	"mime"
	"net/http"
	"path"

	"github.com/labstack/echo/v4"
	"github.com/xgodev/boost/model/errors"
)

// Policy is the Content-Security-Policy of the page: its own scripts, styles and socket only;
// images may also come from the HTTPS links of the answers.
const Policy = "default-src 'self'; img-src 'self' https: data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"

// Public are the paths of the page, served without login so the login buttons show.
var Public = []string{"/", "/static/web/app.js", "/static/web/style.css"}

//go:embed static
var static embed.FS

// Index serves the page.
// @REST(method=GET, path=/, server=web, app=chat-agent-web)
func Index(c echo.Context) error {
	return serve(c, "index.html")
}

// Static serves a file of the page.
// @REST(method=GET, path=/static/web/:file, server=web, app=chat-agent-web)
func Static(c echo.Context) error {
	return serve(c, c.Param("file"))
}

func serve(c echo.Context, name string) error {
	content, err := static.ReadFile("static/" + path.Base(name))
	if err != nil {
		return errors.NotFoundf("%s", name)
	}
	header := c.Response().Header()
	header.Set("Content-Security-Policy", Policy)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Cache-Control", "no-cache")
	return c.Blob(http.StatusOK, mime.TypeByExtension(path.Ext(name)), content)
}
