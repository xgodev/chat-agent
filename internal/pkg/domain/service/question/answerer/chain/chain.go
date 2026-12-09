// Package chain builds the answerer the bot asks: one limit for every AI (each question is a
// CLI process, whichever it is), the time limit counted from when the question runs, not while
// it waits, and the answerer of each AI.
package chain

import (
	"github.com/xgodev/chat-agent/internal/pkg/client/question/answerer/agent"
	"github.com/xgodev/chat-agent/internal/pkg/client/question/answerer/claude"
	"github.com/xgodev/chat-agent/internal/pkg/client/question/answerer/echo"
	"github.com/xgodev/chat-agent/internal/pkg/client/question/answerer/gemini"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/marketplace/refresher"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer/limited"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer/routed"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer/timed"
)

// New provides the answerer of the bot: the AI CLIs through the agent program, reading the
// marketplace copy loaded, with the bot's MCP servers behind door and the person's logins behind
// credentials, or the echo when no agent is set.
// @Provide(index=0)
func New(o *Options, program *agent.Options, door *mcp.Door, credentials *proxy.Proxy, loaded *refresher.Loaded) answerer.Answerer {
	each := map[string]answerer.Answerer{"claude": echo.New(), "gemini": echo.New()}
	if program.Program != "" {
		each["claude"] = claude.New(claude.Deps{Root: loaded.Root, CLI: program.Program, Browser: o.Browser, Door: door, Proxy: credentials, Run: agent.Run})
		each["gemini"] = gemini.New(gemini.Deps{Root: loaded.Root, CLI: program.Program, Browser: o.Browser, Door: door, Proxy: credentials,
			Installed: loaded.Installed, Run: agent.Run})
	}
	return limited.New(timed.New(routed.New(each), o.QuestionTimeout), o.MaxConcurrent)
}
