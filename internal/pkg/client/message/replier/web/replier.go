// Package web posts the bot's messages into the web channel's conversations: each message is
// stored and pushed to the open pages of the conversation's owner.
//
// A space is web/<conversation>; a message name is web/<conversation>/<message id>.
package web

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	repository "github.com/xgodev/chat-agent/internal/pkg/domain/repository/web"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/message/replier"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/web/hub"
)

// Prefix starts every web space and message name.
const Prefix = "web/"

// Space returns the space of conversation.
func Space(conversation string) string {
	return Prefix + conversation
}

// Name returns the message name of message in conversation.
func Name(conversation, message string) string {
	return Prefix + conversation + "/" + message
}

// Parse returns the conversation and message of name, false when name is not a web message.
func Parse(name string) (conversation, message string, ok bool) {
	rest, found := strings.CutPrefix(name, Prefix)
	if !found {
		return "", "", false
	}
	conversation, message, ok = strings.Cut(rest, "/")
	return conversation, message, ok && conversation != "" && message != ""
}

// Service is the web replier.
type Service struct {
	store repository.Repository
	hub   *hub.Hub
	now   func() time.Time
	newID func() string
}

// New provides the web replier.
// @Provide(index=0)
func New(store repository.Repository, events *hub.Hub) replier.Replier {
	return &Service{store: store, hub: events, now: time.Now, newID: uuid.NewString}
}

// Post adds an agent message to the conversation of space and pushes it to its owner; thread
// is the conversation too and is not read.
func (s *Service) Post(ctx context.Context, space, _, text string, buttons []entity.Button) (string, error) {
	conversation, found := strings.CutPrefix(space, Prefix)
	if !found || conversation == "" {
		return "", errors.NotValidf("%q is not a web conversation", space)
	}
	owner, err := s.store.Owner(ctx, conversation)
	if err != nil {
		return "", err
	}
	message := entity.WebMessage{ID: s.newID(), Conversation: conversation, Author: entity.AgentAuthor, Text: text,
		Buttons: Links(buttons), Created: s.now().UTC()}
	if err := s.store.Add(ctx, message); err != nil {
		return "", err
	}
	s.hub.Publish(owner, entity.WebEvent{Kind: entity.MessageEvent, Message: &message})
	return Name(conversation, message.ID), nil
}

// Update replaces the content of message, which is no longer pending, and pushes it.
func (s *Service) Update(ctx context.Context, message string, update entity.Update) error {
	conversation, id, ok := Parse(message)
	if !ok {
		return errors.NotValidf("%q is not a web message", message)
	}
	owner, err := s.store.Owner(ctx, conversation)
	if err != nil {
		return err
	}
	files := make([]entity.Link, len(update.Files))
	for i, file := range update.Files {
		files[i] = entity.Link{Label: file.Name, URL: file.Link}
	}
	stored, err := s.store.Replace(ctx, entity.WebMessage{ID: id, Conversation: conversation, Text: update.Text,
		Images: update.Images, Files: files, Buttons: Links(update.Buttons)})
	if err != nil {
		return err
	}
	s.hub.Publish(owner, entity.WebEvent{Kind: entity.MessageEvent, Message: &stored})
	return nil
}

// Links turns buttons into links.
func Links(buttons []entity.Button) []entity.Link {
	links := make([]entity.Link, len(buttons))
	for i, button := range buttons {
		links[i] = entity.Link{Label: button.Label, URL: button.Link}
	}
	return links
}
