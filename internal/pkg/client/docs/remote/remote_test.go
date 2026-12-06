package remote

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google/googletest"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/marketplace/refresher"
)

func root() string { return "/market" }

func TestProvide(t *testing.T) {
	loaded := &refresher.Loaded{Root: root}
	assert.Nil(t, Provide(&Options{}, &entity.Command{DocsPath: "docs"}, loaded))
	assert.Nil(t, Provide(&Options{URL: "http://x"}, &entity.Command{}, loaded))
	assert.Equal(t, "http://x/docs/search", Provide(&Options{URL: "http://x/"}, &entity.Command{DocsPath: "docs"}, loaded).(*Remote).url)
}

func TestSearch(t *testing.T) {
	api := googletest.Serve(t, googletest.Reply{Body: `{"hits": [{"file": "a/b.md", "trail": "T", "snippet": "s", "score": 0.5}]}`})
	r := New(api.Server.URL, root, "docs", api.Server.Client())
	hits, err := r.Search(context.Background(), "pear tart", 3)
	require.NoError(t, err)
	assert.Equal(t, []docs.Hit{{Path: "/market/docs/a/b.md", File: "a/b.md", Trail: "T", Snippet: "s", Score: 0.5}}, hits)
	assert.Equal(t, "/docs/search?limit=3&question=pear+tart", api.Calls[0].URL)
}

func TestFailures(t *testing.T) {
	for _, each := range []struct {
		reply googletest.Reply
		check func(error) bool
		text  string
	}{
		{googletest.Reply{Status: http.StatusServiceUnavailable, Body: `{"detail": "building"}`}, errors.IsServiceUnavailable, "building"},
		{googletest.Reply{Status: http.StatusInternalServerError, Body: `{"detail": "model down"}`}, errors.IsInternal, "the docs index failed (500): model down"},
		{googletest.Reply{Status: http.StatusBadGateway, Body: "proxy"}, errors.IsInternal, "the docs index failed (502): proxy"},
		{googletest.Reply{Body: "nope"}, errors.IsInternal, "the docs index failed (200): nope"},
	} {
		api := googletest.Serve(t, each.reply)
		_, err := New(api.Server.URL, root, "docs", api.Server.Client()).Search(context.Background(), "x", 1)
		assert.True(t, each.check(err), each.text)
		assert.EqualError(t, err, each.text)
	}
	api := googletest.Serve(t)
	api.Server.Close()
	_, err := New(api.Server.URL, root, "docs", api.Server.Client()).Search(context.Background(), "x", 1)
	assert.True(t, errors.IsInternal(err))
	_, err = New("http://bad host", root, "docs", http.DefaultClient).Search(context.Background(), "x", 1)
	assert.True(t, errors.IsInternal(err))
}
