package gemini

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

// tailLines is how many stderr lines the log keeps: enough for a Node stack's head.
const tailLines = 20

// modelNotFound is what the Gemini CLI writes when the project does not serve the model.
const modelNotFound = "ModelNotFoundError"

// dumpStart is the first line of a Python faulthandler dump: nothing from there on is a reason.
var dumpStart = regexp.MustCompile(`^(Fatal Python error:|(Current thread|Thread) 0x[0-9a-f]+ \(most recent call first\):)`)

// noise are Node stack lines and the error object's fields around them.
var noise = regexp.MustCompile(`^\s*(at |\{|\}|code: )|.*\{$`)

// failure returns, in texts, the reason the chat shows for a failed run and the stderr tail for the log.
//
// The wrapper's stderr ends with whatever came last: a Node stack or a faulthandler dump, never
// a reason a person can act on. The reply comes from the CLI's own result error or a known
// failure; the stderr tail goes only to the log. model is the alias the user chose with /model;
// reported is the error message of the CLI's result event, if it sent one.
func failure(texts entity.Texts, model string, code int, stderr, reported string) (string, string) {
	var lines []string
	for _, line := range strings.Split(stderr, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	tail := strings.Join(lines[max(0, len(lines)-tailLines):], " | ")
	switch {
	case strings.Contains(stderr, modelNotFound):
		return texts.Say(entity.MsgGeminiNoModel, "model", model), tail
	case reported != "":
		return "Gemini failed: " + reported, tail
	}
	if reason := lastReason(lines); reason != "" {
		return reason, tail
	}
	return fmt.Sprintf("Gemini exited with error %d", code), tail
}

// lastReason returns the last stderr line before any faulthandler dump that is not stack noise.
func lastReason(lines []string) string {
	reason := ""
	for _, line := range lines {
		if dumpStart.MatchString(line) {
			break
		}
		if !noise.MatchString(line) {
			reason = line
		}
	}
	return reason
}
