package embedder

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"
)

func TestProvide(t *testing.T) {
	model, err := Provide(&Options{Name: "onnx", ModelDirectory: t.TempDir()})
	require.NoError(t, err)
	assert.Contains(t, model.Name(), "voyage-4-nano")

	model, err = Provide(&Options{Name: "voyage", VoyageKey: "k", Model: "voyage-4"})
	require.NoError(t, err)
	assert.Equal(t, "voyage/voyage-4", model.Name())

	client = func() (*http.Client, error) { return http.DefaultClient, nil }
	model, err = Provide(&Options{Name: "vertex", VertexProject: "p", VertexLocation: "global", Model: "m"})
	require.NoError(t, err)
	assert.Equal(t, "vertex/m", model.Name())

	client = func() (*http.Client, error) { return nil, errors.New("no identity") }
	_, err = Provide(&Options{Name: "vertex", VertexProject: "p", Model: "m"})
	assert.EqualError(t, err, "no identity")

	for _, o := range []Options{{Name: "voyage", Model: "m"}, {Name: "vertex", Model: "m"}, {Name: "x"}} {
		_, err = Provide(&o)
		assert.True(t, errors.IsNotValid(err), o.Name)
	}
}

func TestClient(t *testing.T) {
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "/nowhere.json")
	_, err := (func() (*http.Client, error) { return defaultClient() })()
	assert.Error(t, err)
}
