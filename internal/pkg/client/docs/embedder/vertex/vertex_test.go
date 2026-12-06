package vertex

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google/googletest"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs"
)

func TestURL(t *testing.T) {
	assert.Equal(t, "https://us-east1-aiplatform.googleapis.com/v1/projects/p/locations/us-east1/publishers/google/models/m:predict",
		New(googletest.Down(t), "p", "us-east1", "m").url)
	assert.Equal(t, "https://aiplatform.googleapis.com/v1/projects/p/locations/global/publishers/google/models/m:predict",
		New(googletest.Down(t), "p", "global", "m").url)
}

func TestEmbed(t *testing.T) {
	api := googletest.Serve(t, googletest.Reply{Body: `{"predictions": [{"embeddings": {"values": [1, 2]}}]}`})
	v := New(api.Client(), "p", "global", "text-embedding")
	v.url = api.Server.URL + "/predict"
	assert.Equal(t, "vertex/text-embedding", v.Name())
	vectors, err := v.Embed(context.Background(), []string{"a", "b"}, docs.Document)
	require.NoError(t, err)
	assert.Equal(t, [][]float32{{1, 2}, {1, 2}}, vectors)
	assert.JSONEq(t, `{"instances": [{"content": "a", "task_type": "RETRIEVAL_DOCUMENT"}]}`, api.Calls[0].Body)
	_, _ = v.Embed(context.Background(), []string{"q"}, docs.Query)
	assert.JSONEq(t, `{"instances": [{"content": "q", "task_type": "RETRIEVAL_QUERY"}]}`, api.Calls[2].Body)
}

func TestFailures(t *testing.T) {
	api := googletest.Serve(t, googletest.Reply{Status: http.StatusForbidden, Body: "denied"},
		googletest.Reply{Body: `{"predictions": []}`})
	v := New(api.Client(), "p", "global", "m")
	v.url = api.Server.URL
	_, err := v.Embed(context.Background(), []string{"a"}, docs.Query)
	assert.EqualError(t, err, "Vertex AI: 403 denied")
	_, err = v.Embed(context.Background(), []string{"a"}, docs.Query)
	assert.EqualError(t, err, "Vertex AI: an answer without one prediction")

	v = New(googletest.Down(t), "p", "global", "m")
	_, err = v.Embed(context.Background(), []string{"a"}, docs.Query)
	assert.True(t, errors.IsInternal(err))
}
