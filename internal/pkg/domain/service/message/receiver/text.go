package receiver

import (
	"fmt"
	"regexp"
	"time"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

// NewCommand closes the direct message subject.
const NewCommand = "new"

// SyncCommand refreshes the marketplace now.
const SyncCommand = "sync"

// DirectSubject is the subject of a direct message outside a thread.
const DirectSubject = "direct"

// DirectIdle closes a direct message subject after this long without a saved answer.
const DirectIdle = 30 * time.Minute

// The texts the user reads.
var (
	// NoSync answers /sync when the marketplace is fixed.
	NoSync = "I do not refresh the marketplace here: it is fixed in this install."
	// Usage tells how to use the bot.
	Usage = fmt.Sprintf("Send me your question in plain text (in a space, mention me with @)."+
		" /%s explains how to add your tokens; /%s switches the AI (claude or gemini); /%s switches"+
		" the model. I remember the subject: in a space, while it is the same thread; in private,"+
		" until 30 min without a message or until you send /%s.",
		entity.TokenCommand, entity.IACommand, entity.ModelCommand, NewCommand)
	// NoCommands answers an unknown command.
	NoCommands = fmt.Sprintf("I have no other commands, only /%s, /%s, /%s, /%s and /%s. %s",
		entity.TokenCommand, entity.IACommand, entity.ModelCommand, NewCommand, SyncCommand, Usage)
	// Closed answers /new.
	Closed = "Subject closed: the next question starts from scratch."
	// ThreadSubject answers /new in a thread.
	ThreadSubject = "Here the subject is the thread: to start from scratch, ask outside of it."
	// OwnAccount says whose account answers.
	OwnAccount = "I answer with your own account, never with a shared one."
	// PrivateOnly asks to set up tokens in private.
	PrivateOnly = "I only set up tokens in private, never in a space with other people: message" +
		" me directly and I will show you the steps there."
	// NotPasted answers a pasted oauth token (%s: the kind).
	NotPasted = "%s is not pasted: authorize it through the link."
	// NoOAuth answers an oauth kind without an authorizer (%s: the kind).
	NoOAuth = "I cannot connect %s in this install."
	// Leaked answers a token pasted in a space.
	Leaked = "The token you sent is visible in the space: revoke it and make a new one."
	// OnlyFiles is the question of a message with files and no text.
	OnlyFiles = "Read the attached files and say, briefly, what they hold."
	// FilesList introduces the attached files in the question.
	FilesList = "\n\nFiles attached to the message (read them with Read; paths relative to the" +
		" current folder): "
	// DriveUnsupported names the Drive files the bot did not read (%s: the names).
	DriveUnsupported = "I did not read %s: I cannot open Google Drive files yet. Upload the file" +
		" to the conversation instead."
	// NoMedia is why an attachment is not downloaded without a downloader.
	NoMedia = "this mode does not download attachments"
	// FileFailed names a file of the answer that did not go out (%s: the name).
	FileFailed = "I could not deliver the file %s."
	// PasteCode closes the login buttons.
	PasteCode = "Click the button, sign in and authorize. The page shows a code: copy it and" +
		" paste it here, in a private message to me."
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
