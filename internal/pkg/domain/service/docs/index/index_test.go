package index

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/docs"
)

// fakeEmbedder maps each text to a vector by the words it has.
type fakeEmbedder struct {
	name    string
	calls   [][]string
	err     error
	short   bool
	queries atomic.Int32
}

func (f *fakeEmbedder) Name() string { return f.name }

func (f *fakeEmbedder) Embed(_ context.Context, texts []string, task string) ([][]float32, error) {
	if f.err != nil {
		return nil, f.err
	}
	if task == docs.Query {
		f.queries.Add(1)
	} else {
		f.calls = append(f.calls, texts)
	}
	if f.short {
		return nil, nil
	}
	vectors := make([][]float32, len(texts))
	for i, text := range texts {
		vectors[i] = []float32{0, 0, 0}
		for j, word := range []string{"apple", "pear", "plum"} {
			if strings.Contains(text, word) {
				vectors[i][j] = 2
			}
		}
	}
	return vectors, nil
}

func market(t *testing.T, files map[string]string) string {
	root := t.TempDir()
	for name, text := range files {
		path := filepath.Join(root, "docs", name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(text), 0o644))
	}
	return root
}

func TestSearch(t *testing.T) {
	ctx := context.Background()
	embed := &fakeEmbedder{name: "m"}
	folder := t.TempDir()
	x := New(embed, folder, "docs", 2)
	_, err := x.Search(ctx, "apple", 5)
	assert.True(t, errors.IsServiceUnavailable(err))
	assert.EqualError(t, err, docs.NotReady)

	root := market(t, map[string]string{
		"fruit.md": "# Apple\napple pie\n# Pear\npear tart\n",
		"plum.md":  "plum jam",
		"none.md":  "nothing " + strings.Repeat("x", Snippet),
		"same.md":  "plum jam",
	})
	require.NoError(t, x.Update(ctx, root))
	assert.Len(t, embed.calls, 3)
	require.NoError(t, x.Update(ctx, root))
	assert.Len(t, embed.calls, 3)

	hits, err := x.Search(ctx, "pear", 2)
	require.NoError(t, err)
	require.Len(t, hits, 2)
	assert.Equal(t, docs.Hit{Path: filepath.Join(root, "docs", "fruit.md"), File: "fruit.md", Trail: "Pear",
		Snippet: "pear tart", Score: 1}, hits[0])

	all, err := x.Search(ctx, "plum", 10)
	require.NoError(t, err)
	assert.Len(t, all, 4)
	assert.Len(t, []rune(all[3].Snippet), Snippet)

	again := &fakeEmbedder{name: "m"}
	y := New(again, folder, "docs", 2)
	require.NoError(t, y.Update(ctx, root))
	assert.Empty(t, again.calls)

	other := &fakeEmbedder{name: "other"}
	require.NoError(t, New(other, folder, "docs", 2).Update(ctx, root))
	assert.NotEmpty(t, other.calls)
}

func TestEmptyAndFailures(t *testing.T) {
	ctx := context.Background()
	embed := &fakeEmbedder{name: "m"}
	x := New(embed, t.TempDir(), "docs", 2)
	require.NoError(t, x.Update(ctx, market(t, map[string]string{"a.md": "  "})))
	hits, err := x.Search(ctx, "x", 5)
	require.NoError(t, err)
	assert.Empty(t, hits)
	assert.Zero(t, embed.queries.Load())

	assert.Error(t, x.Update(ctx, filepath.Join(t.TempDir(), "gone")))

	root := market(t, map[string]string{"a.md": "apple"})
	require.NoError(t, x.Update(ctx, root))
	embed.err = errors.Internalf("model down")
	_, err = x.Search(ctx, "x", 5)
	assert.EqualError(t, err, "model down")
	assert.EqualError(t, x.Update(ctx, market(t, map[string]string{"b.md": "pear"})), "model down")
	embed.err = nil
	embed.short = true
	_, err = x.Search(ctx, "x", 5)
	assert.EqualError(t, err, "the model gave 0 vectors for 1 text")
	assert.EqualError(t, x.Update(ctx, market(t, map[string]string{"b.md": "pear"})), "the model gave 0 vectors for 1 texts")
}

func TestStoreFailures(t *testing.T) {
	ctx := context.Background()
	root := market(t, map[string]string{"a.md": "apple"})

	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o644))
	assert.Error(t, New(&fakeEmbedder{name: "m"}, filepath.Join(file, "sub"), "docs", 2).Update(ctx, root))

	folder := t.TempDir()
	x := New(&fakeEmbedder{name: "m"}, folder, "docs", 2)
	require.NoError(t, os.Mkdir(x.store.path, 0o755))
	assert.Error(t, x.Update(ctx, root))

	readOnly := t.TempDir()
	require.NoError(t, os.Chmod(readOnly, 0o555))
	t.Cleanup(func() { _ = os.Chmod(readOnly, 0o755) })
	assert.Error(t, New(&fakeEmbedder{name: "m"}, filepath.Join(readOnly, "sub"), "docs", 2).Update(ctx, root))
}

func TestStoreCut(t *testing.T) {
	s := newStore(t.TempDir(), "m")
	require.NoError(t, s.add([]string{strings.Repeat("ab", 32)}, [][]float32{{1, 2}}))
	content, _ := os.ReadFile(s.path)
	for _, cut := range []int{len(content) - 1, 10} {
		require.NoError(t, os.WriteFile(s.path, content[:cut], 0o644))
		known, err := s.load()
		require.NoError(t, err)
		assert.Empty(t, known)
	}
	require.NoError(t, os.WriteFile(s.path, content, 0o644))
	known, err := s.load()
	require.NoError(t, err)
	assert.Equal(t, []float32{1, 2}, known[strings.Repeat("ab", 32)])
	assert.Equal(t, []float32{0, 0}, normal([]float32{0, 0}))
}

func TestKeep(t *testing.T) {
	x := New(&fakeEmbedder{name: "m"}, t.TempDir(), "docs", 2)
	ctx, cancel := context.WithCancel(context.Background())
	var calls atomic.Int32
	root := market(t, map[string]string{"a.md": "apple"})
	done := make(chan struct{})
	go func() {
		Keep(ctx, x, func() string {
			if calls.Add(1) == 2 {
				cancel()
				return filepath.Join(root, "gone")
			}
			return root
		}, time.Millisecond)
		close(done)
	}()
	<-done
	assert.Equal(t, int32(2), calls.Load())
}
