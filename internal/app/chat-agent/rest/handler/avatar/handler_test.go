package avatar

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func serve(t *testing.T, h *Handler) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	require.NoError(t, h.Avatar(echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/bot.png", nil), rec)))
	return rec
}

func TestAvatarUnsetServesTheEmbeddedImage(t *testing.T) {
	h, err := New(&Options{})
	require.NoError(t, err)
	rec := serve(t, h)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "image/png", rec.Header().Get(echo.HeaderContentType))
	assert.Equal(t, png, rec.Body.Bytes())
	assert.True(t, bytes.HasPrefix(rec.Body.Bytes(), []byte("\x89PNG")))
}

func TestAvatarSetServesTheFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "avatar.png")
	own := append([]byte("\x89PNG\r\n\x1a\n"), []byte("own avatar")...)
	require.NoError(t, os.WriteFile(file, own, 0o600))
	h, err := New(&Options{File: file})
	require.NoError(t, err)
	rec := serve(t, h)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "image/png", rec.Header().Get(echo.HeaderContentType))
	assert.Equal(t, own, rec.Body.Bytes())
}

func TestAvatarSetJPEGKeepsItsType(t *testing.T) {
	file := filepath.Join(t.TempDir(), "avatar.jpg")
	require.NoError(t, os.WriteFile(file, []byte("\xff\xd8\xff\xe0 jpeg"), 0o600))
	h, err := New(&Options{File: file})
	require.NoError(t, err)
	assert.Equal(t, "image/jpeg", serve(t, h).Header().Get(echo.HeaderContentType))
}

func TestAvatarUnreadableFails(t *testing.T) {
	file := filepath.Join(t.TempDir(), "missing.png")
	h, err := New(&Options{File: file})
	assert.Nil(t, h)
	require.Error(t, err)
	assert.Contains(t, err.Error(), file)
}
