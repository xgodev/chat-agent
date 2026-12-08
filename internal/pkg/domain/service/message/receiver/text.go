package receiver

import (
	"regexp"
	"time"
)

// NewCommand closes the direct message subject.
const NewCommand = "new"

// SyncCommand refreshes the marketplace now.
const SyncCommand = "sync"

// DirectSubject is the subject of a direct message outside a thread.
const DirectSubject = "direct"

// DirectIdle closes a direct message subject after this long without a saved answer.
const DirectIdle = 30 * time.Minute

// The texts of the question to the agent (the person never reads them).
const (
	// OnlyFiles is the question of a message with files and no text.
	OnlyFiles = "Read the attached files and say, briefly, what they hold."
	// FilesList introduces the attached files in the question.
	FilesList = "\n\nFiles attached to the message (read them with Read; paths relative to the" +
		" current folder): "
)

// useIA is "Use Claude" written in the private chat, the label of the login button: it works as
// /ia claude.
var useIA = regexp.MustCompile(`(?i)^use\s+(\w+)$`)

// loginCodes is what each login page shows: Claude <code>#<state>, Google an authorization code
// starting with 4/.
var loginCodes = []struct {
	ia      string
	pattern *regexp.Regexp
}{
	{"claude", regexp.MustCompile(`^[\w.~-]+#[\w.~-]+$`)},
	{"gemini", regexp.MustCompile(`^4/[\w.~-]+$`)},
}
