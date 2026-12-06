package kubernetes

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

// account writes a pod account folder; an empty namespace writes no namespace file.
func account(t *testing.T, namespace string, ca bool) string {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "token"), []byte("jwt\n"), 0o600))
	if namespace != "" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "namespace"), []byte(namespace+"\n"), 0o600))
	}
	if ca {
		server := httptest.NewTLSServer(http.NotFoundHandler())
		defer server.Close()
		block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
		require.NoError(t, os.WriteFile(filepath.Join(dir, "ca.crt"), block, 0o600))
	}
	return dir
}

func TestNew(t *testing.T) {
	command := &entity.Command{Name: "t"}
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	_, err := New(&Options{}, command)
	assert.True(t, errors.IsNotValid(err))

	t.Setenv("KUBERNETES_SERVICE_HOST", "fd00::1")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
	r, err := New(&Options{Account: account(t, "bots", true)}, command)
	require.NoError(t, err)
	assert.Equal(t, "https://[fd00::1]:443/api/v1/namespaces/bots/secrets", r.(*store).secrets)

	t.Setenv("KUBERNETES_SERVICE_PORT", "6443")
	r, err = New(&Options{Namespace: "tokens", Account: account(t, "", true)}, command)
	require.NoError(t, err)
	assert.Equal(t, "https://[fd00::1]:6443/api/v1/namespaces/tokens/secrets", r.(*store).secrets)

	_, err = New(&Options{Account: account(t, "", true)}, command)
	assert.ErrorContains(t, err, "needs a namespace")
	_, err = New(&Options{Account: account(t, "bots", false)}, command)
	assert.ErrorContains(t, err, "CA file")
}

func fake(t *testing.T, replies ...googletest.Reply) (*store, *googletest.API) {
	api := googletest.Serve(t, replies...)
	return &store{client: api.Server.Client(), secrets: api.Server.URL + "/secrets", tenant: "t",
		tokenFile: filepath.Join(account(t, "", false), "token")}, api
}

func TestGet(t *testing.T) {
	s, api := fake(t, googletest.Reply{Body: `{"data": {"token": "dG9r"}}`}, googletest.Reply{Status: http.StatusNotFound},
		googletest.Reply{Body: "nope"}, googletest.Reply{Status: http.StatusForbidden})
	ctx := context.Background()
	token, err := s.Get(ctx, "Ana", "github")
	require.NoError(t, err)
	assert.Equal(t, "tok", token)
	assert.Equal(t, "/secrets/"+s.name("ana", "github"), api.Calls[0].URL)
	assert.Regexp(t, "^chat-agent-[0-9a-f]{40}$", s.name("ana", "github"))
	assert.Equal(t, "Bearer jwt", api.Calls[0].Header.Get("Authorization"))
	assert.Empty(t, api.Calls[0].Header.Get("Content-Type"))
	_, err = s.Get(ctx, "ana", "github")
	assert.True(t, errors.IsNotFound(err))
	_, err = s.Get(ctx, "ana", "github")
	assert.ErrorContains(t, err, "invalid answer")
	_, err = s.Get(ctx, "ana", "github")
	assert.True(t, errors.IsServiceUnavailable(err))
	assert.ErrorContains(t, err, "HTTP 403")
}

func TestSave(t *testing.T) {
	s, api := fake(t, googletest.Reply{Status: http.StatusCreated}, googletest.Reply{Status: http.StatusConflict},
		googletest.Reply{}, googletest.Reply{Status: http.StatusConflict}, googletest.Reply{Status: http.StatusForbidden})
	ctx := context.Background()
	name := s.name("ana", "github")
	require.NoError(t, s.Save(ctx, "ana", "github", "tok"))
	assert.Equal(t, "/secrets", api.Calls[0].URL)
	assert.JSONEq(t, `{"apiVersion": "v1", "kind": "Secret", "type": "Opaque", "metadata": {"name": "`+name+`",
		"labels": {"app.kubernetes.io/managed-by": "chat-agent"},
		"annotations": {"chat-agent/tenant": "t", "chat-agent/kind": "github"}}, "data": {"token": "dG9r"}}`, api.Calls[0].Body)
	require.NoError(t, s.Save(ctx, "ana", "github", "tok"))
	assert.Equal(t, http.MethodPatch, api.Calls[2].Method)
	assert.Equal(t, "/secrets/"+name, api.Calls[2].URL)
	assert.Equal(t, MergePatch, api.Calls[2].Header.Get("Content-Type"))
	assert.JSONEq(t, `{"data": {"token": "dG9r"}}`, api.Calls[2].Body)
	err := s.Save(ctx, "ana", "github", "tok")
	assert.ErrorContains(t, err, "HTTP 403")
	assert.NotContains(t, err.Error(), "tok")
}

func TestFailures(t *testing.T) {
	ctx := context.Background()
	s, _ := fake(t)
	s.tokenFile = filepath.Join(t.TempDir(), "missing")
	_, err := s.Get(ctx, "ana", "github")
	assert.ErrorContains(t, err, "cannot read the service account token")
	s, _ = fake(t)
	s.secrets = "http://bad host"
	_, err = s.Get(ctx, "ana", "github")
	assert.ErrorContains(t, err, "bad request")
	s.secrets = "http://127.0.0.1:1"
	_, err = s.Get(ctx, "ana", "github")
	assert.ErrorContains(t, err, "Kubernetes unreachable")
}
