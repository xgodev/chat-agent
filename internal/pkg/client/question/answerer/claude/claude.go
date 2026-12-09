// Package claude answers on the Claude CLI, loading every plugin of the tenant's marketplace.
package claude

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/boost/wrapper/log"

	"github.com/xgodev/chat-agent/internal/pkg/client/question/answerer/agent"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/session"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/marketplace/plugins"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer"
)

// Deps is what the Claude answerer runs with.
//
// Root is the folder of the marketplace copy loaded now, read once per question, so a refresh
// in the middle does not change the files this question sees. CLI is the agent session behind
// the image's wrapper, which switches to the agent user. Browser, when set, is the command of the
// headless browser's MCP server; Door, when set, serves the bot's own MCP servers.
type Deps struct {
	// Root returns the marketplace folder loaded now.
	Root func() string
	// CLI is the program that runs the Claude CLI as the agent user.
	CLI string
	// Browser is the browser MCP command, empty for none.
	Browser string
	// Door serves the bot's MCP servers, nil for none.
	Door *mcp.Door
	// Proxy keeps the person's logins in the bot.
	Proxy *proxy.Proxy
	// Run runs the CLI (agent.Run).
	Run agent.Runner
}

type service struct {
	deps    Deps
	origins agent.Origins
}

// New returns the Claude answerer.
func New(deps Deps) answerer.Answerer {
	return &service{deps: deps}
}

// result is the CLI's last stream-json event.
type result struct {
	Type          string         `json:"type"`
	Subtype       string         `json:"subtype"`
	IsError       bool           `json:"is_error"`
	Result        string         `json:"result"`
	SessionID     string         `json:"session_id"`
	Errors        []string       `json:"errors"`
	DurationMS    int64          `json:"duration_ms"`
	DurationAPIMS int64          `json:"duration_api_ms"`
	NumTurns      int            `json:"num_turns"`
	TotalCostUSD  float64        `json:"total_cost_usd"`
	Usage         map[string]any `json:"usage"`
	Message       struct {
		Content []struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"content"`
	} `json:"message"`
}

// Ask runs one fresh CLI for the question; the error says why there is no answer.
//
// The question's env holds the asking user's credentials (CLAUDE_CODE_OAUTH_TOKEN makes it run
// on their plan); the agent session turns them into files and settings. Only the user settings
// of the CLI config (where the plugins the tenant's ones depend on are installed) and the
// project ones (the bot's CLAUDE.md) are loaded, and only the command's tools exist. Without a
// session the CLI saves no transcript; with one, the transcript goes through a handoff folder.
func (s *service) Ask(ctx context.Context, question entity.Question) (entity.Answer, error) {
	work, err := agent.Prepare(s.deps.Root(), question, s.deps.Proxy)
	if err != nil {
		return entity.Answer{}, err
	}
	defer work.Close()
	command := question.Command
	servers := map[string]any{}
	for name, endpoint := range agent.OAuth(command.Tokens, work.Env) {
		servers[name] = http(endpoint.URL, endpoint.Token)
	}
	if s.deps.Door != nil {
		endpoints, closeDoor := s.deps.Door.Open(work.Requester, work.User)
		defer closeDoor()
		for name, endpoint := range endpoints {
			servers[name] = http(endpoint.URL, endpoint.Token)
		}
	}
	if s.deps.Browser != "" {
		servers["browser"] = map[string]any{"type": "stdio", "command": s.deps.Browser,
			"args": []string{"--allowed-origins", s.origins.Allowed(command.AllowedSites, work.Root, work.Paths)}}
	}
	pluginTools, err := plugins.MCPTools(work.Paths)
	if err != nil {
		return entity.Answer{}, err
	}
	allowed := append([]string{}, command.Tools...)
	for name := range servers {
		allowed = append(allowed, "mcp__"+name)
	}
	config, _ := json.Marshal(map[string]any{"mcpServers": servers})
	// The agent session hands it to the CLI in a file of the question: a command line is readable
	// by every user, and the servers carry the question's tokens.
	work.Env[session.MCPConfigEnv] = string(config)
	args := []string{"-p", "--output-format", "stream-json", "--verbose",
		"--system-prompt", command.SystemPrompt, "--tools", strings.Join(command.Tools, ","),
		"--allowedTools", strings.Join(append(allowed, pluginTools...), ","),
		"--permission-mode", "dontAsk", "--setting-sources", "user,project",
		"--model", command.Model}
	if command.MaxTurns > 0 {
		args = append(args, "--max-turns", strconv.Itoa(command.MaxTurns))
	}
	for _, path := range work.Paths {
		args = append(args, "--plugin-dir", path)
	}
	switch {
	case question.Session == nil:
		args = append(args, "--no-session-persistence")
	case question.Session.Transcript == nil:
		args = append(args, "--session-id", question.Session.ID)
	default:
		args = append(args, "--resume", question.Session.ID)
	}
	// The CLI keeps the system prompt of a session's first question when it resumes, so what
	// changes per question (the credentials saved so far) goes with the question.
	text := question.Text
	if question.Context != "" {
		text = question.Context + "\n\n" + text
	}
	work.Env[session.QuestionEnv] = text
	last, err := s.run(ctx, command.Model, args, work.Env)
	if err != nil {
		return entity.Answer{}, err
	}
	answer := entity.Answer{Text: last.Result}
	if transcript := work.Outgoing(); transcript != nil {
		answer.Session = &entity.Session{ID: last.SessionID, Transcript: transcript, IA: question.Session.IA}
	}
	answer.Images, answer.Files = work.Produced()
	return answer, nil
}

// run reads the CLI's stream to its end: only then has the CLI exited, which is when the agent
// session hands the transcript back.
func (s *service) run(ctx context.Context, model string, args []string, env map[string]string) (result, error) {
	logger := log.FromContext(ctx)
	started := time.Now()
	var last *result
	code, stderr, err := s.deps.Run(ctx, s.deps.CLI, args, env, func(line string) {
		var event result
		if json.Unmarshal([]byte(line), &event) != nil {
			return
		}
		for _, block := range event.Message.Content {
			if event.Type == "assistant" && block.Type == "tool_use" {
				logger.Infof("tool ia=claude name=%s seconds=%.1f", block.Name, time.Since(started).Seconds())
			}
		}
		if event.Type == "result" {
			last = &event
		}
	})
	if err != nil {
		return result{}, err
	}
	if last == nil {
		lines := strings.Split(strings.TrimSpace(stderr), "\n")
		logger.Warnf("failure ia=claude code=%d stderr=%s", code, strings.Join(lines, " | "))
		return result{}, errors.NewInternal(nil, "the session ended without a result")
	}
	logger.Infof("result model=%s duration_ms=%d api_duration_ms=%d turns=%d cost_usd=%g"+
		" input_tokens=%v output_tokens=%v cache_read_tokens=%v cache_creation_tokens=%v error=%t",
		model, last.DurationMS, last.DurationAPIMS, last.NumTurns, last.TotalCostUSD,
		last.Usage["input_tokens"], last.Usage["output_tokens"], last.Usage["cache_read_input_tokens"],
		last.Usage["cache_creation_input_tokens"], last.IsError)
	if last.IsError || last.Result == "" {
		reasons := last.Errors
		if len(reasons) == 0 {
			reasons = []string{last.Subtype}
		}
		return result{}, errors.NewInternal(nil, strings.Join(reasons, "; "))
	}
	return *last, nil
}

func http(url, token string) map[string]any {
	return map[string]any{"type": "http", "url": url, "headers": map[string]string{"Authorization": "Bearer " + token}}
}
