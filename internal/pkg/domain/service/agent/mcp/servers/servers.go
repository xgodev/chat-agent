// Package servers provides the MCP door with every server of the bot.
package servers

import (
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp/chat"
	docsserver "github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp/docs"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp/learn"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/learning"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/webhook/sender"
)

// Options are where the agent reaches the door.
// @Config
type Options struct {
	URL string `default:"http://127.0.0.1:8080/mcp" desc:"the bot's MCP door as the agent's CLI reaches it"`
}

// Provide provides the door with the bot's servers: chat always, learn when the tenant has a
// learning queue, docs when there is an index.
// @Provide(index=0)
func Provide(o *Options, webhook sender.Sender, queue *learning.Learning,
	index docs.Searcher, command *entity.Command) *mcp.Door {
	servers := []mcp.Server{chat.Server(webhook)}
	if queue != nil && queue.Queue != nil {
		servers = append(servers, learn.Server(queue.Queue, webhook, queue.Notify, command.Texts))
	}
	if index != nil {
		servers = append(servers, docsserver.Server(index))
	}
	return mcp.New(o.URL, servers...)
}
