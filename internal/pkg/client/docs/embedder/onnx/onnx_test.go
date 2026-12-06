package onnx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs"
)

type fakeNetwork struct {
	runs [][]int64
	err  error
}

func (n *fakeNetwork) Run(ids []int64) ([]float32, error) {
	n.runs = append(n.runs, ids)
	return []float32{float32(len(ids))}, n.err
}

// hub serves the model files; before runs ahead of each answer.
type hub struct {
	mu        sync.Mutex
	tokenizer []byte
	paths     []string
	before    func(w http.ResponseWriter, name string) bool
}

func (h *hub) serve(t *testing.T) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.paths = append(h.paths, r.URL.Path)
		h.mu.Unlock()
		name := strings.TrimPrefix(r.URL.Path, "/"+Repo+"/resolve/"+Revision+"/")
		if h.before != nil && !h.before(w, name) {
			return
		}
		if name == Files[0] {
			_, _ = w.Write(h.tokenizer)
			return
		}
		_, _ = w.Write([]byte("weights of " + name))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestEmbed(t *testing.T) {
	h := &hub{tokenizer: tokenizerJSON(t, nil)}
	base := h.serve(t)
	folder := t.TempDir()
	network := &fakeNetwork{}
	var opened []any
	o := New(folder, "/lib/ort.so", 3, base, http.DefaultClient, func(library, model string, threads int) (Network, error) {
		opened = append(opened, library, model, threads)
		return network, nil
	})
	assert.Equal(t, "onnx-community/voyage-4-nano-ONNX@"+Revision, o.Name())

	vectors, err := o.Embed(context.Background(), []string{"ab", "ab ab"}, docs.Query)
	require.NoError(t, err)
	tokenizer, err := LoadTokenizer(filepath.Join(folder, Files[0]), MaxTokens)
	require.NoError(t, err)
	query := tokenizer.Encode(Prompts[docs.Query] + "ab ab")
	assert.Equal(t, query, network.runs[1])
	assert.Equal(t, []float32{float32(len(query))}, vectors[1])
	assert.Equal(t, []any{"/lib/ort.so", filepath.Join(folder, Files[1]), 3}, opened)
	assert.Len(t, h.paths, len(Files))
	weights, err := os.ReadFile(filepath.Join(folder, Files[2]))
	require.NoError(t, err)
	assert.Equal(t, "weights of "+Files[2], string(weights))

	_, err = o.Embed(context.Background(), []string{"ab"}, docs.Document)
	require.NoError(t, err)
	assert.Len(t, opened, 3)

	again := New(folder, "", 1, "http://nowhere.invalid", http.DefaultClient, func(string, string, int) (Network, error) {
		return network, nil
	})
	_, err = again.Embed(context.Background(), []string{"ab"}, docs.Document)
	require.NoError(t, err)
	assert.Len(t, h.paths, len(Files))

	network.err = errors.New("boom")
	_, err = o.Embed(context.Background(), []string{"ab"}, docs.Document)
	assert.EqualError(t, err, "docs model: boom")
}

func TestReadyErrors(t *testing.T) {
	gone := &hub{before: func(w http.ResponseWriter, _ string) bool { w.WriteHeader(http.StatusGone); return false }}
	_, err := New(t.TempDir(), "", 1, gone.serve(t), http.DefaultClient, nil).Embed(context.Background(), nil, docs.Query)
	assert.ErrorContains(t, err, "410")

	bad := &hub{tokenizer: []byte("{")}
	o := New(t.TempDir(), "", 1, bad.serve(t), http.DefaultClient, nil)
	_, err = o.Embed(context.Background(), []string{"ab"}, docs.Document)
	assert.ErrorContains(t, err, "docs model")

	good := &hub{tokenizer: tokenizerJSON(t, nil)}
	o = New(t.TempDir(), "", 1, good.serve(t), http.DefaultClient, func(string, string, int) (Network, error) {
		return nil, errors.New("no library")
	})
	_, err = o.Embed(context.Background(), []string{"ab"}, docs.Document)
	assert.EqualError(t, err, "docs model: no library")
}

func TestFetchErrors(t *testing.T) {
	fetch := func(folder string, h *hub, base string) error {
		if base == "" {
			base = h.serve(t)
		}
		return New(folder, "", 1, base, http.DefaultClient, nil).fetch(context.Background())
	}
	h := &hub{tokenizer: tokenizerJSON(t, nil)}

	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o644))
	assert.ErrorContains(t, fetch(file, h, ""), "docs model")

	assert.ErrorContains(t, fetch(t.TempDir(), h, "http://a b"), "docs model")

	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	assert.ErrorContains(t, fetch(t.TempDir(), h, closed.URL), "docs model")

	missing := &hub{before: func(w http.ResponseWriter, _ string) bool { w.WriteHeader(http.StatusNotFound); return false }}
	assert.ErrorContains(t, fetch(t.TempDir(), missing, ""), "docs model: 404 at ")

	busy := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(busy, Files[0]+".tmp"), 0o755))
	assert.ErrorContains(t, fetch(busy, h, ""), "docs model")

	cut := &hub{before: func(w http.ResponseWriter, _ string) bool {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("short"))
		return false
	}}
	assert.ErrorContains(t, fetch(t.TempDir(), cut, ""), "docs model")

	taken := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(taken, Files[0], "inside"), 0o755))
	assert.ErrorContains(t, fetch(taken, h, ""), "docs model")

	locked := t.TempDir()
	sealer := &hub{tokenizer: h.tokenizer, before: func(_ http.ResponseWriter, name string) bool {
		if name == Files[len(Files)-1] {
			require.NoError(t, os.Chmod(locked, 0o555))
		}
		return true
	}}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	assert.ErrorContains(t, fetch(locked, sealer, ""), "docs model")
}
