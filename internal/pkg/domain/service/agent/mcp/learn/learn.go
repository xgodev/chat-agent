// Package learn is the learn MCP server: the agent searches the learning queue and records what
// the asking user wants it to learn, with the bot's own token, which never reaches the agent.
package learn

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/xgodev/boost/wrapper/log"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/learning/queue"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/webhook/sender"
)

// Name is the server name.
const Name = "learn"

// Texts of the server.
const (
	// Recorded is the reply of a recorded request.
	Recorded = "Recorded in the queue."
	// Missing is the reply of record without a title or an iid.
	Missing = "missing title (or iid)"
	// Opened is the notice of a new item to the people who look after the queue (%s: link,
	// title).
	Opened = "New request in the learning queue: <%s|%s>"
)

// Server returns the learn server on items; each new item is told, signed with who asked, to
// every email of notify through webhook.
func Server(items queue.Queue, webhook sender.Sender, notify []string) mcp.Server {
	return mcp.Server{Name: Name, Tools: []mcp.Tool{{
		Name:        "search",
		Description: "Searches the learning queue (open and closed) for an item that already covers the request.",
		Schema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"terms": map[string]string{"type": "string"}},
			"required":   []string{"terms"},
		},
		Call: func(ctx context.Context, _ string, args map[string]any) mcp.Result {
			found, err := items.Search(ctx, text(args["terms"]))
			if err != nil {
				return mcp.Result{Text: err.Error(), Error: true}
			}
			content, _ := json.Marshal(found)
			return mcp.Result{Text: string(content)}
		},
	}, {
		Name: "record",
		Description: "Puts the request in the learning queue. With `iid`, adds to the item that already" +
			" covers the subject; without it, opens a new one with `title`.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"title": map[string]string{"type": "string"},
				"description": map[string]string{"type": "string", "description": "what the person said," +
					" what the skill or the agent does today and what must change"},
				"iid": map[string]string{"type": "integer"},
			},
			"required": []string{"description"},
		},
		Call: func(ctx context.Context, requester string, args map[string]any) mcp.Result {
			return record(ctx, items, webhook, notify, requester, args)
		},
	}}}
}

func record(ctx context.Context, items queue.Queue, webhook sender.Sender, notify []string, requester string,
	args map[string]any) mcp.Result {
	description := text(args["description"]) + "\n\n" + fmt.Sprintf(queue.Requested, requester)
	iid, _ := strconv.Atoi(text(args["iid"]))
	title := text(args["title"])
	switch {
	case iid > 0:
		if err := items.Comment(ctx, iid, description); err != nil {
			return mcp.Result{Text: err.Error(), Error: true}
		}
	case title != "":
		opened, err := items.Open(ctx, title, description)
		if err != nil {
			return mcp.Result{Text: err.Error(), Error: true}
		}
		notice := fmt.Sprintf(Opened, items.Link(opened), title)
		for _, to := range notify {
			if _, err := webhook.Forward(ctx, requester, to, notice); err != nil {
				log.FromContext(ctx).WithError(err).Warnf("learning notice failed iid=%d to=%s", opened, to)
			}
		}
	default:
		return mcp.Result{Text: Missing, Error: true}
	}
	return mcp.Result{Text: Recorded}
}

func text(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return fmt.Sprint(value)
}
