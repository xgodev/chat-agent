// Package google is what the Google Cloud clients share: their settings, the authenticated
// HTTP client of the pod (Workload Identity) and one call on a REST API.
package google

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"time"

	"golang.org/x/oauth2"
	googleoauth "golang.org/x/oauth2/google"
	"google.golang.org/api/impersonate"
)

// Scopes the bot asks for.
const (
	// ChatScope lets the Chat app post, edit and download attachments.
	ChatScope = "https://www.googleapis.com/auth/chat.bot"
	// CloudPlatform reaches Cloud Storage, Secret Manager and IAM.
	CloudPlatform = "https://www.googleapis.com/auth/cloud-platform"
)

// Options are the Google Cloud settings of the bot.
// @Config
type Options struct {
	ChatServiceAccount string        `default:"" desc:"service account of the chat app's project, impersonated for chat.bot; empty uses the pod's own account"`
	Audience           string        `default:"" desc:"the bot's endpoint URL, the audience of the chat's ID tokens"`
	Bucket             string        `default:"" desc:"Cloud Storage bucket of the conversations, the outbox and the answer files"`
	ImageSigner        string        `default:"" desc:"service account that signs the links of the answer files; empty uses ChatServiceAccount"`
	TokenProject       string        `default:"" desc:"Google Cloud project whose Secret Manager keeps the user tokens"`
	Timeout            time.Duration `default:"30s" desc:"how long one call to a Google API may take"`
}

// Signer returns the account that signs the file links.
func (o *Options) Signer() string {
	if o.ImageSigner != "" {
		return o.ImageSigner
	}
	return o.ChatServiceAccount
}

// Client returns an HTTP client with the pod's credentials for scope; with account, the pod
// impersonates it instead (chat.bot only works for an account of the Chat app's project).
func Client(ctx context.Context, account, scope string) (*http.Client, error) {
	if account == "" {
		return googleoauth.DefaultClient(ctx, scope)
	}
	source, err := impersonate.CredentialsTokenSource(ctx, impersonate.CredentialsConfig{
		TargetPrincipal: account, Scopes: []string{scope},
	})
	if err != nil {
		return nil, err
	}
	return oauth2.NewClient(ctx, source), nil
}

// API calls a Google REST API with Client, each call limited to Timeout.
type API struct {
	// Client sends the requests.
	Client *http.Client
	// Timeout limits each call.
	Timeout time.Duration
}

// Response is what a call returned.
type Response struct {
	// Status is the HTTP status.
	Status int
	// Header are the response headers.
	Header http.Header
	// Body is the response body.
	Body []byte
}

// Do sends method to url with body (nil for none) and header; the error is only for a call
// that got no response.
func (a API) Do(ctx context.Context, method, url string, body []byte, header map[string]string) (Response, error) {
	ctx, cancel := context.WithTimeout(ctx, a.Timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return Response{}, err
	}
	for key, value := range header {
		request.Header.Set(key, value)
	}
	response, err := a.Client.Do(request)
	if err != nil {
		return Response{}, err
	}
	defer func() { _ = response.Body.Close() }()
	content, err := io.ReadAll(response.Body)
	return Response{Status: response.StatusCode, Header: response.Header, Body: content}, err
}
