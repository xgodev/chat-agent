package web

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/datastore/web/memory"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

func TestDownload(t *testing.T) {
	store := memory.New()
	ctx := context.Background()
	require.NoError(t, store.PutUpload(ctx, entity.Upload{ID: "u1"}, []byte("x")))
	d := New(store)
	content, err := d.Download(ctx, "u1")
	require.NoError(t, err)
	assert.Equal(t, []byte("x"), content)
	_, err = d.Download(ctx, "u2")
	assert.True(t, errors.IsNotFound(err))
}
