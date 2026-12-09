package gcp

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/login/ai"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
)

// login is a Google Cloud login whose token_uri points elsewhere.
const login = `{"type": "authorized_user", "client_id": "c", "client_secret": "s", "refresh_token": "r",
	"token_uri": "http://elsewhere.example.com/token"}`

func TestMinters(t *testing.T) {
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
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "access-" + r.PostForm.Get("client_id"),
			"token_type": "Bearer", "expires_in": 3600})
	}))
	defer google.Close()
	minters := Provide(&Options{TokenURL: google.URL}, &ai.Options{GeminiClient: "gemini-client", GeminiSecret: "gemini-secret"})
	mint, gemini := minters[proxy.MintGCP], minters[proxy.MintGemini]

	token, err := mint(context.Background(), login)
	require.NoError(t, err)
	assert.Equal(t, "access-c", token.Value)
	assert.WithinDuration(t, time.Now().Add(time.Hour), token.Expiry, time.Minute)
	token, err = gemini(context.Background(), `{"access_token": "old", "refresh_token": "r"}`)
	require.NoError(t, err)
	assert.Equal(t, "access-gemini-client", token.Value)

	refused = true
	_, err = mint(context.Background(), login)
	assert.True(t, errors.IsServiceUnavailable(err))

	_, err = mint(context.Background(), "nope")
	assert.True(t, errors.IsNotValid(err))
	_, err = mint(context.Background(), `{"type": "service_account"}`)
	assert.True(t, errors.IsNotValid(err))
	_, err = gemini(context.Background(), `{"access_token": "old"}`)
	assert.True(t, errors.IsNotValid(err))
	_, err = gemini(context.Background(), "nope")
	assert.True(t, errors.IsNotValid(err))
}

func TestClusters(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	ca := base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	answers := map[string]func(w http.ResponseWriter){
		"ok": func(w http.ResponseWriter) {
			_, _ = w.Write([]byte(`{"endpoint": "10.0.0.1", "masterAuth": {"clusterCaCertificate": "` + ca + `"}}`))
		},
		"gone":      func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) },
		"denied":    func(w http.ResponseWriter) { w.WriteHeader(http.StatusForbidden) },
		"anonymous": func(w http.ResponseWriter) { w.WriteHeader(http.StatusUnauthorized) },
		"broken":    func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) },
		"empty":     func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{}`)) },
		"no-ca":     func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{"endpoint": "10.0.0.1"}`)) },
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/projects/p/locations/l/clusters/{name}", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer access", r.Header.Get("Authorization"))
		answers[r.PathValue("name")](w)
	})
	gke := httptest.NewServer(mux)
	defer gke.Close()
	find := ProvideClusters(&Options{ContainerURL: gke.URL, Timeout: time.Second})

	cluster, err := find(context.Background(), "access", "p", "l", "ok")
	require.NoError(t, err)
	assert.Equal(t, "https://10.0.0.1", cluster.URL)
	_, err = server.Certificate().Verify(x509Options(cluster))
	assert.NoError(t, err)

	for name, is := range map[string]func(error) bool{
		"gone": errors.IsNotFound, "denied": errors.IsForbidden, "anonymous": errors.IsForbidden,
		"broken": errors.IsServiceUnavailable, "empty": errors.IsServiceUnavailable, "no-ca": errors.IsServiceUnavailable,
	} {
		_, err = find(context.Background(), "access", "p", "l", name)
		assert.True(t, is(err), name)
	}

	_, err = Clusters("http://127.0.0.1:1", http.DefaultClient)(context.Background(), "access", "p", "l", "ok")
	assert.True(t, errors.IsServiceUnavailable(err))
	_, err = Clusters("::", http.DefaultClient)(context.Background(), "access", "p", "l", "ok")
	assert.True(t, errors.IsNotValid(err))
}

// x509Options verifies a certificate against the cluster's authority.
func x509Options(cluster proxy.Cluster) x509.VerifyOptions {
	return x509.VerifyOptions{Roots: cluster.CA}
}
