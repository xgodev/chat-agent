package gcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"
)

// login is a Google Cloud login whose token_uri points elsewhere.
const login = `{"type": "authorized_user", "client_id": "c", "client_secret": "s", "refresh_token": "r",
	"token_uri": "http://elsewhere.example.com/token"}`

func TestMinter(t *testing.T) {
	refused := false
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		assert.Equal(t, "r", r.PostForm.Get("refresh_token"))
		if refused {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error": "invalid_grant"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "access", "token_type": "Bearer", "expires_in": 3600})
	}))
	defer google.Close()
	mint := Provide(&Options{TokenURL: google.URL})

	token, err := mint(context.Background(), login)
	require.NoError(t, err)
	assert.Equal(t, "access", token.Value)
	assert.WithinDuration(t, time.Now().Add(time.Hour), token.Expiry, time.Minute)

	refused = true
	_, err = mint(context.Background(), login)
	assert.True(t, errors.IsServiceUnavailable(err))

	_, err = mint(context.Background(), "nope")
	assert.True(t, errors.IsNotValid(err))
	_, err = mint(context.Background(), `{"type": "service_account"}`)
	assert.True(t, errors.IsNotValid(err))
}
