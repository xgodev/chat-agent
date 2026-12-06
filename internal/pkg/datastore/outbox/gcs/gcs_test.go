package gcs

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/client/google/googletest"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

func TestNew(t *testing.T) {
	googletest.Credentials(t, false)
	r, err := New(&google.Options{Bucket: "b"}, &entity.Command{Name: "t"})
	require.NoError(t, err)
	assert.Equal(t, google.Storage+"/b/t/outbox", r.(*store).base)
	googletest.Credentials(t, true)
	_, err = New(&google.Options{Bucket: "b"}, &entity.Command{Name: "t"})
	assert.Error(t, err)
}

func fake(t *testing.T, replies ...googletest.Reply) (*store, *googletest.API) {
	api := googletest.Serve(t, replies...)
	return &store{api: api.Client(), base: api.Server.URL + "/outbox"}, api
}

func TestAdd(t *testing.T) {
	s, api := fake(t, googletest.Reply{Status: http.StatusNotFound}, googletest.Reply{},
		googletest.Reply{Body: `["a"]`}, googletest.Reply{}, googletest.Reply{Body: "nope"})
	ctx := context.Background()
	require.NoError(t, s.Add(ctx, "spaces/a", "a"))
	assert.Equal(t, "/outbox/spaces/a.json", api.Calls[1].URL)
	assert.Equal(t, http.MethodPut, api.Calls[1].Method)
	assert.Equal(t, `["a"]`, api.Calls[1].Body)
	assert.Equal(t, "application/json", api.Calls[1].Header.Get("Content-Type"))
	require.NoError(t, s.Add(ctx, "spaces/a", "b"))
	assert.Equal(t, `["a","b"]`, api.Calls[3].Body)
	err := s.Add(ctx, "spaces/a", "c")
	assert.True(t, errors.IsServiceUnavailable(err))
	assert.ErrorContains(t, err, "invalid outbox")
}

func TestTake(t *testing.T) {
	s, api := fake(t, googletest.Reply{Status: http.StatusNotFound}, googletest.Reply{Body: `["a"]`},
		googletest.Reply{}, googletest.Reply{Body: `["a"]`}, googletest.Reply{Status: http.StatusForbidden})
	ctx := context.Background()
	sent, err := s.Take(ctx, "spaces/a")
	require.NoError(t, err)
	assert.Empty(t, sent)
	sent, err = s.Take(ctx, "spaces/a")
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, sent)
	assert.Equal(t, http.MethodDelete, api.Calls[2].Method)
	_, err = s.Take(ctx, "spaces/a")
	assert.ErrorContains(t, err, "HTTP 403")
	_, err = (&store{api: googletest.Down(t), base: "http://x"}).Take(ctx, "spaces/a")
	assert.ErrorContains(t, err, "GCS unreachable")
}
