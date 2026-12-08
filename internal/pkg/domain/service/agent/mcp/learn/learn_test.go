package learn

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/learning/queue"
)

type fakeSender struct {
	sent []string
	err  error
}

func (*fakeSender) Issue(context.Context, string, string) (string, error) { return "", nil }

func (*fakeSender) Revoke(context.Context, string, string) error { return nil }

func (*fakeSender) Send(context.Context, string, string, string) (string, error) { return "", nil }

func (s *fakeSender) Forward(_ context.Context, requester, to, text string) (string, error) {
	s.sent = append(s.sent, requester+">"+to+": "+text)
	return "", s.err
}

func (*fakeSender) RememberDM(context.Context, string, string) {}

func call(q *queue.Fake, s *fakeSender, tool int, args map[string]any) mcp.Result {
	server := Server(q, s, []string{"lead@x.com", "dev@x.com"}, nil)
	return server.Tools[tool].Call(context.Background(), "ana@x.com", args)
}

func TestSearch(t *testing.T) {
	assert.Equal(t, Name, Server(nil, nil, nil, nil).Name)
	q := &queue.Fake{Found: []queue.Item{{IID: 3, State: "closed", Title: "PDF"}}}
	assert.Equal(t, mcp.Result{Text: `[{"iid":3,"state":"closed","title":"PDF"}]`},
		call(q, nil, 0, map[string]any{"terms": "pdf"}))
	assert.Equal(t, []string{"pdf"}, q.Searched)

	q.Err = errors.ServiceUnavailablef("GitLab: HTTP 500")
	assert.Equal(t, mcp.Result{Text: "GitLab: HTTP 500", Error: true}, call(q, nil, 0, map[string]any{}))
}

func TestRecordOpens(t *testing.T) {
	q, s := &queue.Fake{}, &fakeSender{err: errors.NotFoundf("dev")}
	assert.Equal(t, mcp.Result{Text: Recorded},
		call(q, s, 1, map[string]any{"title": "PDF", "description": "read PDFs"}))
	assert.Equal(t, [2]string{"PDF", "read PDFs\n\nRequested by ana@x.com in the chat."}, q.Opened[1])
	assert.Equal(t, []string{
		"ana@x.com>lead@x.com: New request in the learning queue: <https://q/1|PDF>",
		"ana@x.com>dev@x.com: New request in the learning queue: <https://q/1|PDF>",
	}, s.sent)
}

func TestRecordComments(t *testing.T) {
	q := &queue.Fake{}
	assert.Equal(t, mcp.Result{Text: Recorded},
		call(q, nil, 1, map[string]any{"iid": float64(4), "title": "ignored", "description": 5}))
	assert.Equal(t, []string{"5\n\nRequested by ana@x.com in the chat."}, q.Notes[4])
	assert.Empty(t, q.Opened)
	call(q, nil, 1, map[string]any{"iid": "4", "description": "x"})
	assert.Len(t, q.Notes[4], 2)
}

func TestRecordFails(t *testing.T) {
	assert.Equal(t, mcp.Result{Text: Missing, Error: true}, call(&queue.Fake{}, nil, 1, map[string]any{"description": "x"}))
	q := &queue.Fake{Err: errors.ServiceUnavailablef("GitLab: HTTP 500")}
	for _, args := range []map[string]any{{"iid": 2}, {"title": "t"}} {
		assert.Equal(t, mcp.Result{Text: "GitLab: HTTP 500", Error: true}, call(q, nil, 1, args))
	}
}
