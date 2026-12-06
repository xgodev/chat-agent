// Package chat is the chat MCP server: the agent sends a chat message to a person or a group
// when the asking user wants it, through the same delivery as the webhook, signed with who asked.
package chat

import (
	"context"
	"fmt"
	"strings"

	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/webhook/sender"
)

// Name is the server name.
const Name = "chat"

// Replies of send_message.
const (
	// Sent is the reply of a sent message.
	Sent = "Message sent."
	// Unknown is the reply when the person never talked to the bot in private (%s: to).
	Unknown = "%s never talked to me in private, so I cannot send it. Ask the person to open" +
		" a private conversation with me once."
	// Refused is the reply when the chat refused the message (%s: why).
	Refused = "The chat refused the message (for a group, I must be a member): %s"
	// VaultFailed is the reply when the store failed (%s: why).
	VaultFailed = "the credentials vault failed: %s"
)

// Server returns the chat server, whose messages go through webhook.
func Server(webhook sender.Sender) mcp.Server {
	return mcp.Server{Name: Name, Tools: []mcp.Tool{{
		Name: "send_message",
		Description: "Sends a chat message, signed with who asked, to a person (email) or a group" +
			" (spaces/...). Only when the person asks to send or tell someone something." +
			" The person must have talked to me in private before; for a group, I must be" +
			" a member.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"to":   map[string]string{"type": "string", "description": "the person's email or the group's spaces/..."},
				"text": map[string]string{"type": "string", "description": "text in the chat format (*bold*, <url|link>)"},
			},
			"required": []string{"to", "text"},
		},
		Call: func(ctx context.Context, requester string, args map[string]any) mcp.Result {
			return send(ctx, webhook, requester, args)
		},
	}}}
}

func send(ctx context.Context, webhook sender.Sender, requester string, args map[string]any) mcp.Result {
	to := strings.TrimSpace(text(args["to"]))
	_, err := webhook.Forward(ctx, requester, to, text(args["text"]))
	switch {
	case err == nil:
		return mcp.Result{Text: Sent}
	case errors.IsNotValid(err), errors.IsBadRequest(err):
		return mcp.Result{Text: err.Error(), Error: true}
	case errors.IsNotFound(err):
		return mcp.Result{Text: fmt.Sprintf(Unknown, to), Error: true}
	case errors.IsServiceUnavailable(err):
		return mcp.Result{Text: fmt.Sprintf(VaultFailed, err), Error: true}
	}
	return mcp.Result{Text: fmt.Sprintf(Refused, err), Error: true}
}

func text(value any) string {
	if value == nil {
		return ""
	}
	if s, ok := value.(string); ok {
		return s
	}
	return fmt.Sprint(value)
}
