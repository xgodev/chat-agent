package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google/googletest"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/learning/queue"
)

func serve(t *testing.T, replies ...googletest.Reply) (*googletest.API, *GitLab) {
	api := googletest.Serve(t, replies...)
	return api, New(api.Server.URL+"/", "group/market", "tok", api.Server.Client())
}

func TestProvide(t *testing.T) {
	assert.Nil(t, Provide(&Options{Token: "x"}, &entity.Command{}))
	assert.Nil(t, Provide(&Options{}, &entity.Command{IssuesProject: "g/p"}))
	q := Provide(&Options{URL: "https://git.x", Token: "x"}, &entity.Command{IssuesProject: "g/p"})
	assert.Equal(t, "https://git.x/g/p/-/work_items/3", q.Link(3))
}

func TestSearch(t *testing.T) {
	api, g := serve(t, googletest.Reply{Body: `[{"iid": 3, "state": "opened", "title": "PDF", "x": 1}]`})
	found, err := g.Search(context.Background(), "pdf files")
	require.NoError(t, err)
	assert.Equal(t, []queue.Item{{IID: 3, State: "opened", Title: "PDF"}}, found)
	call := api.Calls[0]
	assert.Equal(t, http.MethodGet, call.Method)
	assert.Equal(t, "/api/v4/projects/group%2Fmarket/issues?per_page=20&search=pdf+files&state=all", call.URL)
	assert.Equal(t, "tok", call.Header.Get("PRIVATE-TOKEN"))
}

func TestClosedSince(t *testing.T) {
	full := make([]string, Page)
	for i := range full {
		full[i] = fmt.Sprintf(`{"iid": %d, "title": "t", "closed_at": "c"}`, i+1)
	}
	api, g := serve(t,
		googletest.Reply{Body: "[" + strings.Join(full, ",") + "]"},
		googletest.Reply{Body: `[{"iid": 200, "title": "last", "closed_at": "z", "description": "d",
			"closed_by": {"name": "Bia"}, "moved_to_id": 9}]`})
	closed, err := g.ClosedSince(context.Background(), "2026-01-01T00:00:00Z")
	require.NoError(t, err)
	require.Len(t, closed, Page+1)
	assert.Equal(t, queue.Closed{IID: 1, Title: "t", ClosedAt: "c"}, closed[0])
	assert.Equal(t, queue.Closed{IID: 200, Title: "last", ClosedAt: "z", Description: "d", Closer: "Bia", Moved: true}, closed[Page])
	assert.Equal(t, "/api/v4/projects/group%2Fmarket/issues?order_by=updated_at&page=2&per_page=100&sort=asc"+
		"&state=closed&updated_after=2026-01-01T00%3A00%3A00Z", api.Calls[1].URL)

	_, g = serve(t, googletest.Reply{Status: http.StatusForbidden})
	_, err = g.ClosedSince(context.Background(), "x")
	assert.True(t, errors.IsServiceUnavailable(err))
	assert.EqualError(t, err, "GitLab: HTTP 403")
}

func TestComments(t *testing.T) {
	api, g := serve(t, googletest.Reply{Body: `[{"body": "a"}, {"body": "moved", "system": true}, {"body": "b"}]`})
	texts, err := g.Comments(context.Background(), 4)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, texts)
	assert.Equal(t, "/api/v4/projects/group%2Fmarket/issues/4/notes?order_by=created_at&per_page=100&sort=asc", api.Calls[0].URL)

	_, g = serve(t, googletest.Reply{Body: "nope"})
	_, err = g.Comments(context.Background(), 4)
	assert.True(t, errors.IsServiceUnavailable(err))
}

func TestOpenAndComment(t *testing.T) {
	api, g := serve(t, googletest.Reply{Status: http.StatusCreated, Body: `{"iid": 7}`}, googletest.Reply{Body: `{}`})
	iid, err := g.Open(context.Background(), "PDF", "read PDFs")
	require.NoError(t, err)
	assert.Equal(t, 7, iid)
	assert.Equal(t, http.MethodPost, api.Calls[0].Method)
	assert.Equal(t, "/api/v4/projects/group%2Fmarket/issues", api.Calls[0].URL)
	assert.JSONEq(t, `{"title": "PDF", "description": "read PDFs"}`, api.Calls[0].Body)
	assert.Equal(t, "application/json", api.Calls[0].Header.Get("Content-Type"))

	require.NoError(t, g.Comment(context.Background(), 7, "more"))
	assert.Equal(t, "/api/v4/projects/group%2Fmarket/issues/7/notes", api.Calls[1].URL)
	assert.JSONEq(t, `{"body": "more"}`, api.Calls[1].Body)
}

func TestDown(t *testing.T) {
	api, g := serve(t)
	api.Server.Close()
	_, err := g.Search(context.Background(), "x")
	assert.True(t, errors.IsServiceUnavailable(err))

	g.api = "http://bad host"
	_, err = g.Search(context.Background(), "x")
	assert.True(t, errors.IsServiceUnavailable(err))
}
