package agent

// Options say which program runs the AI CLIs as the agent user.
// @Config
type Options struct {
	Program string `default:"" desc:"the agent session program that runs the AI CLIs; empty echoes the question (local mode)"`
}
