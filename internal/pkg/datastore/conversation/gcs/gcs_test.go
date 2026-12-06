package gcs

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/client/google/googletest"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

// object is the path of ana's "a b" subject in tenant t.
var object = "/" + google.UserFolder("t", "ana") + "/a%20b.jsonl"

func TestNew(t *testing.T) {
	googletest.Credentials(t, false)
	r, err := New(&google.Options{Bucket: "b"}, &entity.Command{Name: "t"})
	require.NoError(t, err)
	assert.Equal(t, google.Storage+"/b/t", r.(*store).base)
	googletest.Credentials(t, true)
	_, err = New(&google.Options{Bucket: "b"}, &entity.Command{Name: "t"})
	assert.Error(t, err)
}

func fake(t *testing.T, replies ...googletest.Reply) (*store, *googletest.API) {
	api := googletest.Serve(t, replies...)
	return &store{api: api.Client(), base: api.Server.URL + "/t"}, api
}

func TestLoad(t *testing.T) {
	modified := "Mon, 07 Dec 2026 10:00:00 GMT"
	s, api := fake(t,
		googletest.Reply{Body: "{}\n", Header: map[string]string{SessionHeader: "s1", IAHeader: "gemini", "Last-Modified": modified}},
		googletest.Reply{Body: "{}\n", Header: map[string]string{SessionHeader: "s1", "Last-Modified": modified}},
		googletest.Reply{Status: http.StatusNotFound},
		googletest.Reply{Header: map[string]string{"Last-Modified": modified}},
		googletest.Reply{Header: map[string]string{SessionHeader: "s1"}},
		googletest.Reply{Status: http.StatusInternalServerError},
	)
	ctx := context.Background()
	saved, err := s.Load(ctx, "Ana", "a b")
	require.NoError(t, err)
	assert.Equal(t, &entity.Saved{Session: entity.Session{ID: "s1", Transcript: []byte("{}\n"), IA: "gemini"},
		Updated: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)}, saved)
	assert.Equal(t, object, api.Calls[0].URL)
	saved, err = s.Load(ctx, "ana", "a b")
	require.NoError(t, err)
	assert.Equal(t, entity.DefaultIA, saved.Session.IA)
	_, err = s.Load(ctx, "ana", "a b")
	assert.True(t, errors.IsNotFound(err))
	_, err = s.Load(ctx, "ana", "a b")
	assert.ErrorContains(t, err, "without a session id")
	_, err = s.Load(ctx, "ana", "a b")
	assert.ErrorContains(t, err, "without Last-Modified")
	_, err = s.Load(ctx, "ana", "a b")
	assert.True(t, errors.IsServiceUnavailable(err))
	assert.ErrorContains(t, err, "HTTP 500")
	_, err = (&store{api: googletest.Down(t), base: "http://x"}).Load(ctx, "ana", "a b")
	assert.ErrorContains(t, err, "GCS unreachable")
}

func TestSave(t *testing.T) {
	s, api := fake(t)
	ctx := context.Background()
	require.NoError(t, s.Save(ctx, "ana", "a b", entity.Session{ID: "s1", Transcript: []byte("x"), IA: "claude"}))
	call := api.Calls[0]
	assert.Equal(t, http.MethodPut, call.Method)
	assert.Equal(t, object, call.URL)
	assert.Equal(t, "x", call.Body)
	assert.Equal(t, "application/x-ndjson", call.Header.Get("Content-Type"))
	assert.Equal(t, "s1", call.Header.Get(SessionHeader))
	assert.Equal(t, "claude", call.Header.Get(IAHeader))
	assert.True(t, errors.IsNotValid(s.Save(ctx, "ana", "a b", entity.Session{ID: "s1"})))
}

func TestDrop(t *testing.T) {
	s, api := fake(t, googletest.Reply{Status: http.StatusNotFound}, googletest.Reply{Status: http.StatusForbidden})
	ctx := context.Background()
	require.NoError(t, s.Drop(ctx, "ana", "a b"))
	assert.Equal(t, http.MethodDelete, api.Calls[0].Method)
	assert.True(t, errors.IsServiceUnavailable(s.Drop(ctx, "ana", "a b")))
}
