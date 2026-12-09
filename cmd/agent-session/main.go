// Command agent-session runs one question's CLI (claude or gemini) as the agent user: the bot
// starts it, behind the image's wrapper, with the CLI's arguments. Its stdin is the bot's stop
// pipe: when it ends, the CLI is stopped. With session.KubeconfigCommand first, it rewrites the
// question's kubeconfig instead (the gcloud wrapper runs it, with the question's token in
// proxy.TokenEnv: never on the command line, which every user of the pod can read).
package main

import (
	"fmt"
	"os"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/session"
)

func main() {
	if len(os.Args) == 4 && os.Args[1] == session.KubeconfigCommand {
		if err := session.Kubeconfig(os.Args[2], os.Args[3], os.Getenv(proxy.TokenEnv)); err != nil {
			_, _ = fmt.Fprintf(os.Stderr, "agent-session: %v\n", err)
			os.Exit(1)
		}
		return
	}
	self, _ := os.Executable()
	process := session.Process{Stop: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Self: self}
	os.Exit(process.Run(os.Args[1:], session.Environ(os.Environ())))
}
