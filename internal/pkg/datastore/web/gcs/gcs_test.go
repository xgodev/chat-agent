package gcs

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/client/google/googletest"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

// object is one object of the fake bucket.
type object struct {
	body   []byte
	header http.Header
}

// bucket is a fake Cloud Storage: PUT, GET and DELETE of objects by path, and a status to
// answer instead for the requests whose "METHOD path" contains a key of fail.
type bucket struct {
	mu      sync.Mutex
	objects map[string]object
	fail    map[string]int
}

func fake(t *testing.T) (*store, *bucket) {
	b := &bucket{objects: map[string]object{}, fail: map[string]int{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		for key, status := range b.fail {
			if strings.Contains(r.Method+" "+r.URL.Path, key) {
				w.WriteHeader(status)
				return
			}
		}
		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			b.objects[r.URL.Path] = object{body: body, header: r.Header.Clone()}
		case http.MethodDelete:
			delete(b.objects, r.URL.Path)
		default:
			o, ok := b.objects[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			for key, values := range o.header {
				w.Header()[key] = values
			}
			_, _ = w.Write(o.body)
		}
	}))
	t.Cleanup(server.Close)
	return &store{api: google.API{Client: server.Client(), Timeout: time.Second}, base: server.URL + "/t/web"}, b
}

func at(minute int) time.Time {
	return time.Date(2026, 12, 8, 10, minute, 0, 0, time.UTC)
}

func TestNew(t *testing.T) {
	googletest.Credentials(t, false)
	r, err := New(&google.Options{Bucket: "b"}, &entity.Command{Name: "t"})
	require.NoError(t, err)
	assert.Equal(t, google.Storage+"/b/t/web", r.(*store).base)
	googletest.Credentials(t, true)
	_, err = New(&google.Options{Bucket: "b"}, &entity.Command{Name: "t"})
	assert.Error(t, err)
}

func TestConversationsLifecycle(t *testing.T) {
	s, b := fake(t)
	ctx := context.Background()
	list, err := s.Conversations(ctx, "ana@x.com")
	require.NoError(t, err)
	assert.Empty(t, list)

	require.NoError(t, s.Create(ctx, "Ana@X.com", entity.WebConversation{ID: "c1", Title: "one", Updated: at(1)}))
	require.NoError(t, s.Create(ctx, "ana@x.com", entity.WebConversation{ID: "c2", Title: "two", Updated: at(2)}))
	assert.Contains(t, b.objects, "/t/web/conversations/c1.json")
	assert.Contains(t, b.objects, strings.TrimPrefix(google.UserFolder("/t/web/users", "ana@x.com"), "")+"/conversations.json")

	owner, err := s.Owner(ctx, "c1")
	require.NoError(t, err)
	assert.Equal(t, "ana@x.com", owner)

	message := entity.WebMessage{ID: "m1", Conversation: "c1", Author: entity.UserAuthor, Text: "hi", Created: at(3)}
	require.NoError(t, s.Add(ctx, message))
	list, err = s.Conversations(ctx, "ana@x.com")
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "c1", list[0].ID, "the conversation with the newest message comes first")
	assert.Equal(t, at(3), list[0].Updated)

	replaced, err := s.Replace(ctx, entity.WebMessage{ID: "m1", Conversation: "c1", Author: entity.AgentAuthor, Text: "edited"})
	require.NoError(t, err)
	assert.Equal(t, entity.UserAuthor, replaced.Author, "Replace keeps the author")
	assert.Equal(t, at(3), replaced.Created, "Replace keeps the creation time")
	messages, err := s.Messages(ctx, "c1")
	require.NoError(t, err)
	assert.Equal(t, []entity.WebMessage{replaced}, messages)

	_, err = s.Replace(ctx, entity.WebMessage{ID: "nope", Conversation: "c1"})
	assert.True(t, errors.IsNotFound(err))

	require.NoError(t, s.Delete(ctx, "c1"))
	require.NoError(t, s.Delete(ctx, "c1"), "deleting a deleted conversation is fine")
	list, err = s.Conversations(ctx, "ana@x.com")
	require.NoError(t, err)
	assert.Equal(t, []string{"c2"}, []string{list[0].ID})
	assert.Len(t, list, 1)
	_, err = s.Owner(ctx, "c1")
	assert.True(t, errors.IsNotFound(err))
	_, err = s.Messages(ctx, "c1")
	assert.True(t, errors.IsNotFound(err))
	assert.True(t, errors.IsNotFound(s.Add(ctx, message)))
	_, err = s.Replace(ctx, message)
	assert.True(t, errors.IsNotFound(err))
}

func TestUploads(t *testing.T) {
	s, b := fake(t)
	ctx := context.Background()
	upload := entity.Upload{ID: "u1", Owner: "Ana@x.com", Name: "résumé final.pdf", ContentType: "application/pdf"}
	require.NoError(t, s.PutUpload(ctx, upload, []byte("%PDF")))
	stored := b.objects["/t/web/uploads/u1"]
	assert.Equal(t, "ana@x.com", stored.header.Get(OwnerHeader))

	got, content, err := s.Upload(ctx, "u1")
	require.NoError(t, err)
	assert.Equal(t, entity.Upload{ID: "u1", Owner: "ana@x.com", Name: "résumé final.pdf", ContentType: "application/pdf"}, got)
	assert.Equal(t, []byte("%PDF"), content)

	_, _, err = s.Upload(ctx, "u2")
	assert.True(t, errors.IsNotFound(err))

	stored.header.Set(NameHeader, "%zz")
	b.objects["/t/web/uploads/u3"] = stored
	_, _, err = s.Upload(ctx, "u3")
	assert.True(t, errors.IsServiceUnavailable(err))
}

func TestFailures(t *testing.T) {
	ctx := context.Background()
	conversation := entity.WebConversation{ID: "c1", Title: "one", Updated: at(1)}
	message := entity.WebMessage{ID: "m1", Conversation: "c1", Created: at(2)}
	unavailable := func(t *testing.T, err error) {
		t.Helper()
		assert.True(t, errors.IsServiceUnavailable(err), "%v", err)
	}

	t.Run("list", func(t *testing.T) {
		s, b := fake(t)
		b.fail["/users/"] = http.StatusInternalServerError
		_, err := s.Conversations(ctx, "ana")
		unavailable(t, err)
		unavailable(t, s.Create(ctx, "ana", conversation))
	})
	t.Run("list is not JSON", func(t *testing.T) {
		s, b := fake(t)
		b.objects[google.UserFolder("/t/web/users", "ana")+"/conversations.json"] = object{body: []byte("{")}
		_, err := s.Conversations(ctx, "ana")
		unavailable(t, err)
	})
	t.Run("conversation write", func(t *testing.T) {
		s, b := fake(t)
		b.fail["PUT /t/web/conversations/"] = http.StatusForbidden
		unavailable(t, s.Create(ctx, "ana", conversation))
	})
	t.Run("conversation read", func(t *testing.T) {
		s, b := fake(t)
		require.NoError(t, s.Create(ctx, "ana", conversation))
		b.fail["GET /t/web/conversations/"] = http.StatusInternalServerError
		unavailable(t, s.Add(ctx, message))
		_, err := s.Replace(ctx, message)
		unavailable(t, err)
		unavailable(t, s.Delete(ctx, "c1"))
		_, err = s.Owner(ctx, "c1")
		unavailable(t, err)
		_, err = s.Messages(ctx, "c1")
		unavailable(t, err)
	})
	t.Run("add write", func(t *testing.T) {
		s, b := fake(t)
		require.NoError(t, s.Create(ctx, "ana", conversation))
		b.fail["PUT /t/web/conversations/"] = http.StatusInternalServerError
		unavailable(t, s.Add(ctx, message))
	})
	t.Run("delete", func(t *testing.T) {
		s, b := fake(t)
		require.NoError(t, s.Create(ctx, "ana", conversation))
		b.fail["DELETE"] = http.StatusInternalServerError
		unavailable(t, s.Delete(ctx, "c1"))
	})
	t.Run("upload", func(t *testing.T) {
		s, b := fake(t)
		b.fail["/uploads/"] = http.StatusInternalServerError
		unavailable(t, s.PutUpload(ctx, entity.Upload{ID: "u1"}, nil))
		_, _, err := s.Upload(ctx, "u1")
		unavailable(t, err)
	})
	t.Run("unreachable", func(t *testing.T) {
		s := &store{api: googletest.Down(t), base: "http://x"}
		_, err := s.Conversations(ctx, "ana")
		assert.ErrorContains(t, err, "GCS unreachable")
	})
}
