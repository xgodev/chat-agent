// Command agent-session runs one question's CLI (claude or gemini) as the agent user: the bot
// starts it, behind the image's wrapper, with the CLI's arguments. Its stdin is the bot's stop
// pipe: when it ends, the CLI is stopped.
package main

import (
	"os"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/session"
)

func main() {
	process := session.Process{Stop: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	os.Exit(process.Run(os.Args[1:], session.Environ(os.Environ())))
}
