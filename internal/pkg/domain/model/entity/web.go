package entity

import "time"

// Authors of a web message.
const (
	// UserAuthor marks a message the person wrote.
	UserAuthor = "user"
	// AgentAuthor marks a message of the bot.
	AgentAuthor = "agent"
)

// Event kinds pushed to a person's open pages.
const (
	// MessageEvent carries a message added or changed.
	MessageEvent = "message"
	// ConversationEvent carries a conversation created or changed.
	ConversationEvent = "conversation"
)

// Link is a labelled link under a web message: a file of the answer or a login button.
type Link struct {
	// Label is the text shown.
	Label string `json:"label"`
	// URL is where it goes.
	URL string `json:"url"`
}

// WebMessage is one message of a web conversation.
type WebMessage struct {
	// ID is the message id, unique in its conversation.
	ID string `json:"id"`
	// Conversation is the id of the conversation it belongs to.
	Conversation string `json:"conversation"`
	// Author is UserAuthor or AgentAuthor.
	Author string `json:"author"`
	// Text is the message text (markdown).
	Text string `json:"text"`
	// Images are HTTPS links of images shown with the text.
	Images []string `json:"images,omitempty"`
	// Files are the answer's files.
	Files []Link `json:"files,omitempty"`
	// Buttons are the other links under the text.
	Buttons []Link `json:"buttons,omitempty"`
	// Created is when the message was first written.
	Created time.Time `json:"created"`
	// Pending is true while the bot is still working on the message.
	Pending bool `json:"pending,omitempty"`
}

// WebConversation is a conversation of the web channel: a subject the person opened.
type WebConversation struct {
	// ID is the conversation id.
	ID string `json:"id"`
	// Title is the name shown in the list.
	Title string `json:"title"`
	// Updated is when its last message was written.
	Updated time.Time `json:"updated"`
}

// WebEvent is a change pushed to a person's open pages.
type WebEvent struct {
	// Kind is MessageEvent or ConversationEvent.
	Kind string `json:"type"`
	// Message is the message added or changed, with MessageEvent.
	Message *WebMessage `json:"message,omitempty"`
	// Conversation is the conversation created or changed, with ConversationEvent.
	Conversation *WebConversation `json:"conversation,omitempty"`
}

// Upload is a file a person attached in the web channel, before it is sent with a message.
type Upload struct {
	// ID is the upload id, the attachment's resource.
	ID string `json:"id"`
	// Owner is the email of who uploaded it.
	Owner string `json:"-"`
	// Name is the file name.
	Name string `json:"name"`
	// ContentType is the file's MIME type.
	ContentType string `json:"content_type"`
}
