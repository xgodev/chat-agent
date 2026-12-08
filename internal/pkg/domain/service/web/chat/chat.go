// Package chat is the chat API of the web channel: every operation a page, a company system
// or, one day, a gRPC client does, with plain requests and responses and no transport type.
//
// Each web conversation is a subject of the bot: a message goes to the same receiver the
// Google Chat door uses, as a direct message whose thread is the conversation, so tokens and
// history are keyed by the same email in every channel. The answer comes back through the web
// replier, which stores it and pushes it to the person's open pages.
package chat

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/boost/wrapper/log"

	webreplier "github.com/xgodev/chat-agent/internal/pkg/client/message/replier/web"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/web"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/message"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/web/hub"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/webhook/sender"
)

// TitleLength is how many characters of its first message name a new conversation.
const TitleLength = 60

// DefaultTitle names a conversation created without a title or a first message.
const DefaultTitle = "New conversation"

// Service is the chat API.
type Service struct {
	receiver message.Receiver
	store    web.Repository
	hub      *hub.Hub
	dms      sender.Sender
	now      func() time.Time
	newID    func() string
	// background runs the followups; tests swap it to wait for them.
	background func(func())
}

// New provides the chat API.
// @Provide(index=0)
func New(receiver message.Receiver, store web.Repository, events *hub.Hub, dms sender.Sender) *Service {
	return &Service{receiver: receiver, store: store, hub: events, dms: dms, now: time.Now, newID: uuid.NewString,
		background: func(run func()) { go run() }}
}

// List returns the conversations of user, the most recently updated first.
func (s *Service) List(ctx context.Context, user string) ([]entity.WebConversation, error) {
	return s.store.Conversations(ctx, user)
}

// Create starts an empty conversation of user named title (DefaultTitle when blank).
func (s *Service) Create(ctx context.Context, user, title string) (entity.WebConversation, error) {
	conversation := entity.WebConversation{ID: s.newID(), Title: Title(title), Updated: s.now().UTC()}
	if err := s.store.Create(ctx, user, conversation); err != nil {
		return entity.WebConversation{}, err
	}
	s.hub.Publish(user, entity.WebEvent{Kind: entity.ConversationEvent, Conversation: &conversation})
	return conversation, nil
}

// History returns the messages of conversation; a NotFound error when user does not own it.
func (s *Service) History(ctx context.Context, user, conversation string) ([]entity.WebMessage, error) {
	if err := s.own(ctx, user, conversation); err != nil {
		return nil, err
	}
	return s.store.Messages(ctx, conversation)
}

// Delete forgets conversation; a NotFound error when user does not own it.
func (s *Service) Delete(ctx context.Context, user, conversation string) error {
	if err := s.own(ctx, user, conversation); err != nil {
		return err
	}
	return s.store.Delete(ctx, conversation)
}

// Upload keeps a file of user to be sent with a message.
func (s *Service) Upload(ctx context.Context, user, name, contentType string, content []byte) (entity.Upload, error) {
	upload := entity.Upload{ID: s.newID(), Owner: strings.ToLower(user), Name: name, ContentType: contentType}
	if err := s.store.PutUpload(ctx, upload, content); err != nil {
		return entity.Upload{}, err
	}
	return upload, nil
}

// Events returns the changes of user's conversations and the function that stops them.
func (s *Service) Events(user string) (<-chan entity.WebEvent, func()) {
	return s.hub.Subscribe(user)
}

// Send writes text with the uploads of user into conversation (a new one titled by text when
// empty) and hands it to the bot. The reply comes as an agent message: the final one, or a
// pending one the followup turns into the answer. It returns the person's message; a NotFound
// error when user owns neither the conversation nor every upload, NotValid when there is
// nothing to send.
func (s *Service) Send(ctx context.Context, user, conversation, text string, uploads []string) (entity.WebMessage, error) {
	text = strings.TrimSpace(text)
	if text == "" && len(uploads) == 0 {
		return entity.WebMessage{}, errors.NotValidf("a message needs text or a file")
	}
	attachments, err := s.attachments(ctx, user, uploads)
	if err != nil {
		return entity.WebMessage{}, err
	}
	if conversation == "" {
		created, err := s.Create(ctx, user, text)
		if err != nil {
			return entity.WebMessage{}, err
		}
		conversation = created.ID
	} else if err := s.own(ctx, user, conversation); err != nil {
		return entity.WebMessage{}, err
	}
	sent := entity.WebMessage{ID: s.newID(), Conversation: conversation, Author: entity.UserAuthor, Text: text, Created: s.now().UTC()}
	for _, attachment := range attachments {
		sent.Files = append(sent.Files, entity.Link{Label: attachment.Name})
	}
	if err := s.add(ctx, user, sent); err != nil {
		return entity.WebMessage{}, err
	}
	space := webreplier.Space(conversation)
	s.dms.RememberDM(ctx, user, space)
	command, question := CommandAndQuestion(text)
	reply := s.receiver.Receive(ctx, entity.ChatRequest{Space: space, Thread: conversation, Command: command,
		Question: question, User: strings.ToLower(user), Direct: true, Attachments: attachments})
	answer := entity.WebMessage{ID: s.newID(), Conversation: conversation, Author: entity.AgentAuthor, Text: reply.Text,
		Buttons: webreplier.Links(reply.Buttons), Created: s.now().UTC(), Pending: reply.Followup != nil}
	if err := s.add(ctx, user, answer); err != nil {
		return entity.WebMessage{}, err
	}
	if reply.Followup != nil {
		name := webreplier.Name(conversation, answer.ID)
		later := context.WithoutCancel(ctx)
		s.background(func() {
			if err := reply.Followup(later, name); err != nil {
				log.FromContext(later).WithError(err).Errorf("followup failed message=%s", name)
			}
		})
	}
	return sent, nil
}

// add stores message and pushes it to user.
func (s *Service) add(ctx context.Context, user string, message entity.WebMessage) error {
	if err := s.store.Add(ctx, message); err != nil {
		return err
	}
	s.hub.Publish(user, entity.WebEvent{Kind: entity.MessageEvent, Message: &message})
	return nil
}

// attachments returns the uploads as attachments, each of them user's.
func (s *Service) attachments(ctx context.Context, user string, uploads []string) ([]entity.Attachment, error) {
	attachments := make([]entity.Attachment, 0, len(uploads))
	for _, id := range uploads {
		upload, _, err := s.store.Upload(ctx, id)
		if err != nil {
			return nil, err
		}
		if !strings.EqualFold(upload.Owner, user) {
			return nil, errors.NotFoundf("upload %s", id)
		}
		attachments = append(attachments, entity.Attachment{Name: upload.Name, ContentType: upload.ContentType, Resource: id})
	}
	return attachments, nil
}

// own returns a NotFound error unless user owns conversation, the same whether it is someone
// else's or does not exist, so ids reveal nothing.
func (s *Service) own(ctx context.Context, user, conversation string) error {
	owner, err := s.store.Owner(ctx, conversation)
	if err != nil {
		return err
	}
	if !strings.EqualFold(owner, user) {
		return errors.NotFoundf("conversation %s", conversation)
	}
	return nil
}

// Title returns the title of a conversation from text: its first TitleLength characters on one
// line, DefaultTitle when blank.
func Title(text string) string {
	title := strings.Join(strings.Fields(text), " ")
	if title == "" {
		return DefaultTitle
	}
	if utf8.RuneCountInString(title) > TitleLength {
		title = string([]rune(title)[:TitleLength])
	}
	return title
}

// CommandAndQuestion returns the slash command of text (without /) and the text after it, as
// the chat door reads a typed command; no command for text not starting with /.
func CommandAndQuestion(text string) (string, string) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return "", text
	}
	fields := strings.Fields(text[1:])
	if len(fields) == 0 {
		return "", ""
	}
	return fields[0], strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text[1:]), fields[0]))
}
