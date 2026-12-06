package entity

import (
	"context"
	"time"
)

// DirectMessage is the space type of a 1:1 conversation with the bot.
const DirectMessage = "DIRECT_MESSAGE"

// Attachment is a file attached to the message.
//
// Resource is the media resource of an uploaded file (Chat API media.download); DriveFile the
// id of a Google Drive file, which the bot cannot read.
type Attachment struct {
	// Name is the file name the user sent.
	Name string
	// ContentType is the file's MIME type.
	ContentType string
	// Resource is the media resource of an uploaded file, empty for a Drive file.
	Resource string
	// DriveFile is the id of a Google Drive file, empty for an upload.
	DriveFile string
}

// ChatRequest is a user message: where to reply, which slash command (without /), and the
// question.
//
// User is the sender's email; Direct is true in a 1:1 conversation with the bot. Thread is where
// the answer goes; empty in a 1:1 conversation outside a thread, so the answer is a message of
// its own instead of a reply hidden in a thread.
type ChatRequest struct {
	// Space is the Chat space.
	Space string
	// Thread is the thread the answer goes to, empty for a message of its own.
	Thread string
	// Command is the slash command without /, empty for free text.
	Command string
	// Question is the text after the command.
	Question string
	// User is the sender's email.
	User string
	// Direct is true in a 1:1 conversation with the bot.
	Direct bool
	// Attachments are the files attached to the message.
	Attachments []Attachment
}

// Button is a button under a message that opens Link.
type Button struct {
	// Label is the button text.
	Label string
	// Link is the URL the button opens.
	Link string
}

// Followup is the slow work of a reply: it turns the posted message into the answer.
type Followup func(ctx context.Context, message string) error

// Reply is the immediate reply to Chat, plus the slow work that answers later.
//
// With a Followup, the door posts Text as a message and hands its name to the followup, which
// replaces that same message with the answer.
type Reply struct {
	// Text is the immediate reply.
	Text string
	// Followup answers later, nil when the reply is all.
	Followup Followup
	// Buttons are shown under Text (the AI logins).
	Buttons []Button
}

// FilesFolder is the folder, inside the agent's working folder, where the attached files land.
const FilesFolder = "attachments"

// RequesterEnv is the env var with the asking user's email; the agent adapter takes it out
// before the CLI.
const RequesterEnv = "CHAT_AGENT_REQUESTER"

// Session is the agent session of one subject: its id, the CLI transcript (JSONL) so far (nil
// before its first answer) and the AI it runs on, since one AI cannot resume another's
// transcript.
type Session struct {
	// ID is the session id.
	ID string
	// Transcript is the CLI transcript so far, nil before the first answer.
	Transcript []byte
	// IA is the AI the session runs on.
	IA string
}

// Answer is the answer text and, when the question ran in a session, that session with the
// transcript that now includes this question. Images are the PNGs the agent drew; Files the
// other files it made.
type Answer struct {
	// Text is the answer.
	Text string
	// Session is the session after the question, nil when none ran.
	Session *Session
	// Images are the PNGs the agent drew for the answer.
	Images [][]byte
	// Files are the other files the agent made.
	Files []File
}

// File is a named file: an attachment of the question or a file of the answer.
type File struct {
	// Name is the file name.
	Name string
	// Content is the file's bytes.
	Content []byte
}

// Saved is a subject's session as stored, with when it was last saved.
type Saved struct {
	// Session is the stored session.
	Session Session
	// Updated is when it was last saved.
	Updated time.Time
}

// FileLink is a file of the answer published at Link.
type FileLink struct {
	// Name is the file name.
	Name string
	// Link is where Chat reaches it.
	Link string
}

// Question is what the agent answers: the command it runs with, the question, the asking user's
// own credentials as env vars, the context that goes after the system prompt (which credentials
// the user has and how to teach the missing ones), the attached files (found in attachments/ of
// the agent's folder) and the session it continues (nil: nothing is kept).
type Question struct {
	// Command is the command the agent runs with.
	Command Command
	// Text is the question.
	Text string
	// Env are the user's credentials as env vars.
	Env map[string]string
	// Context goes after the command's system prompt.
	Context string
	// Files are the attached files.
	Files []File
	// Session is the session the question continues, nil when nothing is kept.
	Session *Session
}

// Update is the new content of a posted message: its text, image links (HTTPS), a button per
// file and the other buttons.
type Update struct {
	// Text is the message text.
	Text string
	// Images are HTTPS links of images shown with the text.
	Images []string
	// Files are the answer's files, one button each.
	Files []FileLink
	// Buttons are the other buttons under the text.
	Buttons []Button
}
