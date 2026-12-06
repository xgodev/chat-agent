package voyage

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google/googletest"
)

func TestEmbed(t *testing.T) {
	api := googletest.Serve(t, googletest.Reply{Body: `{"data": [{"index": 1, "embedding": [3]}, {"index": 0, "embedding": [1, 2]}]}`})
	v := New(api.Server.URL, "key", "voyage-4", api.Server.Client())
	assert.Equal(t, "voyage/voyage-4", v.Name())
	vectors, err := v.Embed(context.Background(), []string{"a", "b"}, "document")
	require.NoError(t, err)
	assert.Equal(t, [][]float32{{1, 2}, {3}}, vectors)
	assert.Equal(t, "Bearer key", api.Calls[0].Header.Get("Authorization"))
	assert.JSONEq(t, `{"input": ["a", "b"], "model": "voyage-4", "input_type": "document"}`, api.Calls[0].Body)
}

func TestFailures(t *testing.T) {
	api := googletest.Serve(t, googletest.Reply{Status: http.StatusTooManyRequests, Body: strings.Repeat("x", 300)},
		googletest.Reply{Body: "nope"})
	v := New(api.Server.URL, "key", "m", api.Server.Client())
	_, err := v.Embed(context.Background(), nil, "query")
	assert.True(t, errors.IsInternal(err))
	assert.EqualError(t, err, "Voyage: 429 "+strings.Repeat("x", 200))
	_, err = v.Embed(context.Background(), nil, "query")
	assert.True(t, errors.IsInternal(err))

	api.Server.Close()
	_, err = v.Embed(context.Background(), nil, "query")
	assert.True(t, errors.IsInternal(err))
	_, err = New("http://bad host", "k", "m", http.DefaultClient).Embed(context.Background(), nil, "query")
	assert.True(t, errors.IsInternal(err))
}
