package search

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs/index"
)

type fakeIndex struct {
	question string
	limit    int
	err      error
}

func (f *fakeIndex) Search(_ context.Context, question string, limit int) ([]docs.Hit, error) {
	f.question, f.limit = question, limit
	return []docs.Hit{{Path: "/x/docs/a.md", File: "a.md", Trail: "T", Snippet: "s", Score: 0.5}}, f.err
}

func call(f *fakeIndex, query string) (int, string) {
	rec := httptest.NewRecorder()
	_ = (&Handler{index: f}).Search(echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/docs/search?"+query, nil), rec))
	return rec.Code, rec.Body.String()
}

func TestSearch(t *testing.T) {
	assert.NotNil(t, New(&index.Index{}).index)
	f := &fakeIndex{}
	code, body := call(f, "question=pear&limit=3")
	assert.Equal(t, http.StatusOK, code)
	assert.JSONEq(t, `{"hits": [{"file": "a.md", "trail": "T", "snippet": "s", "score": 0.5}]}`, body)
	assert.Equal(t, "pear", f.question)
	assert.Equal(t, 3, f.limit)
	for _, query := range []string{"question=x", "limit=0", "limit=a"} {
		call(f, query)
		assert.Equal(t, DefaultLimit, f.limit)
	}

	code, body = call(&fakeIndex{err: errors.NewServiceUnavailable(nil, docs.NotReady)}, "")
	assert.Equal(t, http.StatusServiceUnavailable, code)
	assert.JSONEq(t, `{"detail": "`+docs.NotReady+`"}`, body)
	code, body = call(&fakeIndex{err: errors.Internalf("model down")}, "")
	assert.Equal(t, http.StatusInternalServerError, code)
	assert.JSONEq(t, `{"detail": "model down"}`, body)
}
