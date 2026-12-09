// Package credentials serves /credentials in the Pub/Sub app: the bot's credential proxy for
// the agent's git and kubectl, on the pod's own port, as the HTTP app serves it.
package credentials

import (
	"github.com/labstack/echo/v4"

	chat "github.com/xgodev/chat-agent/internal/app/chat-agent/rest/handler/credentials"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
)

// Handler answers the agent with the logins of its question.
type Handler struct {
	chat *chat.Handler
}

// New provides the handler.
// @Provide(index=0)
func New(credentials *proxy.Proxy) *Handler {
	return &Handler{chat: chat.New(credentials)}
}

// Git sends a git request to the host, with the person's token instead of the question's.
// @REST(method=GET, path=/credentials/git/:host/*, app=chat-agent-pubsub)
// @REST(method=POST, path=/credentials/git/:host/*, app=chat-agent-pubsub)
func (h *Handler) Git(c echo.Context) error {
	return h.chat.Git(c)
}

// GKE sends a kubectl request to a GKE cluster, with the person's Google access token instead
// of the question's token.
// @REST(method=GET, path=/credentials/gke/:project/:location/:cluster/*, app=chat-agent-pubsub)
// @REST(method=POST, path=/credentials/gke/:project/:location/:cluster/*, app=chat-agent-pubsub)
// @REST(method=PUT, path=/credentials/gke/:project/:location/:cluster/*, app=chat-agent-pubsub)
// @REST(method=PATCH, path=/credentials/gke/:project/:location/:cluster/*, app=chat-agent-pubsub)
// @REST(method=DELETE, path=/credentials/gke/:project/:location/:cluster/*, app=chat-agent-pubsub)
func (h *Handler) GKE(c echo.Context) error {
	return h.chat.GKE(c)
}
