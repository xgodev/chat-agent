package vault

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google/googletest"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

// entry is ana's github entry in tenant t.
const entry = "/v1/secret/data/chat-agent/t/user/github/24d4b96f58da6d4a8512313bbd02a28e"

func tokenFile(t *testing.T) string {
	path := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(path, []byte("vt\n"), 0o600))
	return path
}

func TestNew(t *testing.T) {
	command := &entity.Command{Name: "t"}
	_, err := New(&Options{Address: "https://v"}, command)
	assert.True(t, errors.IsNotValid(err))
	r, err := New(&Options{Address: "https://v/", TokenFile: "f", Mount: "kv"}, command)
	require.NoError(t, err)
	assert.Equal(t, "https://v/v1/kv/data/chat-agent/t/user", r.(*store).base)

	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	require.NoError(t, os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o600))
	_, err = New(&Options{Address: "https://v", TokenFile: "f", CAFile: ca}, command)
	require.NoError(t, err)
	_, err = New(&Options{Address: "https://v", TokenFile: "f", CAFile: filepath.Join(t.TempDir(), "none")}, command)
	assert.True(t, errors.IsNotValid(err))
}

func fake(t *testing.T, namespace string, replies ...googletest.Reply) (*store, *googletest.API) {
	api := googletest.Serve(t, replies...)
	return &store{client: api.Server.Client(), base: api.Server.URL + "/v1/secret/data/chat-agent/t/user",
		tokenFile: tokenFile(t), namespace: namespace}, api
}

func TestGet(t *testing.T) {
	s, api := fake(t, "ns", googletest.Reply{Body: `{"data": {"data": {"token": "tok"}}}`},
		googletest.Reply{Status: http.StatusNotFound}, googletest.Reply{Body: "nope"},
		googletest.Reply{Status: http.StatusForbidden})
	ctx := context.Background()
	token, err := s.Get(ctx, "Ana", "github")
	require.NoError(t, err)
	assert.Equal(t, "tok", token)
	assert.Equal(t, entry, api.Calls[0].URL)
	assert.Equal(t, "vt", api.Calls[0].Header.Get("X-Vault-Token"))
	assert.Equal(t, "ns", api.Calls[0].Header.Get("X-Vault-Namespace"))
	_, err = s.Get(ctx, "ana", "github")
	assert.True(t, errors.IsNotFound(err))
	_, err = s.Get(ctx, "ana", "github")
	assert.ErrorContains(t, err, "invalid answer")
	_, err = s.Get(ctx, "ana", "github")
	assert.True(t, errors.IsServiceUnavailable(err))
	assert.ErrorContains(t, err, "HTTP 403")
}

func TestSave(t *testing.T) {
	s, api := fake(t, "", googletest.Reply{}, googletest.Reply{Status: http.StatusNotFound})
	ctx := context.Background()
	require.NoError(t, s.Save(ctx, "ana", "github", "tok"))
	assert.Equal(t, http.MethodPost, api.Calls[0].Method)
	assert.JSONEq(t, `{"data": {"token": "tok"}}`, api.Calls[0].Body)
	assert.Empty(t, api.Calls[0].Header.Get("X-Vault-Namespace"))
	err := s.Save(ctx, "ana", "github", "tok")
	assert.ErrorContains(t, err, "HTTP 404")
	assert.NotContains(t, err.Error(), "tok")
}

func TestFailures(t *testing.T) {
	ctx := context.Background()
	s, _ := fake(t, "")
	s.tokenFile = filepath.Join(t.TempDir(), "missing")
	_, err := s.Get(ctx, "ana", "github")
	assert.ErrorContains(t, err, "cannot read the token file")
	s, _ = fake(t, "")
	s.base = "http://bad host"
	_, err = s.Get(ctx, "ana", "github")
	assert.ErrorContains(t, err, "bad request")
	s.base = "http://127.0.0.1:1"
	_, err = s.Get(ctx, "ana", "github")
	assert.ErrorContains(t, err, "Vault unreachable")
}
