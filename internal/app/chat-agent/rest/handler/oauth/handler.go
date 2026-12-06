// Package oauth serves GET /oauth/callback, where an OAuth server sends the user back with the
// code of the login they just authorized.
package oauth

import (
	"context"
	"fmt"
	"html"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/credential/oauth"
)

const (
	// Done is the page of a saved login; %s is the credential kind.
	Done = "%s is connected. Go back to the chat and ask again."
	// Failed is the page of a login that was not saved; %s is the reason.
	Failed = "I could not connect: %s. Ask for a new link in the chat."
	// Off is the reason when no credential of the tenant signs in with OAuth.
	Off = "OAuth is off"
	// Incomplete is the reason when the server sent back an error or no code.
	Incomplete = "incomplete authorization"
)

// Completer saves the login of an authorized code (oauth.Service).
type Completer interface {
	Complete(ctx context.Context, code, state string) (user, kind string, err error)
}

// Handler finishes the OAuth logins.
type Handler struct {
	completer Completer
}

// New provides the handler; service is nil when OAuth is off.
// @Provide(index=0)
func New(service *oauth.Service) *Handler {
	if service == nil {
		return &Handler{}
	}
	return &Handler{completer: service}
}

// Callback saves the login and tells the user to go back to the chat.
// @REST(method=GET, path=/oauth/callback, app=chat-agent)
func (h *Handler) Callback(c echo.Context) error {
	if h.completer == nil {
		return page(c, http.StatusNotFound, fmt.Sprintf(Failed, Off))
	}
	code, state := c.QueryParam("code"), c.QueryParam("state")
	if c.QueryParam("error") != "" || code == "" || state == "" {
		return page(c, http.StatusBadRequest, fmt.Sprintf(Failed, Incomplete))
	}
	_, kind, err := h.completer.Complete(c.Request().Context(), code, state)
	switch {
	case err == nil:
		return page(c, http.StatusOK, fmt.Sprintf(Done, kind))
	case errors.IsNotValid(err):
		return page(c, http.StatusBadRequest, fmt.Sprintf(Failed, err.Error()))
	}
	return page(c, http.StatusBadGateway, fmt.Sprintf(Failed, err.Error()))
}

func page(c echo.Context, code int, text string) error {
	return c.HTML(code, "<!doctype html><meta charset=utf-8><title>chat-agent</title><p>"+html.EscapeString(text)+"</p>")
}
