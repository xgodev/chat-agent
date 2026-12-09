// Command agent-session runs one question's CLI (claude or gemini) as the agent user: the bot
// starts it, behind the image's wrapper, with the CLI's arguments. Its stdin is the bot's stop
// pipe: when it ends, the CLI is stopped. With session.KubeconfigCommand first, it rewrites the
// question's kubeconfig instead (the gcloud wrapper runs it).
package main

import (
	"fmt"
	"os"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/session"
)

func main() {
	if len(os.Args) == 5 && os.Args[1] == session.KubeconfigCommand {
		if err := session.Kubeconfig(os.Args[2], os.Args[3], os.Args[4]); err != nil {
			_, _ = fmt.Fprintf(os.Stderr, "agent-session: %v\n", err)
			os.Exit(1)
		}
		return
	}
	self, _ := os.Executable()
	process := session.Process{Stop: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Self: self}
	os.Exit(process.Run(os.Args[1:], session.Environ(os.Environ())))
}
