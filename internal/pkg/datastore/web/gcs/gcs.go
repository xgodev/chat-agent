// Package gcs keeps the web conversations and uploads in the Cloud Storage bucket of the
// conversations, under <tenant>/web/:
//
//	conversations/<id>.json       the owner, the conversation and its messages
//	users/<sha256(email)>/conversations.json  the person's list
//	uploads/<id>                  an uploaded file, its owner and name in its metadata
//
// One process writes each object at a time (a lock around every read-modify-write).
package gcs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/web"
)

// Metadata headers of an upload.
const (
	// OwnerHeader holds the email of who uploaded the file.
	OwnerHeader = "x-goog-meta-owner"
	// NameHeader holds the file name, query-escaped.
	NameHeader = "x-goog-meta-name"
)

// document is a conversation object.
type document struct {
	Owner        string                 `json:"owner"`
	Conversation entity.WebConversation `json:"conversation"`
	Messages     []entity.WebMessage    `json:"messages"`
}

type store struct {
	mu   sync.Mutex
	api  google.API
	base string
}

// New provides the store in o.Bucket for the tenant of command.
// @Provide(index=0)
func New(o *google.Options, command *entity.Command) (web.Repository, error) {
	client, err := google.Client(context.Background(), "", google.CloudPlatform)
	if err != nil {
		return nil, err
	}
	return &store{api: google.API{Client: client, Timeout: o.Timeout}, base: google.Storage + "/" + o.Bucket + "/" + command.Name + "/web"}, nil
}

// Conversations returns the list of user, the most recently updated first.
func (s *store) Conversations(ctx context.Context, user string) ([]entity.WebConversation, error) {
	list, err := s.index(ctx, user)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Updated.After(list[j].Updated) })
	return list, nil
}

// Create writes the conversation's object and adds it to the list of user.
func (s *store) Create(ctx context.Context, user string, conversation entity.WebConversation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc := document{Owner: strings.ToLower(user), Conversation: conversation, Messages: []entity.WebMessage{}}
	if err := s.put(ctx, s.conversation(conversation.ID), doc); err != nil {
		return err
	}
	return s.list(ctx, doc.Owner, conversation, false)
}

// Owner returns the owner written in the conversation's object.
func (s *store) Owner(ctx context.Context, id string) (string, error) {
	doc, err := s.read(ctx, id)
	if err != nil {
		return "", err
	}
	return doc.Owner, nil
}

// Messages returns the messages of the conversation's object.
func (s *store) Messages(ctx context.Context, id string) ([]entity.WebMessage, error) {
	doc, err := s.read(ctx, id)
	if err != nil {
		return nil, err
	}
	return doc.Messages, nil
}

// Add appends message to its conversation's object and moves it up the owner's list.
func (s *store) Add(ctx context.Context, message entity.WebMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := s.read(ctx, message.Conversation)
	if err != nil {
		return err
	}
	doc.Messages = append(doc.Messages, message)
	doc.Conversation.Updated = message.Created
	if err := s.put(ctx, s.conversation(message.Conversation), doc); err != nil {
		return err
	}
	return s.list(ctx, doc.Owner, doc.Conversation, false)
}

// Replace rewrites one message of the conversation's object.
func (s *store) Replace(ctx context.Context, message entity.WebMessage) (entity.WebMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := s.read(ctx, message.Conversation)
	if err != nil {
		return entity.WebMessage{}, err
	}
	for i, old := range doc.Messages {
		if old.ID == message.ID {
			message.Author, message.Created = old.Author, old.Created
			doc.Messages[i] = message
			return message, s.put(ctx, s.conversation(message.Conversation), doc)
		}
	}
	return entity.WebMessage{}, errors.NotFoundf("message %s", message.ID)
}

// Delete removes the conversation's object and takes it off the owner's list; one already
// gone is fine.
func (s *store) Delete(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := s.read(ctx, id)
	if errors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := s.do(ctx, http.MethodDelete, s.conversation(id), nil, nil); err != nil {
		return err
	}
	return s.list(ctx, doc.Owner, doc.Conversation, true)
}

// PutUpload writes content with its owner, name and type.
func (s *store) PutUpload(ctx context.Context, upload entity.Upload, content []byte) error {
	_, err := s.do(ctx, http.MethodPut, s.upload(upload.ID), content, map[string]string{
		"Content-Type": upload.ContentType, OwnerHeader: strings.ToLower(upload.Owner), NameHeader: url.QueryEscape(upload.Name)})
	return err
}

// Upload reads an upload and its metadata.
func (s *store) Upload(ctx context.Context, id string) (entity.Upload, []byte, error) {
	response, err := s.do(ctx, http.MethodGet, s.upload(id), nil, nil)
	if err != nil {
		return entity.Upload{}, nil, err
	}
	if response.Status == http.StatusNotFound {
		return entity.Upload{}, nil, errors.NotFoundf("upload %s", id)
	}
	name, err := url.QueryUnescape(response.Header.Get(NameHeader))
	if err != nil {
		return entity.Upload{}, nil, errors.NewServiceUnavailable(err, "GCS: upload with a bad name")
	}
	return entity.Upload{ID: id, Owner: response.Header.Get(OwnerHeader), Name: name,
		ContentType: response.Header.Get("Content-Type")}, response.Body, nil
}

// list puts conversation in (or, with remove, takes it off) the list of owner.
func (s *store) list(ctx context.Context, owner string, conversation entity.WebConversation, remove bool) error {
	list, err := s.index(ctx, owner)
	if err != nil {
		return err
	}
	kept := []entity.WebConversation{}
	for _, item := range list {
		if item.ID != conversation.ID {
			kept = append(kept, item)
		}
	}
	if !remove {
		kept = append(kept, conversation)
	}
	return s.put(ctx, s.users(owner), kept)
}

func (s *store) index(ctx context.Context, user string) ([]entity.WebConversation, error) {
	list := []entity.WebConversation{}
	found, err := s.get(ctx, s.users(user), &list)
	if err != nil || !found {
		return []entity.WebConversation{}, err
	}
	return list, nil
}

func (s *store) read(ctx context.Context, id string) (document, error) {
	var doc document
	found, err := s.get(ctx, s.conversation(id), &doc)
	if err == nil && !found {
		err = errors.NotFoundf("conversation %s", id)
	}
	return doc, err
}

func (s *store) get(ctx context.Context, address string, v any) (bool, error) {
	response, err := s.do(ctx, http.MethodGet, address, nil, nil)
	if err != nil || response.Status == http.StatusNotFound {
		return false, err
	}
	if err := json.Unmarshal(response.Body, v); err != nil {
		return false, errors.NewServiceUnavailable(err, "GCS: object is not JSON")
	}
	return true, nil
}

func (s *store) put(ctx context.Context, address string, v any) error {
	body, _ := json.Marshal(v) // intentional: documents of plain fields always marshal
	_, err := s.do(ctx, http.MethodPut, address, body, map[string]string{"Content-Type": "application/json"})
	return err
}

func (s *store) conversation(id string) string {
	return s.base + "/conversations/" + google.Quote(id) + ".json"
}

func (s *store) users(user string) string {
	return google.UserFolder(s.base+"/users", user) + "/conversations.json"
}

func (s *store) upload(id string) string {
	return s.base + "/uploads/" + google.Quote(id)
}

// do calls the object; a ServiceUnavailable error when GCS fails (a missing object is not).
func (s *store) do(ctx context.Context, method, address string, body []byte, header map[string]string) (google.Response, error) {
	response, err := s.api.Do(ctx, method, address, body, header)
	if err != nil {
		return response, errors.NewServiceUnavailable(err, "GCS unreachable")
	}
	if response.Status >= http.StatusBadRequest && response.Status != http.StatusNotFound {
		return response, errors.ServiceUnavailablef("GCS: HTTP %d", response.Status)
	}
	return response, nil
}
