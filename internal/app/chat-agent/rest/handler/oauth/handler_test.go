package oauth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/datastore/credential/memory"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/credential/oauth"
)

type fakeCompleter struct {
	code, state string
	err         error
}

func (f *fakeCompleter) Complete(_ context.Context, code, state string) (string, string, error) {
	f.code, f.state = code, state
	return "ana", "<jira>", f.err
}

func call(h *Handler, query string) (int, string) {
	req := httptest.NewRequest(http.MethodGet, "/oauth/callback?"+query, nil)
	rec := httptest.NewRecorder()
	_ = h.Callback(echo.New().NewContext(req, rec))
	body := strings.TrimPrefix(rec.Body.String(), "<!doctype html><meta charset=utf-8><title>chat-agent</title><p>")
	return rec.Code, strings.TrimSuffix(body, "</p>")
}

func TestNew(t *testing.T) {
	assert.Nil(t, New(nil, &entity.Command{}).completer)
	kinds := map[string]entity.CredentialKind{"jira": {OAuth: &entity.OAuthServer{}}}
	assert.NotNil(t, New(oauth.New(memory.New(), kinds, "https://bot", nil), &entity.Command{}).completer)
	code, body := call(New(nil, &entity.Command{}), "code=c&state=s")
	assert.Equal(t, http.StatusNotFound, code)
	assert.Equal(t, "I could not connect: OAuth is off. Ask for a new link in the chat.", body)
}

func TestCallback(t *testing.T) {
	completer := &fakeCompleter{}
	h := &Handler{completer: completer}
	code, body := call(h, "code=c&state=s")
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "&lt;jira&gt; is connected. Go back to the chat and ask again.", body)
	assert.Equal(t, []string{"c", "s"}, []string{completer.code, completer.state})

	for _, query := range []string{"error=access_denied&code=c&state=s", "state=s", "code=c"} {
		code, body = call(h, query)
		assert.Equal(t, http.StatusBadRequest, code, query)
		assert.Equal(t, "I could not connect: incomplete authorization. Ask for a new link in the chat.", body)
	}

	completer.err = errors.NewNotValid(nil, "the link expired")
	code, body = call(h, "code=c&state=s")
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "I could not connect: the link expired. Ask for a new link in the chat.", body)

	completer.err = errors.NewServiceUnavailable(nil, "OAuth server unreachable")
	code, _ = call(h, "code=c&state=s")
	assert.Equal(t, http.StatusBadGateway, code)
}
