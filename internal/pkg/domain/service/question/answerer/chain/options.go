package chain

import "time"

// Options are the knobs of the questions.
// @Config
type Options struct {
	MaxConcurrent   int           `default:"4" desc:"questions answered at the same time; the others wait in line"`
	QuestionTimeout time.Duration `default:"2m" desc:"how long one question may run"`
	Agent           string        `default:"" desc:"the agent session program that runs the AI CLIs; empty echoes the question (local mode)"`
	Browser         string        `default:"" desc:"the browser MCP command; empty for none"`
	Marketplace     string        `default:"" desc:"the folder of the tenant's skill marketplace"`
}
