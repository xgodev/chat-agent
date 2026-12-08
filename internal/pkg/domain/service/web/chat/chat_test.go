package chat

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/datastore/web/memory"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/web"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/web/hub"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/webhook/sender"
)

var now = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

// receiver records the requests and answers reply.
type receiver struct {
	reply    entity.Reply
	requests []entity.ChatRequest
}

func (r *receiver) Receive(_ context.Context, request entity.ChatRequest) entity.Reply {
	r.requests = append(r.requests, request)
	return r.reply
}

// dms records the remembered direct message spaces.
type dms struct {
	sender.Sender
	remembered []string
}

func (d *dms) RememberDM(_ context.Context, user, space string) {
	d.remembered = append(d.remembered, user+" "+space)
}

// store fails Create, PutUpload, or the Add call number failAdd (from 1).
type store struct {
	web.Repository
	failCreate, failPut bool
	failAdd, adds       int
}

func (s *store) Create(ctx context.Context, user string, c entity.WebConversation) error {
	if s.failCreate {
		return errors.ServiceUnavailablef("down")
	}
	return s.Repository.Create(ctx, user, c)
}

func (s *store) PutUpload(ctx context.Context, u entity.Upload, content []byte) error {
	if s.failPut {
		return errors.ServiceUnavailablef("down")
	}
	return s.Repository.PutUpload(ctx, u, content)
}

func (s *store) Add(ctx context.Context, m entity.WebMessage) error {
	s.adds++
	if s.adds == s.failAdd {
		return errors.ServiceUnavailablef("down")
	}
	return s.Repository.Add(ctx, m)
}

type fixture struct {
	service  *Service
	receiver *receiver
	dms      *dms
	store    *store
	events   <-chan entity.WebEvent
	wait     *sync.WaitGroup
}

func fake(t *testing.T) fixture {
	f := fixture{receiver: &receiver{reply: entity.Reply{Text: "answer"}}, dms: &dms{},
		store: &store{Repository: memory.New()}, wait: &sync.WaitGroup{}}
	h := hub.New()
	events, stop := h.Subscribe("ana@x.com")
	t.Cleanup(stop)
	f.events = events
	f.service = New(f.receiver, f.store, h, f.dms)
	f.service.now = func() time.Time { return now }
	id := 0
	f.service.newID = func() string { id++; return fmt.Sprintf("id%d", id) }
	f.service.background = func(run func()) {
		f.wait.Add(1)
		go func() { defer f.wait.Done(); run() }()
	}
	return f
}

func drain(events <-chan entity.WebEvent) []entity.WebEvent {
	var list []entity.WebEvent
	for {
		select {
		case e := <-events:
			list = append(list, e)
		default:
			return list
		}
	}
}

func TestConversations(t *testing.T) {
	f := fake(t)
	ctx := context.Background()
	created, err := f.service.Create(ctx, "Ana@x.com", " ")
	require.NoError(t, err)
	assert.Equal(t, entity.WebConversation{ID: "id1", Title: DefaultTitle, Updated: now}, created)
	assert.Equal(t, []entity.WebEvent{{Kind: entity.ConversationEvent, Conversation: &created}}, drain(f.events))

	list, err := f.service.List(ctx, "ana@x.com")
	require.NoError(t, err)
	assert.Equal(t, []entity.WebConversation{created}, list)

	history, err := f.service.History(ctx, "ANA@x.com", "id1")
	require.NoError(t, err)
	assert.Empty(t, history)
	_, err = f.service.History(ctx, "bia@x.com", "id1")
	assert.True(t, errors.IsNotFound(err), "someone else's conversation reads as missing")
	_, err = f.service.History(ctx, "ana@x.com", "nope")
	assert.True(t, errors.IsNotFound(err))

	assert.True(t, errors.IsNotFound(f.service.Delete(ctx, "bia@x.com", "id1")))
	require.NoError(t, f.service.Delete(ctx, "ana@x.com", "id1"))
	list, err = f.service.List(ctx, "ana@x.com")
	require.NoError(t, err)
	assert.Empty(t, list)

	f.store.failCreate = true
	_, err = f.service.Create(ctx, "ana@x.com", "x")
	assert.True(t, errors.IsServiceUnavailable(err))
}

func TestUploadAndEvents(t *testing.T) {
	f := fake(t)
	ctx := context.Background()
	upload, err := f.service.Upload(ctx, "Ana@x.com", "a.pdf", "application/pdf", []byte("x"))
	require.NoError(t, err)
	assert.Equal(t, entity.Upload{ID: "id1", Owner: "ana@x.com", Name: "a.pdf", ContentType: "application/pdf"}, upload)

	events, stop := f.service.Events("ana@x.com")
	_, err = f.service.Create(ctx, "ana@x.com", "x")
	require.NoError(t, err)
	assert.Equal(t, entity.ConversationEvent, (<-events).Kind)
	stop()

	f.store.failPut = true
	_, err = f.service.Upload(ctx, "ana@x.com", "a.pdf", "", nil)
	assert.True(t, errors.IsServiceUnavailable(err))
}

func TestSendToANewConversation(t *testing.T) {
	f := fake(t)
	ctx := context.Background()
	f.receiver.reply = entity.Reply{Text: "done", Buttons: []entity.Button{{Label: "Login", Link: "https://x"}}}
	upload, err := f.service.Upload(ctx, "ana@x.com", "a.pdf", "application/pdf", []byte("x"))
	require.NoError(t, err)

	sent, err := f.service.Send(ctx, "Ana@x.com", "", "  /token github abc  ", []string{upload.ID})
	require.NoError(t, err)
	assert.Equal(t, entity.WebMessage{ID: "id3", Conversation: "id2", Author: entity.UserAuthor, Text: "/token github abc",
		Files: []entity.Link{{Label: "a.pdf"}}, Created: now}, sent)
	assert.Equal(t, []entity.ChatRequest{{Space: "web/id2", Thread: "id2", Command: "token", Question: "github abc",
		User: "ana@x.com", Direct: true, Attachments: []entity.Attachment{{Name: "a.pdf", ContentType: "application/pdf", Resource: "id1"}}}},
		f.receiver.requests)
	assert.Equal(t, []string{"Ana@x.com web/id2"}, f.dms.remembered)

	events := drain(f.events)
	require.Len(t, events, 3)
	assert.Equal(t, "/token github abc", events[0].Conversation.Title)
	assert.Equal(t, sent, *events[1].Message)
	assert.Equal(t, entity.WebMessage{ID: "id4", Conversation: "id2", Author: entity.AgentAuthor, Text: "done",
		Buttons: []entity.Link{{Label: "Login", URL: "https://x"}}, Created: now}, *events[2].Message)
}

func TestSendWithAFollowup(t *testing.T) {
	f := fake(t)
	ctx, cancel := context.WithCancel(context.Background())
	created, err := f.service.Create(ctx, "ana@x.com", "x")
	require.NoError(t, err)
	var got []string
	f.receiver.reply = entity.Reply{Text: "working", Followup: func(ctx context.Context, message string) error {
		got = append(got, message)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.Internalf("failed")
	}}
	_, err = f.service.Send(ctx, "ana@x.com", created.ID, "hi", nil)
	cancel()
	require.NoError(t, err)
	f.wait.Wait()
	assert.Equal(t, []string{"web/id1/id3"}, got, "the followup gets the pending message and outlives the request")
	messages, err := f.service.History(context.Background(), "ana@x.com", created.ID)
	require.NoError(t, err)
	assert.True(t, messages[1].Pending)
}

func TestSendFailures(t *testing.T) {
	ctx := context.Background()
	f := fake(t)
	_, err := f.service.Send(ctx, "ana@x.com", "", " ", nil)
	assert.True(t, errors.IsNotValid(err))
	_, err = f.service.Send(ctx, "ana@x.com", "", "hi", []string{"nope"})
	assert.True(t, errors.IsNotFound(err))
	theirs, err := f.service.Upload(ctx, "bia@x.com", "a.pdf", "", nil)
	require.NoError(t, err)
	_, err = f.service.Send(ctx, "ana@x.com", "", "hi", []string{theirs.ID})
	assert.True(t, errors.IsNotFound(err), "someone else's upload reads as missing")
	_, err = f.service.Send(ctx, "ana@x.com", "nope", "hi", nil)
	assert.True(t, errors.IsNotFound(err))
	f.store.failCreate = true
	_, err = f.service.Send(ctx, "ana@x.com", "", "hi", nil)
	assert.True(t, errors.IsServiceUnavailable(err))
	assert.Empty(t, f.receiver.requests)

	for call := 1; call <= 2; call++ {
		f := fake(t)
		f.store.failAdd = call
		_, err := f.service.Send(ctx, "ana@x.com", "", "hi", nil)
		assert.True(t, errors.IsServiceUnavailable(err), "add %d", call)
	}
}

func TestTitle(t *testing.T) {
	assert.Equal(t, DefaultTitle, Title(" \n "))
	assert.Equal(t, "a b", Title(" a\n b "))
	long := strings.Repeat("é", TitleLength+5)
	assert.Equal(t, strings.Repeat("é", TitleLength), Title(long))
}

func TestCommandAndQuestion(t *testing.T) {
	for text, want := range map[string][2]string{
		"hello":             {"", "hello"},
		"/help":             {"help", ""},
		" /token  gh  abc ": {"token", "gh  abc"},
		"/":                 {"", ""},
	} {
		command, question := CommandAndQuestion(text)
		assert.Equal(t, want, [2]string{command, question}, text)
	}
}

func TestBackgroundRunsApart(t *testing.T) {
	done := make(chan struct{})
	New(nil, nil, nil, nil).background(func() { close(done) })
	<-done
}
