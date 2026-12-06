// Package googletest helps the tests of the Google Cloud clients: fake credentials and a fake API.
package googletest

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
)

// account is a service account key file with a key nobody signs with in the tests.
const account = `{"type": "service_account", "project_id": "p", "private_key_id": "k",
	"private_key": "-----BEGIN PRIVATE KEY-----\nMII=\n-----END PRIVATE KEY-----\n",
	"client_email": "bot@p.iam.gserviceaccount.com", "client_id": "1",
	"token_uri": "https://oauth2.googleapis.com/token"}`

// Credentials points the default credentials at a fake service account key; with missing,
// at a file that does not exist, so the clients that impersonate fail.
func Credentials(t testing.TB, missing bool) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "key.json")
	if !missing {
		_ = os.WriteFile(path, []byte(account), 0o600)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", path)
}

// Call is one request the fake API got.
type Call struct {
	// Method and URL (path and query) of the request.
	Method, URL string
	// Header of the request.
	Header http.Header
	// Body of the request.
	Body string
}

// Reply is what the fake API answers.
type Reply struct {
	// Status is the HTTP status; zero is 200.
	Status int
	// Header are the response headers.
	Header map[string]string
	// Body is the response body.
	Body string
}

// API is a fake Google API that records the calls and answers with the replies in order,
// the last one again when they run out.
type API struct {
	// Server is the fake server.
	Server *httptest.Server
	// Calls are the requests it got.
	Calls []Call
	// Replies are its answers.
	Replies []Reply
}

// Serve starts a fake API answering with replies; it closes with the test.
func Serve(t testing.TB, replies ...Reply) *API {
	api := &API{Replies: replies}
	api.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		api.Calls = append(api.Calls, Call{Method: r.Method, URL: r.URL.RequestURI(), Header: r.Header, Body: string(body)})
		reply := Reply{}
		if len(api.Replies) > 0 {
			reply = api.Replies[0]
			if len(api.Replies) > 1 {
				api.Replies = api.Replies[1:]
			}
		}
		for key, value := range reply.Header {
			w.Header().Set(key, value)
		}
		if reply.Status != 0 {
			w.WriteHeader(reply.Status)
		}
		_, _ = io.WriteString(w, reply.Body)
	}))
	t.Cleanup(api.Server.Close)
	return api
}

// Client returns the google.API that reaches the fake one.
func (a *API) Client() google.API {
	return google.API{Client: a.Server.Client(), Timeout: time.Second}
}

// Down returns a google.API whose server is gone, so every call fails.
func Down(t testing.TB) google.API {
	api := Serve(t)
	api.Server.Close()
	return api.Client()
}
