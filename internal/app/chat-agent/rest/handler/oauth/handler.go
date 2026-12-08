// Package oauth serves GET /oauth/callback, where an OAuth server sends the user back with the
// code of the login they just authorized.
package oauth

import (
	"context"
	"html"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/credential/oauth"
)

// Completer saves the login of an authorized code (oauth.Service).
type Completer interface {
	Complete(ctx context.Context, code, state string) (user, kind string, err error)
}

// Handler finishes the OAuth logins.
type Handler struct {
	completer Completer
	texts     entity.Texts
}

// New provides the handler, in the tenant's texts; service is nil when OAuth is off.
// @Provide(index=0)
func New(service *oauth.Service, command *entity.Command) *Handler {
	if service == nil {
		return &Handler{texts: command.Texts}
	}
	return &Handler{completer: service, texts: command.Texts}
}

// Callback saves the login and tells the user to go back to the chat.
// @REST(method=GET, path=/oauth/callback, app=chat-agent)
// @REST(method=GET, path=/oauth/callback, server=web, app=chat-agent-web)
func (h *Handler) Callback(c echo.Context) error {
	if h.completer == nil {
		return page(c, http.StatusNotFound, h.failed(h.texts.Say(entity.MsgOAuthOff)))
	}
	code, state := c.QueryParam("code"), c.QueryParam("state")
	if c.QueryParam("error") != "" || code == "" || state == "" {
		return page(c, http.StatusBadRequest, h.failed(h.texts.Say(entity.MsgOAuthIncomplete)))
	}
	_, kind, err := h.completer.Complete(c.Request().Context(), code, state)
	switch {
	case err == nil:
		return page(c, http.StatusOK, h.texts.Say(entity.MsgOAuthDone, "kind", kind))
	case errors.IsNotValid(err):
		return page(c, http.StatusBadRequest, h.failed(err.Error()))
	}
	return page(c, http.StatusBadGateway, h.failed(err.Error()))
}

func page(c echo.Context, code int, text string) error {
	return c.HTML(code, "<!doctype html><meta charset=utf-8><title>chat-agent</title><p>"+html.EscapeString(text)+"</p>")
}

// failed is the page text of a login that was not saved, for reason.
func (h *Handler) failed(reason string) string {
	return h.texts.Say(entity.MsgOAuthFailed, "reason", reason)
}
