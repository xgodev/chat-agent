package event

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

type verify func(context.Context, string) error

func (v verify) Verify(ctx context.Context, header string) error { return v(ctx, header) }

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

func call(t *testing.T, h *Handler, body string) (int, string, error) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set(echo.HeaderAuthorization, "Bearer t")
	rec := httptest.NewRecorder()
	err := h.Receive(echo.New().NewContext(req, rec))
	return rec.Code, strings.TrimSpace(rec.Body.String()), err
}

func accept(context.Context, string) error { return nil }

func TestUnauthorized(t *testing.T) {
	h := New(verify(func(_ context.Context, header string) error {
		assert.Equal(t, "Bearer t", header)
		return errors.Unauthorizedf("bad token")
	}), nil, nil)
	code, body, err := call(t, h, chatMessage)
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, code)
	assert.JSONEq(t, `{"detail": "bad token"}`, body)
}

func TestBadBody(t *testing.T) {
	h := New(verify(accept), nil, nil)
	code, body, _ := call(t, h, "{")
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Contains(t, body, "the body is not a chat event")
	code, body, _ = call(t, h, `{"type": "MESSAGE"}`)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Contains(t, body, "MESSAGE event without")
}

func TestOtherEvent(t *testing.T) {
	code, body, _ := call(t, New(verify(accept), nil, nil), `{"type": "REMOVED_FROM_SPACE"}`)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "{}", body)
}

func TestSyncReply(t *testing.T) {
	h := New(verify(accept), receive(func(_ context.Context, request entity.ChatRequest) entity.Reply {
		assert.Equal(t, "hi", request.Question)
		return entity.Reply{Text: "hello"}
	}), nil)
	code, body, _ := call(t, h, chatMessage)
	assert.Equal(t, http.StatusOK, code)
	assert.JSONEq(t, `{"text": "hello"}`, body)
}

func TestFollowup(t *testing.T) {
	replies := &fakeReplier{}
	got := make(chan string, 2)
	h := New(verify(accept), receive(func(context.Context, entity.ChatRequest) entity.Reply {
		return entity.Reply{Text: "thinking", Followup: func(_ context.Context, message string) error {
			got <- message
			return errors.New("lost")
		}}
	}), replies)
	h.background = func(run func()) { run() }
	code, body, err := call(t, h, chatMessage)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "{}", body)
	assert.Equal(t, []string{"spaces/g|spaces/g/threads/t|thinking"}, replies.posted)
	assert.Equal(t, "spaces/g/messages/m", <-got)

	replies.err = errors.New("chat down")
	_, _, err = call(t, h, chatMessage)
	assert.EqualError(t, err, "chat down")
	assert.Empty(t, got)
}

func TestBackgroundDefault(t *testing.T) {
	done := make(chan struct{})
	New(nil, nil, nil).background(func() { close(done) })
	<-done
}
