package docs

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs"
)

type fakeIndex struct {
	hits     []docs.Hit
	err      error
	question string
	limit    int
}

func (f *fakeIndex) Search(_ context.Context, question string, limit int) ([]docs.Hit, error) {
	f.question, f.limit = question, limit
	return f.hits, f.err
}

func call(f *fakeIndex, args map[string]any) mcp.Result {
	return Server(f).Tools[0].Call(context.Background(), "ana@x.com", args)
}

func TestSearchDocs(t *testing.T) {
	assert.Equal(t, Name, Server(nil).Name)
	f := &fakeIndex{hits: []docs.Hit{{Path: "/m/a.md", Trail: "A", Snippet: "a"}, {Path: "/m/b.md", Trail: "B", Snippet: "b"}}}
	assert.Equal(t, mcp.Result{Text: "/m/a.md\nA\na\n\n/m/b.md\nB\nb"}, call(f, map[string]any{"question": "q", "limit": float64(2)}))
	assert.Equal(t, "q", f.question)
	assert.Equal(t, 2, f.limit)
	call(f, map[string]any{})
	assert.Equal(t, 5, f.limit)

	assert.Equal(t, mcp.Result{Text: Nothing}, call(&fakeIndex{}, map[string]any{"question": "q"}))
	assert.Equal(t, mcp.Result{Text: "down", Error: true}, call(&fakeIndex{err: errors.Internalf("down")}, map[string]any{}))
}
