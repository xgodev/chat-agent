// Package api serves the chat API of the web channel over REST and a WebSocket. It only maps
// HTTP to the chat service: a gRPC door would map to the same calls.
//
// The caller is whoever the server's login chain put in the context (a session cookie, a
// bearer JWT, an API key acting for a person, a proxy header); the person's id is the email.
package api

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"io"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/coder/websocket"
	"github.com/labstack/echo/v4"
	"github.com/xgodev/boost/model/errors"
	"github.com/xgodev/boost/model/identity"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/web/chat"
)

// MaxUpload is the largest file a person may attach, in bytes.
const MaxUpload = 20 << 20

// Handler serves the chat API.
type Handler struct {
	chat *chat.Service
	// write sends a frame; tests swap it to fail.
	write func(ctx context.Context, conn *websocket.Conn, v any) error
	// read reads an uploaded file; tests swap it to fail.
	read func(header *multipart.FileHeader) ([]byte, error)
}

// New provides the handler.
// @Provide(index=0)
func New(service *chat.Service) *Handler {
	return &Handler{chat: service, write: write, read: readFile}
}

// Me is who the caller is.
type Me struct {
	// User is the caller's email.
	User string `json:"user"`
}

// NewConversation is the body that creates a conversation.
type NewConversation struct {
	// Title names it; blank takes the default.
	Title string `json:"title"`
}

// Send is a message a person sends: the body of a POST and a WebSocket frame of type send.
type Send struct {
	// Type is "send" on the WebSocket, unused in a POST.
	Type string `json:"type,omitempty"`
	// Conversation is where it goes; empty starts a new one (not in the conversation's POST).
	Conversation string `json:"conversation,omitempty"`
	// Text is the message.
	Text string `json:"text"`
	// Attachments are upload ids.
	Attachments []string `json:"attachments,omitempty"`
}

// User returns the caller's email from ctx: the identity's email, or its subject when the
// method gives no email (an API key acting for a person); an Unauthorized error without one.
func User(ctx context.Context) (string, error) {
	id, ok := identity.FromContext(ctx)
	user := id.Email
	if user == "" {
		user = id.Subject
	}
	if !ok || user == "" {
		return "", errors.Unauthorizedf("not logged in")
	}
	return strings.ToLower(user), nil
}

// Me answers the caller's email.
// @REST(method=GET, path=/api/me, server=web, app=chat-agent-web)
func (h *Handler) Me(c echo.Context) error {
	user, err := User(c.Request().Context())
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, Me{User: user})
}

// Conversations lists the caller's conversations, the most recently updated first.
// @REST(method=GET, path=/api/conversations, server=web, app=chat-agent-web)
func (h *Handler) Conversations(c echo.Context) error {
	ctx, user, err := caller(c)
	if err != nil {
		return err
	}
	list, err := h.chat.List(ctx, user)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, list)
}

// Create starts a conversation.
// @REST(method=POST, path=/api/conversations, server=web, app=chat-agent-web)
func (h *Handler) Create(c echo.Context) error {
	ctx, user, err := caller(c)
	if err != nil {
		return err
	}
	var body NewConversation
	if err := decode(c, &body); err != nil {
		return err
	}
	created, err := h.chat.Create(ctx, user, body.Title)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, created)
}

// Messages lists the messages of a conversation, oldest first.
// @REST(method=GET, path=/api/conversations/:id/messages, server=web, app=chat-agent-web)
func (h *Handler) Messages(c echo.Context) error {
	ctx, user, err := caller(c)
	if err != nil {
		return err
	}
	list, err := h.chat.History(ctx, user, c.Param("id"))
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, list)
}

// Delete forgets a conversation.
// @REST(method=DELETE, path=/api/conversations/:id, server=web, app=chat-agent-web)
func (h *Handler) Delete(c echo.Context) error {
	ctx, user, err := caller(c)
	if err != nil {
		return err
	}
	if err := h.chat.Delete(ctx, user, c.Param("id")); err != nil {
		return err
	}
	return c.NoContent(http.StatusNoContent)
}

// Post sends a message to a conversation (the path's, or the body's; none starts one) and
// answers the person's message as stored.
// @REST(method=POST, path=/api/conversations/:id/messages, server=web, app=chat-agent-web)
// @REST(method=POST, path=/api/messages, server=web, app=chat-agent-web)
func (h *Handler) Post(c echo.Context) error {
	ctx, user, err := caller(c)
	if err != nil {
		return err
	}
	var body Send
	if err := decode(c, &body); err != nil {
		return err
	}
	if id := c.Param("id"); id != "" {
		body.Conversation = id
	}
	sent, err := h.chat.Send(ctx, user, body.Conversation, body.Text, body.Attachments)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, sent)
}

// Upload keeps one file (multipart field file) to be sent with a message; 413 over MaxUpload.
// @REST(method=POST, path=/api/uploads, server=web, app=chat-agent-web)
func (h *Handler) Upload(c echo.Context) error {
	ctx, user, err := caller(c)
	if err != nil {
		return err
	}
	c.Request().Body = http.MaxBytesReader(c.Response(), c.Request().Body, MaxUpload+1<<20)
	header, err := c.FormFile("file")
	if err != nil {
		return tooLarge(c, err)
	}
	if header.Size > MaxUpload {
		return tooLarge(c, &http.MaxBytesError{Limit: MaxUpload})
	}
	content, err := h.read(header)
	if err != nil {
		return errors.NewBadRequest(err, "the file cannot be read")
	}
	contentType := header.Header.Get("Content-Type")
	if contentType == "" {
		contentType = http.DetectContentType(content)
	}
	upload, err := h.chat.Upload(ctx, user, header.Filename, contentType, content)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, upload)
}

// Events pushes the changes of the caller's conversations and takes messages to send: frames
// {"type":"send","conversation","text","attachments"} in, {"type":"message"|"conversation"|
// "error",...} out. A handshake without login is closed with 4401 before any event.
// @WebSocket(path=/api/events, server=web, app=chat-agent-web)
func (h *Handler) Events(ctx context.Context, conn *websocket.Conn) error {
	user, err := User(ctx)
	if err != nil {
		return conn.Close(4401, "unauthorized")
	}
	events, stop := h.chat.Events(user)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go h.receive(ctx, cancel, conn, user)
	for {
		select {
		case <-ctx.Done():
			return nil
		case event := <-events:
			if err := h.write(ctx, conn, event); err != nil {
				return nil
			}
		}
	}
}

// receive sends each send frame of the socket until it closes, then cancels.
func (h *Handler) receive(ctx context.Context, cancel func(), conn *websocket.Conn, user string) {
	defer cancel()
	for {
		_, frame, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var in Send
		if err := json.Unmarshal(frame, &in); err != nil || in.Type != "send" {
			_ = h.write(ctx, conn, Error{Type: "error", Error: "a frame is {\"type\":\"send\",...}"}) // intentional: the socket may be gone
			continue
		}
		if _, err := h.chat.Send(ctx, user, in.Conversation, in.Text, in.Attachments); err != nil {
			_ = h.write(ctx, conn, Error{Type: "error", Error: err.Error()}) // intentional: the socket may be gone
		}
	}
}

// Error is a frame telling the client a frame of theirs failed.
type Error struct {
	// Type is "error".
	Type string `json:"type"`
	// Error is why.
	Error string `json:"error"`
}

func write(ctx context.Context, conn *websocket.Conn, v any) error {
	frame, _ := json.Marshal(v) // intentional: frames of plain fields always marshal
	return conn.Write(ctx, websocket.MessageText, frame)
}

func caller(c echo.Context) (context.Context, string, error) {
	ctx := c.Request().Context()
	user, err := User(ctx)
	return ctx, user, err
}

func decode(c echo.Context, v any) error {
	if err := json.NewDecoder(c.Request().Body).Decode(v); err != nil && err != io.EOF {
		return errors.NewBadRequest(err, "the body is not JSON")
	}
	return nil
}

func tooLarge(c echo.Context, err error) error {
	var max *http.MaxBytesError
	if stderrors.As(err, &max) {
		return c.JSON(http.StatusRequestEntityTooLarge, map[string]string{"detail": "the file is over 20 MiB"})
	}
	return errors.NewBadRequest(err, "send one file in the field file")
}

func readFile(header *multipart.FileHeader) ([]byte, error) {
	file, err := header.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return io.ReadAll(file)
}
