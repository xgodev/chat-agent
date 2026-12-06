package indexer

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"
	"go.uber.org/fx/fxtest"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/marketplace/refresher"
)

type embedder struct{}

func (embedder) Name() string { return "m" }

func (embedder) Embed(_ context.Context, texts []string, _ string) ([][]float32, error) {
	vectors := make([][]float32, len(texts))
	for i := range texts {
		vectors[i] = []float32{1}
	}
	return vectors, nil
}

func TestProvide(t *testing.T) {
	lc := fxtest.NewLifecycle(t)
	_, err := Provide(lc, &Options{}, &entity.Command{}, nil, embedder{})
	assert.True(t, errors.IsNotValid(err))

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "docs"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "docs", "a.md"), []byte("apple"), 0o644))
	loaded := &refresher.Loaded{Root: func() string { return root }}
	built, err := Provide(lc, &Options{Directory: t.TempDir(), CheckEvery: time.Hour}, &entity.Command{DocsPath: "docs"}, loaded, embedder{})
	require.NoError(t, err)
	lc.RequireStart()
	assert.Eventually(t, func() bool {
		hits, err := built.Search(context.Background(), "x", 1)
		return err == nil && len(hits) == 1
	}, time.Second, time.Millisecond)
	lc.RequireStop()
}
