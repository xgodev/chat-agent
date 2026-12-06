// Package chain builds the answerer the bot asks: one limit for every AI (each question is a
// CLI process, whichever it is), the time limit counted from when the question runs, not while
// it waits, and the answerer of each AI.
package chain

import (
	"github.com/xgodev/chat-agent/internal/pkg/client/question/answerer/echo"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer/limited"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer/routed"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer/timed"
)

// New provides the answerer of the bot.
// @Provide(index=0)
func New(o *Options) answerer.Answerer {
	each := map[string]answerer.Answerer{"claude": echo.New(), "gemini": echo.New()}
	return limited.New(timed.New(routed.New(each), o.QuestionTimeout), o.MaxConcurrent)
}
