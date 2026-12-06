package door

import (
	"context"
	"testing"

	cloudevents "github.com/cloudevents/sdk-go/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

type receive func(context.Context, entity.ChatRequest) entity.Reply

func (r receive) Receive(ctx context.Context, request entity.ChatRequest) entity.Reply {
	return r(ctx, request)
}

type fakeReplier struct {
	posted []string
	err    error
}

func (r *fakeReplier) Post(_ context.Context, space, thread, text string, _ []entity.Button) (string, error) {
	r.posted = append(r.posted, space+"|"+thread+"|"+text)
	return space + "/messages/m", r.err
}

func (*fakeReplier) Update(context.Context, string, entity.Update) error { return nil }

const chatMessage = `{"type": "MESSAGE", "space": {"name": "spaces/g"}, "user": {"email": "ana"},
	"message": {"thread": {"name": "spaces/g/threads/t"}, "argumentText": "hi"}}`

func event(data string) cloudevents.Event {
	e := cloudevents.NewEvent()
	e.SetID("1")
	e.DataEncoded = []byte(data)
	return e
}

func never(t *testing.T) receive {
	return func(context.Context, entity.ChatRequest) entity.Reply {
		t.Fatal("no receive expected")
		return entity.Reply{}
	}
}

func TestDropped(t *testing.T) {
	for _, data := range []string{"{", `{"type": "MESSAGE"}`, `{"type": "REMOVED_FROM_SPACE"}`} {
		r := &fakeReplier{}
		out, err := New(never(t), r).Handle(context.Background(), event(data))
		require.NoError(t, err, data)
		assert.Nil(t, out)
		assert.Empty(t, r.posted)
	}
}

func TestReply(t *testing.T) {
	r := &fakeReplier{}
	h := New(receive(func(_ context.Context, request entity.ChatRequest) entity.Reply {
		assert.Equal(t, "hi", request.Question)
		return entity.Reply{Text: "hello"}
	}), r)
	h.background = func(func()) { t.Fatal("no followup expected") }
	_, err := h.Handle(context.Background(), event(chatMessage))
	require.NoError(t, err)
	assert.Equal(t, []string{"spaces/g|spaces/g/threads/t|hello"}, r.posted)
}

func TestPostFails(t *testing.T) {
	r := &fakeReplier{err: errors.Internalf("chat down")}
	h := New(receive(func(context.Context, entity.ChatRequest) entity.Reply {
		return entity.Reply{Text: "x", Followup: func(context.Context, string) error { return nil }}
	}), r)
	h.background = func(func()) { t.Fatal("no followup expected") }
	_, err := h.Handle(context.Background(), event(chatMessage))
	assert.ErrorContains(t, err, "chat down")
}

func TestFollowup(t *testing.T) {
	var got []string
	for _, fail := range []error{nil, errors.Internalf("boom")} {
		h := New(receive(func(context.Context, entity.ChatRequest) entity.Reply {
			return entity.Reply{Text: "working", Followup: func(ctx context.Context, message string) error {
				assert.NoError(t, ctx.Err())
				got = append(got, message)
				return fail
			}}
		}), &fakeReplier{})
		h.background = func(run func()) { run() }
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := h.Handle(ctx, event(chatMessage))
		require.NoError(t, err)
	}
	assert.Equal(t, []string{"spaces/g/messages/m", "spaces/g/messages/m"}, got)
	done := make(chan struct{})
	New(nil, nil).background(func() { close(done) })
	<-done
}
