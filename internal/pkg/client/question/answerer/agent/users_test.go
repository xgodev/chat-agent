package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/session"
)

func TestUsers(t *testing.T) {
	folders := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(folders, "10"), 0o700))
	users := NewUsers(10, 2, folders)
	first, err := users.Take()
	require.NoError(t, err)
	second, err := users.Take()
	require.NoError(t, err)
	assert.Equal(t, []int{10, 11}, []int{first, second})
	_, err = users.Take()
	assert.ErrorContains(t, err, "every agent user is busy")
	users.Give(first)
	again, err := users.Take()
	require.NoError(t, err)
	assert.Equal(t, first, again)
	assert.Equal(t, filepath.Join(folders, "10"), users.Folder(10))
	assert.Empty(t, users.Folder(11), "no folder outside the image: the temp folder")
}

func TestPrepareBusy(t *testing.T) {
	saved := Pool
	t.Cleanup(func() { Pool = saved })
	folders := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(folders, "7"), 0o700))
	Pool = NewUsers(7, 1, folders)
	root := market(t)
	w, err := Prepare(root, entity.Question{}, bot)
	require.NoError(t, err)
	assert.Equal(t, 7, w.User)
	assert.Equal(t, filepath.Join(folders, "7"), filepath.Dir(w.Env[session.OutputEnv]), "the folders go in the user's own")
	_, err = Prepare(root, entity.Question{}, bot)
	assert.ErrorContains(t, err, "every agent user is busy")
	w.Close()
	w.Close()
	w, err = Prepare(root, entity.Question{}, bot)
	require.NoError(t, err, "Close gives the user back, once")
	w.Close()
}
