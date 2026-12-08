package api

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/boost/model/identity"

	"github.com/xgodev/chat-agent/internal/pkg/datastore/web/memory"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/web"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/web/chat"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/web/hub"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/webhook/sender"
)

type receiver struct{}

func (receiver) Receive(context.Context, entity.ChatRequest) entity.Reply {
	return entity.Reply{Text: "answer"}
}

type dms struct{ sender.Sender }

func (dms) RememberDM(context.Context, string, string) {}

// store fails every call that lists, creates or uploads when down.
type store struct {
	web.Repository
	down bool
}

func (s *store) Conversations(ctx context.Context, user string) ([]entity.WebConversation, error) {
	if s.down {
		return nil, errors.ServiceUnavailablef("down")
	}
	return s.Repository.Conversations(ctx, user)
}

func (s *store) Create(ctx context.Context, user string, c entity.WebConversation) error {
	if s.down {
		return errors.ServiceUnavailablef("down")
	}
	return s.Repository.Create(ctx, user, c)
}

func (s *store) PutUpload(ctx context.Context, u entity.Upload, content []byte) error {
	if s.down {
		return errors.ServiceUnavailablef("down")
	}
	return s.Repository.PutUpload(ctx, u, content)
}

func fake() (*Handler, *store) {
	s := &store{Repository: memory.New()}
	return New(chat.New(receiver{}, s, hub.New(), dms{})), s
}

func ana(ctx context.Context) context.Context {
	return identity.NewContext(ctx, identity.Identity{Subject: "1", Email: "Ana@x.com"})
}

// call runs handler with a request of ana (no one when anonymous) and returns the recorder and
// the error.
func call(handler echo.HandlerFunc, method, target, contentType string, body []byte, id string, anonymous bool) (*httptest.ResponseRecorder, error) {
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	if !anonymous {
		req = req.WithContext(ana(req.Context()))
	}
	if contentType != "" {
		req.Header.Set(echo.HeaderContentType, contentType)
	}
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(req, rec)
	if id != "" {
		c.SetParamNames("id")
		c.SetParamValues(id)
	}
	return rec, handler(c)
}

func TestUser(t *testing.T) {
	_, err := User(context.Background())
	assert.True(t, errors.IsUnauthorized(err))
	_, err = User(identity.NewContext(context.Background(), identity.Identity{}))
	assert.True(t, errors.IsUnauthorized(err))
	user, err := User(identity.NewContext(context.Background(), identity.Identity{Subject: "Bot@x.com"}))
	require.NoError(t, err)
	assert.Equal(t, "bot@x.com", user, "an API key acting for a person gives the subject")
	user, err = User(ana(context.Background()))
	require.NoError(t, err)
	assert.Equal(t, "ana@x.com", user)
}

func TestEveryRouteNeedsALogin(t *testing.T) {
	h, _ := fake()
	for _, handler := range []echo.HandlerFunc{h.Me, h.Conversations, h.Create, h.Messages, h.Delete, h.Post, h.Upload} {
		_, err := call(handler, http.MethodGet, "/", "", nil, "", true)
		assert.True(t, errors.IsUnauthorized(err))
	}
}

func TestConversations(t *testing.T) {
	h, s := fake()
	rec, err := call(h.Me, http.MethodGet, "/api/me", "", nil, "", false)
	require.NoError(t, err)
	assert.JSONEq(t, `{"user":"ana@x.com"}`, rec.Body.String())

	rec, err = call(h.Create, http.MethodPost, "/api/conversations", "", []byte(`{"title":"plans"}`), "", false)
	require.NoError(t, err)
	assert.Equal(t, http.StatusCreated, rec.Code)
	var created entity.WebConversation
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	assert.Equal(t, "plans", created.Title)

	rec, err = call(h.Create, http.MethodPost, "/api/conversations", "", nil, "", false)
	require.NoError(t, err, "an empty body takes the default title")
	assert.Contains(t, rec.Body.String(), chat.DefaultTitle)

	rec, err = call(h.Conversations, http.MethodGet, "/api/conversations", "", nil, "", false)
	require.NoError(t, err)
	assert.Contains(t, rec.Body.String(), `"plans"`)

	rec, err = call(h.Post, http.MethodPost, "/", "", []byte(`{"text":"hi","conversation":"ignored"}`), created.ID, false)
	require.NoError(t, err)
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Body.String(), `"text":"hi"`)

	rec, err = call(h.Messages, http.MethodGet, "/", "", nil, created.ID, false)
	require.NoError(t, err)
	var messages []entity.WebMessage
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &messages))
	assert.Equal(t, []string{"hi", "answer"}, []string{messages[0].Text, messages[1].Text})

	rec, err = call(h.Delete, http.MethodDelete, "/", "", nil, created.ID, false)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNoContent, rec.Code)

	_, err = call(h.Messages, http.MethodGet, "/", "", nil, created.ID, false)
	assert.True(t, errors.IsNotFound(err))
	_, err = call(h.Delete, http.MethodDelete, "/", "", nil, created.ID, false)
	assert.True(t, errors.IsNotFound(err))
	_, err = call(h.Post, http.MethodPost, "/api/messages", "", []byte(`{"text":" "}`), "", false)
	assert.True(t, errors.IsNotValid(err))
	for _, handler := range []echo.HandlerFunc{h.Create, h.Post} {
		_, err = call(handler, http.MethodPost, "/", "", []byte(`{`), "", false)
		assert.True(t, errors.IsBadRequest(err))
	}

	s.down = true
	_, err = call(h.Conversations, http.MethodGet, "/", "", nil, "", false)
	assert.True(t, errors.IsServiceUnavailable(err))
	_, err = call(h.Create, http.MethodPost, "/", "", nil, "", false)
	assert.True(t, errors.IsServiceUnavailable(err))
}

func multipartBody(t *testing.T, field, name, contentType string, content []byte) ([]byte, string) {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	header := map[string][]string{"Content-Disposition": {`form-data; name="` + field + `"; filename="` + name + `"`}}
	if contentType != "" {
		header["Content-Type"] = []string{contentType}
	}
	part, err := w.CreatePart(header)
	require.NoError(t, err)
	_, _ = part.Write(content)
	require.NoError(t, w.Close())
	return body.Bytes(), w.FormDataContentType()
}

func TestUpload(t *testing.T) {
	h, s := fake()
	body, contentType := multipartBody(t, "file", "a.pdf", "application/pdf", []byte("%PDF"))
	rec, err := call(h.Upload, http.MethodPost, "/api/uploads", contentType, body, "", false)
	require.NoError(t, err)
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Body.String(), `"content_type":"application/pdf"`)

	body, contentType = multipartBody(t, "file", "a.txt", "", []byte("plain text"))
	rec, err = call(h.Upload, http.MethodPost, "/api/uploads", contentType, body, "", false)
	require.NoError(t, err)
	assert.Contains(t, rec.Body.String(), `"content_type":"text/plain; charset=utf-8"`, "without a type it is sniffed")

	body, contentType = multipartBody(t, "other", "a.txt", "", []byte("x"))
	_, err = call(h.Upload, http.MethodPost, "/api/uploads", contentType, body, "", false)
	assert.True(t, errors.IsBadRequest(err))

	for _, size := range []int{MaxUpload + 1, MaxUpload + 2<<20} {
		body, contentType = multipartBody(t, "file", "big.bin", "", make([]byte, size))
		rec, err = call(h.Upload, http.MethodPost, "/api/uploads", contentType, body, "", false)
		require.NoError(t, err)
		assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, size)
	}

	body, contentType = multipartBody(t, "file", "a.pdf", "", []byte("x"))
	h.read = func(*multipart.FileHeader) ([]byte, error) { return nil, errors.New("gone") }
	_, err = call(h.Upload, http.MethodPost, "/api/uploads", contentType, body, "", false)
	assert.True(t, errors.IsBadRequest(err))
	h.read = readFile

	s.down = true
	_, err = call(h.Upload, http.MethodPost, "/api/uploads", contentType, body, "", false)
	assert.True(t, errors.IsServiceUnavailable(err))
}

func TestReadFile(t *testing.T) {
	body, contentType := multipartBody(t, "file", "a.txt", "", []byte("x"))
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	req.Header.Set(echo.HeaderContentType, contentType)
	require.NoError(t, req.ParseMultipartForm(0))
	header := req.MultipartForm.File["file"][0]
	content, err := readFile(header)
	require.NoError(t, err)
	assert.Equal(t, []byte("x"), content)
	require.NoError(t, req.MultipartForm.RemoveAll())
	_, err = readFile(header)
	assert.Error(t, err, "a file kept on disk and removed cannot be read")
}

// socket serves h.Events with the caller of login and returns its ws:// URL and a channel
// closed when Events returns.
func socket(t *testing.T, h *Handler, login bool) (string, chan struct{}) {
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		require.NoError(t, err)
		ctx := r.Context()
		if login {
			ctx = ana(ctx)
		}
		assert.NoError(t, h.Events(ctx, conn))
		close(done)
	}))
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http"), done
}

func read(t *testing.T, ctx context.Context, conn *websocket.Conn) map[string]any {
	_, frame, err := conn.Read(ctx)
	require.NoError(t, err)
	var v map[string]any
	require.NoError(t, json.Unmarshal(frame, &v))
	return v
}

func TestEventsWithoutLoginCloses4401(t *testing.T) {
	h, _ := fake()
	url, done := socket(t, h, false)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, url, nil)
	require.NoError(t, err)
	_, _, err = conn.Read(ctx)
	assert.Equal(t, websocket.StatusCode(4401), websocket.CloseStatus(err))
	<-done
}

func TestEventsSendsAndPushes(t *testing.T) {
	h, _ := fake()
	url, done := socket(t, h, true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, url, nil)
	require.NoError(t, err)

	require.NoError(t, conn.Write(ctx, websocket.MessageText, []byte(`{"type":"other"}`)))
	assert.Equal(t, "error", read(t, ctx, conn)["type"])
	require.NoError(t, conn.Write(ctx, websocket.MessageText, []byte(`{"type":"send","conversation":"nope","text":"hi"}`)))
	frame := read(t, ctx, conn)
	assert.Equal(t, "error", frame["type"])
	assert.Contains(t, frame["error"], "nope")

	require.NoError(t, conn.Write(ctx, websocket.MessageText, []byte(`{"type":"send","text":"hello"}`)))
	assert.Equal(t, entity.ConversationEvent, read(t, ctx, conn)["type"])
	assert.Equal(t, "hello", read(t, ctx, conn)["message"].(map[string]any)["text"])
	assert.Equal(t, "answer", read(t, ctx, conn)["message"].(map[string]any)["text"])

	require.NoError(t, conn.Close(websocket.StatusNormalClosure, ""))
	<-done
}

func TestEventsStopsWhenAWriteFails(t *testing.T) {
	h, _ := fake()
	h.write = func(context.Context, *websocket.Conn, any) error { return errors.New("gone") }
	url, done := socket(t, h, true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, url, nil)
	require.NoError(t, err)
	defer func() { _ = conn.CloseNow() }()
	for {
		_, err := h.chat.Create(ana(ctx), "ana@x.com", "x")
		require.NoError(t, err)
		select {
		case <-done:
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
}
