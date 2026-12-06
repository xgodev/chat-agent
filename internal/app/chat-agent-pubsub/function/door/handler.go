// Package door is the Pub/Sub door: the chat publishes each event to a topic and the bot pulls it.
package door

import (
	"context"
	"encoding/json"

	cloudevents "github.com/cloudevents/sdk-go/v2"
	"github.com/xgodev/boost/wrapper/log"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/message"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/message/replier"
	"github.com/xgodev/chat-agent/internal/pkg/server/rest/model"
)

// Handler turns each pulled message into a reply in the chat thread, then the followup.
type Handler struct {
	receiver message.Receiver
	replier  replier.Replier
	// background runs the followups; tests swap it to wait for them.
	background func(func())
}

// New provides the handler.
// @Provide(index=0)
func New(receiver message.Receiver, replies replier.Replier) *Handler {
	return &Handler{receiver: receiver, replier: replies, background: func(run func()) { go run() }}
}

// Handle answers one event. The message body is the event JSON the HTTP door receives. There
// is no synchronous answer, so the immediate reply is posted through the replier; an error
// there makes Pub/Sub deliver the message again. A message that is not a chat event is dropped:
// delivering it again would fail the same way forever.
// @Function(adapter=pubsub, app=chat-agent-pubsub)
func (h *Handler) Handle(ctx context.Context, in cloudevents.Event) (*cloudevents.Event, error) {
	logger := log.FromContext(ctx)
	var event model.Event
	if err := json.Unmarshal(in.Data(), &event); err != nil {
		logger.WithError(err).Errorf("dropping a message that is not a chat event id=%s", in.ID())
		return nil, nil
	}
	request, ok, err := event.Request()
	if err != nil {
		logger.WithError(err).Errorf("dropping an invalid chat event id=%s", in.ID())
		return nil, nil
	}
	if !ok {
		return nil, nil
	}
	reply := h.receiver.Receive(ctx, request)
	posted, err := h.replier.Post(ctx, request.Space, request.Thread, reply.Text, reply.Buttons)
	if err != nil {
		return nil, err
	}
	if reply.Followup != nil {
		later := context.WithoutCancel(ctx)
		h.background(func() {
			if err := reply.Followup(later, posted); err != nil {
				log.FromContext(later).WithError(err).Errorf("followup failed message=%s", posted)
			}
		})
	}
	return nil, nil
}
