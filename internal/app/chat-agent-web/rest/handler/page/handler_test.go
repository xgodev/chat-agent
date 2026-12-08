package page

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"
)

func get(handler echo.HandlerFunc, file string) (*httptest.ResponseRecorder, error) {
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/", nil), rec)
	c.SetParamNames("file")
	c.SetParamValues(file)
	return rec, handler(c)
}

func TestIndex(t *testing.T) {
	rec, err := get(Index, "")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get(echo.HeaderContentType))
	assert.Equal(t, Policy, rec.Header().Get("Content-Security-Policy"))
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))
	assert.Contains(t, rec.Body.String(), "/static/web/app.js")
}

func TestStatic(t *testing.T) {
	for file, contentType := range map[string]string{"app.js": "text/javascript; charset=utf-8", "style.css": "text/css; charset=utf-8"} {
		rec, err := get(Static, file)
		require.NoError(t, err)
		assert.Equal(t, contentType, rec.Header().Get(echo.HeaderContentType), file)
	}
	for _, file := range []string{"nope.js", "../handler.go"} {
		_, err := get(Static, file)
		assert.True(t, errors.IsNotFound(err), file)
	}
}
