// Package model reads the chat interaction event into what the bot needs to answer, and writes
// the synchronous reply.
package model

import (
	"strings"

	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

// Event is the chat interaction event, only the fields the bot reads.
type Event struct {
	// Type is the event type; only MESSAGE is answered.
	Type string `json:"type"`
	// Message is the user message.
	Message *Message `json:"message"`
	// Space is where the message was sent.
	Space *Space `json:"space"`
	// User is the sender.
	User *User `json:"user"`
}

// Message is the user message of an event.
type Message struct {
	// Thread is the thread of the message.
	Thread *Thread `json:"thread"`
	// ThreadReply is true when the message is a reply in a thread.
	ThreadReply bool `json:"threadReply"`
	// ArgumentText is the text without the bot mention.
	ArgumentText string `json:"argumentText"`
	// Annotations mark a slash command picked from the menu.
	Annotations []Annotation `json:"annotations"`
	// Attachments are the files of the message.
	Attachments []Attachment `json:"attachment"`
}

// Thread is a chat thread.
type Thread struct {
	// Name is the thread resource name.
	Name string `json:"name"`
}

// Space is a chat space.
type Space struct {
	// Name is the space resource name.
	Name string `json:"name"`
	// SpaceType tells a direct message from a group.
	SpaceType string `json:"spaceType"`
}

// User is a chat user.
type User struct {
	// Email is the user's email.
	Email string `json:"email"`
}

// Annotation marks part of a message.
type Annotation struct {
	// Type is the annotation type; SLASH_COMMAND marks a command.
	Type string `json:"type"`
	// SlashCommand is the command of a SLASH_COMMAND annotation.
	SlashCommand *SlashCommand `json:"slashCommand"`
}

// SlashCommand is the command picked from the menu.
type SlashCommand struct {
	// CommandName is the command, with its slash.
	CommandName string `json:"commandName"`
}

// Attachment is a file attached to a message.
type Attachment struct {
	// ContentName is the file name.
	ContentName string `json:"contentName"`
	// ContentType is the MIME type.
	ContentType string `json:"contentType"`
	// AttachmentDataRef is set on an uploaded file.
	AttachmentDataRef *struct {
		// ResourceName is the media resource of the file.
		ResourceName string `json:"resourceName"`
	} `json:"attachmentDataRef"`
	// DriveDataRef is set on a Google Drive file.
	DriveDataRef *struct {
		// DriveFileID is the Drive file id.
		DriveFileID string `json:"driveFileId"`
	} `json:"driveDataRef"`
}

// Request returns the request of a MESSAGE event and true, false for any other event type; a
// BadRequest error (errors.IsBadRequest) when a MESSAGE event lacks the space, thread or
// sender.
func (e Event) Request() (entity.ChatRequest, bool, error) {
	if e.Type != "MESSAGE" {
		return entity.ChatRequest{}, false, nil
	}
	message := Message{}
	if e.Message != nil {
		message = *e.Message
	}
	space, thread, user := Space{}, Thread{}, User{}
	if e.Space != nil {
		space = *e.Space
	}
	if message.Thread != nil {
		thread = *message.Thread
	}
	if e.User != nil {
		user = *e.User
	}
	if space.Name == "" || thread.Name == "" || user.Email == "" {
		return entity.ChatRequest{}, false, errors.NewBadRequest(nil,
			"MESSAGE event without space.name, message.thread.name or user.email")
	}
	direct := space.SpaceType == entity.DirectMessage
	request := entity.ChatRequest{Space: space.Name, User: user.Email, Direct: direct}
	if message.ThreadReply || !direct {
		request.Thread = thread.Name
	}
	request.Command, request.Question = commandAndQuestion(message)
	for _, item := range message.Attachments {
		attachment := entity.Attachment{Name: item.ContentName, ContentType: item.ContentType}
		if item.AttachmentDataRef != nil {
			attachment.Resource = item.AttachmentDataRef.ResourceName
		}
		if item.DriveDataRef != nil {
			attachment.DriveFile = item.DriveDataRef.DriveFileID
		}
		request.Attachments = append(request.Attachments, attachment)
	}
	return request, true, nil
}

// commandAndQuestion returns the slash command and the text after it. The chat marks a command
// picked from its menu with a SLASH_COMMAND annotation; one typed or pasted as plain text
// (/token claude ...) comes without it, so a text starting with / counts as a command too.
func commandAndQuestion(message Message) (string, string) {
	text := strings.TrimSpace(message.ArgumentText)
	for _, annotation := range message.Annotations {
		if annotation.Type == "SLASH_COMMAND" && annotation.SlashCommand != nil {
			return strings.TrimLeft(annotation.SlashCommand.CommandName, "/"), text
		}
	}
	if !strings.HasPrefix(text, "/") {
		return "", text
	}
	fields := strings.Fields(text[1:])
	if len(fields) == 0 {
		return "", ""
	}
	rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text[1:]), fields[0]))
	return fields[0], rest
}
