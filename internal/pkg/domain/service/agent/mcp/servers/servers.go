// Package servers provides the MCP door with every server of the bot.
package servers

import (
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp/chat"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/webhook/sender"
)

// Options are where the agent reaches the door.
// @Config
type Options struct {
	URL string `default:"http://127.0.0.1:8080/mcp" desc:"the bot's MCP door as the agent's CLI reaches it"`
}

// Provide provides the door with the bot's servers.
// @Provide(index=0)
func Provide(o *Options, webhook sender.Sender) *mcp.Door {
	return mcp.New(o.URL, chat.Server(webhook))
}
