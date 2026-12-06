// Package event serves POST /, where the chat posts every event.
package event

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/boost/wrapper/log"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/message"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/message/replier"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/request/verifier"
	"github.com/xgodev/chat-agent/internal/pkg/server/rest/model"
)

// Handler answers the chat events.
type Handler struct {
	verifier verifier.Verifier
	receiver message.Receiver
	replier  replier.Replier
	// background runs the followups; tests swap it to wait for them.
	background func(func())
}

// New provides the handler.
// @Provide(index=0)
func New(check verifier.Verifier, receiver message.Receiver, replies replier.Replier) *Handler {
	return &Handler{verifier: check, receiver: receiver, replier: replies, background: func(run func()) { go run() }}
}

// Receive answers one event. A reply without followup is the synchronous answer. With a
// followup, the reply is posted through the replier (a synchronous answer has no name to edit
// later) and the followup turns that message into the answer.
// @REST(method=POST, path=/, app=chat-agent)
func (h *Handler) Receive(c echo.Context) error {
	ctx := c.Request().Context()
	if err := h.verifier.Verify(ctx, c.Request().Header.Get(echo.HeaderAuthorization)); err != nil {
		return detail(c, http.StatusUnauthorized, err)
	}
	var event model.Event
	if err := json.NewDecoder(c.Request().Body).Decode(&event); err != nil {
		return detail(c, http.StatusBadRequest, errors.NewBadRequest(err, "the body is not a chat event"))
	}
	request, ok, err := event.Request()
	if err != nil {
		return detail(c, http.StatusBadRequest, err)
	}
	if !ok {
		return c.JSON(http.StatusOK, map[string]any{})
	}
	reply := h.receiver.Receive(ctx, request)
	if reply.Followup == nil {
		return c.JSON(http.StatusOK, model.NewReply(reply))
	}
	posted, err := h.replier.Post(ctx, request.Space, request.Thread, reply.Text, reply.Buttons)
	if err != nil {
		return err
	}
	later := context.WithoutCancel(ctx)
	h.background(func() {
		if err := reply.Followup(later, posted); err != nil {
			log.FromContext(later).WithError(err).Errorf("followup failed message=%s", posted)
		}
	})
	return c.JSON(http.StatusOK, map[string]any{})
}

func detail(c echo.Context, status int, err error) error {
	return c.JSON(status, map[string]string{"detail": err.Error()})
}
