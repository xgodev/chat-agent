package memory

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOutbox(t *testing.T) {
	ctx := context.Background()
	store := New()
	require.NoError(t, store.Add(ctx, "spaces/a", "one"))
	require.NoError(t, store.Add(ctx, "spaces/a", "two"))
	sent, err := store.Take(ctx, "spaces/a")
	require.NoError(t, err)
	assert.Equal(t, []string{"one", "two"}, sent)
	sent, err = store.Take(ctx, "spaces/a")
	require.NoError(t, err)
	assert.Empty(t, sent)
}
