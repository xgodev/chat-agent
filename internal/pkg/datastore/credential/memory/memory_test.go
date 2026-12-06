package memory

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"
)

func TestCredential(t *testing.T) {
	ctx := context.Background()
	store := New()
	_, err := store.Get(ctx, "ana@example.com", "jira")
	assert.True(t, errors.IsNotFound(err))
	require.NoError(t, store.Save(ctx, "ana@example.com", "jira", "secret"))
	token, err := store.Get(ctx, "ana@example.com", "jira")
	require.NoError(t, err)
	assert.Equal(t, "secret", token)
}
