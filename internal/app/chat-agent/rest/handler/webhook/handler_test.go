package webhook

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/xgodev/boost/model/errors"
)

type fakeSender struct {
	token, to, text string
	err             error
}

func (*fakeSender) Issue(context.Context, string, string) (string, error) { return "", nil }

func (*fakeSender) Revoke(context.Context, string, string) error { return nil }

func (s *fakeSender) Send(_ context.Context, token, to, text string) (string, error) {
	s.token, s.to, s.text = token, to, text
	return "spaces/a/messages/1", s.err
}

func (*fakeSender) Forward(context.Context, string, string, string) (string, error) { return "", nil }

func (*fakeSender) RememberDM(context.Context, string, string) {}

func call(s *fakeSender, authorization, body string) (int, string) {
	req := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(body))
	if authorization != "" {
		req.Header.Set(echo.HeaderAuthorization, authorization)
	}
	rec := httptest.NewRecorder()
	_ = New(s).Send(echo.New().NewContext(req, rec))
	return rec.Code, strings.TrimSpace(rec.Body.String())
}

func TestSend(t *testing.T) {
	s := &fakeSender{}
	code, body := call(s, "Bearer alerts.x", `{"to": "spaces/a", "text": "hi"}`)
	assert.Equal(t, http.StatusOK, code)
	assert.JSONEq(t, `{"message": "spaces/a/messages/1"}`, body)
	assert.Equal(t, fakeSender{token: "alerts.x", to: "spaces/a", text: "hi"}, *s)

	call(s, "Basic x", `{"to": "spaces/a", "text": "hi"}`)
	assert.Empty(t, s.token)
}

func TestBadBody(t *testing.T) {
	code, body := call(&fakeSender{}, "", "nope")
	assert.Equal(t, http.StatusBadRequest, code)
	assert.JSONEq(t, `{"detail": "the body is not JSON"}`, body)
	for _, raw := range []string{`[]`, `{"to": 1, "text": "x"}`, `{"to": "x"}`} {
		code, body = call(&fakeSender{}, "", raw)
		assert.Equal(t, http.StatusBadRequest, code)
		assert.JSONEq(t, `{"detail": "expected {to, text} as text"}`, body)
	}
}

func TestStatus(t *testing.T) {
	for err, want := range map[error]int{
		errors.Unauthorizedf("invalid token"):           http.StatusUnauthorized,
		errors.NewNotValid(nil, "empty text"):           http.StatusBadRequest,
		errors.NewBadRequest(nil, "bad"):                http.StatusBadRequest,
		errors.NewNotFound(nil, "bob"):                  http.StatusNotFound,
		errors.NewServiceUnavailable(nil, "store down"): http.StatusServiceUnavailable,
		errors.NewInternal(errors.New("403"), ""):       http.StatusBadGateway,
	} {
		code, body := call(&fakeSender{err: err}, "", `{"to": "spaces/a", "text": "hi"}`)
		assert.Equal(t, want, code, err.Error())
		assert.JSONEq(t, `{"detail": "`+err.Error()+`"}`, body)
	}
}
