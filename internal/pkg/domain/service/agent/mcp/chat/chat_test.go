package chat

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp"
)

type fakeSender struct {
	requester, to, text string
	err                 error
}

func (*fakeSender) Issue(context.Context, string, string) (string, error) { return "", nil }

func (*fakeSender) Revoke(context.Context, string, string) error { return nil }

func (*fakeSender) Send(context.Context, string, string, string) (string, error) { return "", nil }

func (s *fakeSender) Forward(_ context.Context, requester, to, text string) (string, error) {
	s.requester, s.to, s.text = requester, to, text
	return "spaces/a/messages/1", s.err
}

func (*fakeSender) RememberDM(context.Context, string, string) {}

func call(s *fakeSender, args map[string]any) mcp.Result {
	return Server(s).Tools[0].Call(context.Background(), "ana@x.com", args)
}

func TestSend(t *testing.T) {
	assert.Equal(t, Name, Server(nil).Name)
	s := &fakeSender{}
	assert.Equal(t, mcp.Result{Text: Sent}, call(s, map[string]any{"to": " bob@x.com ", "text": "hi"}))
	assert.Equal(t, fakeSender{requester: "ana@x.com", to: "bob@x.com", text: "hi"}, *s)

	call(s, map[string]any{"to": 1})
	assert.Equal(t, "1", s.to)
	assert.Empty(t, s.text)

	for err, want := range map[error]string{
		errors.NewNotValid(nil, "empty text"):     "empty text",
		errors.NewBadRequest(nil, "bad"):          "bad",
		errors.NotFoundf("bob"):                   "bob@x.com never talked to me in private, so I cannot send it. Ask the person to open a private conversation with me once.",
		errors.NewServiceUnavailable(nil, "down"): "the credentials vault failed: down",
		errors.NewInternal(nil, "not a member"):   "The chat refused the message (for a group, I must be a member): not a member",
	} {
		s.err = err
		assert.Equal(t, mcp.Result{Text: want, Error: true}, call(s, map[string]any{"to": "bob@x.com", "text": "hi"}))
	}
}
