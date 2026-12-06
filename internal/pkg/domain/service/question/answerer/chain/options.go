package chain

import "time"

// Options are the knobs of the questions.
// @Config
type Options struct {
	MaxConcurrent   int           `default:"4" desc:"questions answered at the same time; the others wait in line"`
	QuestionTimeout time.Duration `default:"2m" desc:"how long one question may run"`
	Browser         string        `default:"" desc:"the browser MCP command; empty for none"`
}
