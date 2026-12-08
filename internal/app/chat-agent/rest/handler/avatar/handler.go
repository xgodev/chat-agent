// Package avatar serves GET /bot.png, the chat app avatar (the chat needs a public https URL).
package avatar

import (
	_ "embed"
	"net/http"
	"os"

	"github.com/labstack/echo/v4"
	"github.com/xgodev/boost/model/errors"
)

//go:embed bot.png
var png []byte

// Options are the settings of the avatar.
// @Config
type Options struct {
	// File is the image served at /bot.png; empty serves the image built into the bot.
	File string `default:"" desc:"image file served at /bot.png; empty: the built-in avatar"`
}

// Handler serves the avatar image.
type Handler struct {
	image       []byte
	contentType string
}

// New reads the image o names once, or takes the built-in one when o names none. A named file
// that cannot be read fails, so the bot does not start with the wrong avatar.
// @Provide(index=0)
func New(o *Options) (*Handler, error) {
	if o.File == "" {
		return &Handler{image: png, contentType: "image/png"}, nil
	}
	image, err := os.ReadFile(o.File)
	if err != nil {
		return nil, errors.NewNotValid(err, "avatar file "+o.File)
	}
	return &Handler{image: image, contentType: http.DetectContentType(image)}, nil
}

// Avatar answers the avatar image.
// @REST(method=GET, path=/bot.png, app=chat-agent)
// @REST(method=GET, path=/bot.png, server=web, app=chat-agent-web)
func (h *Handler) Avatar(c echo.Context) error {
	return c.Blob(http.StatusOK, h.contentType, h.image)
}
