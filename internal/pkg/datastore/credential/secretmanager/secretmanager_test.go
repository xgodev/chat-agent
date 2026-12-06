package secretmanager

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

// secret is ana's github secret in tenant t.
const secret = "chat-agent-t-user-github-24d4b96f58da6d4a8512313bbd02a28e"

func TestNew(t *testing.T) {
	command := &entity.Command{Name: "t"}
	_, err := New(&google.Options{}, command)
	assert.True(t, errors.IsNotValid(err))
	googletest.Credentials(t, false)
	r, err := New(&google.Options{TokenProject: "p"}, command)
	require.NoError(t, err)
	assert.Equal(t, API+"/projects/p/secrets", r.(*store).base)
	googletest.Credentials(t, true)
	_, err = New(&google.Options{TokenProject: "p"}, command)
	assert.Error(t, err)
}

func fake(t *testing.T, replies ...googletest.Reply) (*store, *googletest.API) {
	api := googletest.Serve(t, replies...)
	return &store{api: api.Client(), base: api.Server.URL + "/secrets", tenant: "t"}, api
}

func TestGet(t *testing.T) {
	s, api := fake(t, googletest.Reply{Body: `{"payload": {"data": "dG9r"}}`}, googletest.Reply{Status: http.StatusNotFound},
		googletest.Reply{Body: "nope"}, googletest.Reply{Status: http.StatusForbidden})
	ctx := context.Background()
	token, err := s.Get(ctx, "Ana", "github")
	require.NoError(t, err)
	assert.Equal(t, "tok", token)
	assert.Equal(t, "/secrets/"+secret+"/versions/latest:access", api.Calls[0].URL)
	_, err = s.Get(ctx, "ana", "github")
	assert.True(t, errors.IsNotFound(err))
	_, err = s.Get(ctx, "ana", "github")
	assert.ErrorContains(t, err, "invalid answer")
	_, err = s.Get(ctx, "ana", "github")
	assert.True(t, errors.IsServiceUnavailable(err))
	_, err = (&store{api: googletest.Down(t), base: "http://x"}).Get(ctx, "ana", "github")
	assert.ErrorContains(t, err, "Secret Manager unreachable")
}

func TestSave(t *testing.T) {
	s, api := fake(t, googletest.Reply{Status: http.StatusConflict}, googletest.Reply{},
		googletest.Reply{Status: http.StatusForbidden}, googletest.Reply{}, googletest.Reply{Status: http.StatusNotFound})
	ctx := context.Background()
	require.NoError(t, s.Save(ctx, "ana", "github", "tok"))
	assert.Equal(t, "/secrets?secretId="+secret, api.Calls[0].URL)
	assert.JSONEq(t, `{"replication": {"automatic": {}}, "labels": {"app": "chat-agent", "tenant": "t"}}`, api.Calls[0].Body)
	assert.Equal(t, "/secrets/"+secret+":addVersion", api.Calls[1].URL)
	assert.JSONEq(t, `{"payload": {"data": "dG9r"}}`, api.Calls[1].Body)
	assert.ErrorContains(t, s.Save(ctx, "ana", "github", "tok"), "HTTP 403")
	err := s.Save(ctx, "ana", "github", "tok")
	assert.ErrorContains(t, err, "HTTP 404")
	assert.NotContains(t, err.Error(), "tok")
}
