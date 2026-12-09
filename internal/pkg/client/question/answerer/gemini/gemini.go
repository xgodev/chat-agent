// Package gemini answers on the Gemini CLI, with the skills of every plugin of the tenant's
// marketplace.
package gemini

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/boost/wrapper/log"

	"github.com/xgodev/chat-agent/internal/pkg/client/question/answerer/agent"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/session"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/question/answerer"
)

// cliModels are /model aliases the CLI gets as another name: the CLI turns pro into a 3.x
// preview that a Gemini Code Assist project answered with 404; gemini-2.5-pro answers.
var cliModels = map[string]string{"pro": "gemini-2.5-pro"}

// Deps is what the Gemini answerer runs with: those of the Claude one, plus Installed, the
// folders of the plugins of other marketplaces installed in the agent's config, whose skills the
// question gets too (nil: none).
type Deps struct {
	// Root returns the marketplace folder loaded now.
	Root func() string
	// CLI is the program that runs the Gemini CLI as the agent user.
	CLI string
	// Browser is the browser MCP command, empty for none.
	Browser string
	// Door serves the bot's MCP servers, nil for none.
	Door *mcp.Door
	// Proxy keeps the person's logins in the bot.
	Proxy *proxy.Proxy
	// Installed returns the folders of the other marketplaces' plugins, nil for none.
	Installed func() []string
	// Run runs the CLI (agent.Run).
	Run agent.Runner
}

type service struct {
	deps    Deps
	origins agent.Origins
}

// New returns the Gemini answerer.
func New(deps Deps) answerer.Answerer {
	return &service{deps: deps}
}

// event is one stream-json line of the CLI.
type event struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
	Role      string `json:"role"`
	Content   string `json:"content"`
	ToolName  string `json:"tool_name"`
	Status    string `json:"status"`
	Output    string `json:"output"`
	Error     *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
	Stats map[string]any `json:"stats"`
}

// exitCode is how the CLI's shell tool ends its output when the command failed.
var exitCode = regexp.MustCompile(`(?m)^Exit Code: (-?\d+)`)

// Ask runs one Gemini CLI for the question, as the agent user; every tool runs without asking
// (--approval-mode=yolo), since that user reaches neither the pod's account nor the bot's files.
// The user's login goes to the CLI through its env, never its arguments.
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
	if s.deps.Browser != "" {
		servers["browser"] = map[string]any{"command": s.deps.Browser,
			"args": []string{"--allowed-origins", s.origins.Allowed(command.AllowedSites, work.Root, work.Paths)}}
	}
	if s.deps.Door != nil {
		endpoints, closeDoor := s.deps.Door.Open(work.Requester, work.User)
		defer closeDoor()
		for name, endpoint := range endpoints {
			servers[name] = http(endpoint.URL, endpoint.Token)
		}
	}
	settings, _ := json.Marshal(map[string]any{"mcpServers": servers})
	prompt := command.SystemPrompt
	if question.Context != "" {
		prompt += "\n\n" + question.Context
	}
	skills := append([]string{}, work.Paths...)
	if s.deps.Installed != nil {
		skills = append(skills, s.deps.Installed()...)
	}
	work.Env[session.IAEnv] = session.Gemini
	work.Env[session.InstructionsEnv] = prompt
	work.Env[session.QuestionEnv] = question.Text
	work.Env[session.SkillsEnv] = strings.Join(skills, string(os.PathListSeparator))
	work.Env[session.GeminiSettingsEnv] = string(settings)
	model := command.Model
	if alias, ok := cliModels[model]; ok {
		model = alias
	}
	args := []string{"--model=" + model, "--approval-mode=yolo", "--output-format=stream-json"}
	if question.Session != nil {
		if question.Session.Transcript == nil {
			args = append(args, "--session-id="+question.Session.ID)
		} else {
			args = append(args, "--resume="+question.Session.ID)
		}
	}
	text, id, err := s.run(ctx, command, args, work.Env)
	if err != nil {
		return entity.Answer{}, err
	}
	answer := entity.Answer{Text: text}
	if transcript := work.Outgoing(); transcript != nil {
		if id == "" {
			id = question.Session.ID
		}
		answer.Session = &entity.Session{ID: id, Transcript: transcript, IA: question.Session.IA}
	}
	answer.Images, answer.Files = work.Produced()
	return answer, nil
}

// run runs the CLI and returns the answer, what the model said after its last tool, and the
// session id it reported. Each tool is logged as it starts and ends, with the seconds since the
// start, so a question that runs past the limit still shows where its time went; never the
// parameters nor the output, which may hold the question.
func (s *service) run(ctx context.Context, command entity.Command, args []string, env map[string]string) (string, string, error) {
	model := command.Model
	logger := log.FromContext(ctx)
	started := time.Now()
	var said []string
	var id string
	var last *event
	code, stderr, err := s.deps.Run(ctx, s.deps.CLI, args, env, func(line string) {
		var e event
		if json.Unmarshal([]byte(line), &e) != nil {
			return
		}
		seconds := time.Since(started).Seconds()
		switch {
		case e.Type == "init":
			id = e.SessionID
		case e.Type == "tool_use":
			said = nil
			logger.Infof("tool ia=gemini name=%s seconds=%.1f", e.ToolName, seconds)
		case e.Type == "tool_result":
			kind, exit := "-", "-"
			if e.Error != nil {
				kind = e.Error.Type
			}
			if match := exitCode.FindStringSubmatch(e.Output); match != nil {
				exit = match[1]
			}
			logger.Infof("tool_result ia=gemini status=%s error=%s exit_code=%s output_bytes=%d seconds=%.1f",
				e.Status, kind, exit, len(e.Output), seconds)
		case e.Type == "message" && e.Role == "assistant":
			said = append(said, e.Content)
		case e.Type == "result":
			last = &e
		}
	})
	if err != nil {
		return "", "", err
	}
	if code != 0 {
		reported := ""
		if last != nil && last.Error != nil {
			reported = last.Error.Message
		}
		reason, tail := failure(command.Texts, model, code, stderr, reported)
		logger.Warnf("failure ia=gemini model=%s code=%d stderr=%s", model, code, tail)
		return "", "", errors.NewInternal(nil, reason)
	}
	if last == nil {
		return "", "", errors.NewInternal(nil, "Gemini ended without a result")
	}
	logger.Infof("result ia=gemini model=%s duration_ms=%v tools=%v input_tokens=%v output_tokens=%v",
		model, last.Stats["duration_ms"], last.Stats["tool_calls"], last.Stats["input_tokens"], last.Stats["output_tokens"])
	if last.Status != "success" {
		return "", "", errors.NewInternal(nil, "Gemini ended with an error")
	}
	text := strings.TrimSpace(strings.Join(said, ""))
	if text == "" {
		return "", "", errors.NewInternal(nil, "Gemini answered nothing")
	}
	return text, id, nil
}

func http(url, token string) map[string]any {
	return map[string]any{"httpUrl": url, "headers": map[string]string{"Authorization": "Bearer " + token}}
}
