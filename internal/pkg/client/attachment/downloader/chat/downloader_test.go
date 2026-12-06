package chat

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/client/google/googletest"
)

func TestNew(t *testing.T) {
	googletest.Credentials(t, false)
	d, err := New(&google.Options{})
	require.NoError(t, err)
	assert.Equal(t, API, d.(*service).base)
	googletest.Credentials(t, true)
	_, err = New(&google.Options{ChatServiceAccount: "chat@p.iam.gserviceaccount.com"})
	assert.Error(t, err)
}

func TestDownload(t *testing.T) {
	api := googletest.Serve(t, googletest.Reply{Body: "bytes"}, googletest.Reply{Status: http.StatusNotFound})
	s := &service{api: api.Client(), base: api.Server.URL}
	content, err := s.Download(context.Background(), "spaces/a/attachments/x")
	require.NoError(t, err)
	assert.Equal(t, "bytes", string(content))
	assert.Equal(t, "/media/spaces/a/attachments/x?alt=media", api.Calls[0].URL)
	_, err = s.Download(context.Background(), "r")
	assert.True(t, errors.IsInternal(err))
	assert.ErrorContains(t, err, "HTTP 404")
	_, err = (&service{api: googletest.Down(t), base: "http://x"}).Download(context.Background(), "r")
	assert.ErrorContains(t, err, "chat API unreachable")
}
