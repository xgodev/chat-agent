package google_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	. "github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/client/google/googletest"
)

func TestClient(t *testing.T) {
	googletest.Credentials(t, false)
	client, err := Client(context.Background(), "", CloudPlatform)
	require.NoError(t, err)
	assert.NotNil(t, client)
	client, err = Client(context.Background(), "chat@p.iam.gserviceaccount.com", ChatScope)
	require.NoError(t, err)
	assert.NotNil(t, client)

	googletest.Credentials(t, true)
	_, err = Client(context.Background(), "chat@p.iam.gserviceaccount.com", ChatScope)
	assert.Error(t, err)
}

func TestSigner(t *testing.T) {
	o := &Options{ChatServiceAccount: "chat"}
	assert.Equal(t, "chat", o.Signer())
	o.ImageSigner = "signer"
	assert.Equal(t, "signer", o.Signer())
}

func TestDo(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Method", r.Method+" "+r.Header.Get("X-Test"))
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("done"))
	}))
	defer server.Close()
	api := API{Client: server.Client(), Timeout: time.Second}
	response, err := api.Do(context.Background(), http.MethodPut, server.URL, []byte("x"), map[string]string{"X-Test": "1"})
	require.NoError(t, err)
	assert.Equal(t, http.StatusCreated, response.Status)
	assert.Equal(t, "PUT 1", response.Header.Get("X-Method"))
	assert.Equal(t, "done", string(response.Body))

	_, err = api.Do(context.Background(), "bad method", server.URL, nil, nil)
	assert.Error(t, err)
	server.Close()
	_, err = api.Do(context.Background(), http.MethodGet, server.URL, nil, nil)
	assert.Error(t, err)
}

func TestStorage(t *testing.T) {
	assert.Equal(t, "p/24d4b96f58da6d4a8512313bbd02a28ebf0ca95dec6e4c86ef78ce7f01e788ac", UserFolder("p", "Ana"))
	assert.Equal(t, UserFolder("p", "ana"), UserFolder("p", "ANA"))
	assert.Equal(t, "a/b%20c%C3%A9%3F~_.-", Quote("a/b cé?~_.-"))
}
