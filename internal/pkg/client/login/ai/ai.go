// Package ai logs users into the AIs without a terminal: the user opens a link, logs in and
// pastes the code the page shows.
//
// These are the flows the CLIs run when they have no browser to call back to:
//
//   - Claude (`claude setup-token`): authorize on claude.com with code=true and the redirect
//     platform.claude.com/oauth/code/callback, which shows "<code>#<state>"; the token endpoint
//     gets JSON and, asked for a year, answers the long-lived token of scope user:inference.
//   - Gemini (the Gemini CLI with NO_BROWSER): Google authorize with the CLI's client,
//     access_type=offline and the redirect codeassist.google.com/authcode, which shows the code;
//     the token answer becomes the oauth_creds.json the CLI would write.
//
// Both use PKCE, with a verifier and a state of 32 random bytes, as the Claude CLI makes them
// (claude.com refuses a 16-byte state). The verifier and the state of the user's last link are
// kept in the credential store (kind login-<ai>) until the code comes back, so any replica
// takes it.
package ai

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/credential/login"
)

const (
	// LinkSeconds is how long a login link lasts.
	LinkSeconds = 3600
	// ReuseMargin is how many seconds a saved link must still have to be handed again, so a
	// second welcome does not break the link the user may have already opened.
	ReuseMargin = 600

	ClaudeAuthorize = "https://claude.com/cai/oauth/authorize"
	ClaudeToken     = "https://platform.claude.com/v1/oauth/token"
	ClaudeRedirect  = "https://platform.claude.com/oauth/code/callback"
	ClaudeClient    = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
	ClaudeScope     = "user:inference"
	// ClaudeExpires is one year, what `claude setup-token` asks for.
	ClaudeExpires = 31536000

	GoogleAuthorize = "https://accounts.google.com/o/oauth2/v2/auth"
	GoogleToken     = "https://oauth2.googleapis.com/token"
	GeminiRedirect  = "https://codeassist.google.com/authcode"
	GeminiScope     = "https://www.googleapis.com/auth/cloud-platform" +
		" https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/userinfo.profile"
)

// Options configures the AI logins.
// @Config
type Options struct {
	Timeout      time.Duration `default:"30s" desc:"how long one call to an AI's token endpoint may take"`
	GeminiClient string        `default:"" desc:"the OAuth client id of the Gemini CLI (an installed app); empty turns the Gemini login off"`
	GeminiSecret string        `default:"" desc:"the public OAuth client secret shipped inside the Gemini CLI"`
}

// Gemini is the OAuth client of the Gemini CLI, which the Gemini login acts as.
type Gemini struct {
	// Client is the client id.
	Client string
	// Secret is the client secret, public in an installed app.
	Secret string
}

// Provide provides the AI logins, keyed by the credential they save.
// @Provide(index=0)
func Provide(store credential.Repository, o *Options) map[string]login.Login {
	return New(store, Gemini{Client: o.GeminiClient, Secret: o.GeminiSecret}, &http.Client{Timeout: o.Timeout}, time.Now)
}

// New returns the Claude login on store and, when its client is set, the Gemini one.
func New(store credential.Repository, app Gemini, client *http.Client, now func() time.Time) map[string]login.Login {
	base := func(name, token string) flow {
		return flow{name: name, token: token, store: store, client: client, now: now}
	}
	claude := &claudeLogin{flow: base("claude", ClaudeToken)}
	claude.self = claude
	logins := map[string]login.Login{"claude": claude}
	if app.Client != "" {
		gemini := &geminiLogin{flow: base("gemini", GoogleToken), app: app}
		gemini.self = gemini
		logins["gemini"] = gemini
	}
	return logins
}

// pending is the link the user was last given.
type pending struct {
	Verifier string `json:"v"`
	State    string `json:"s"`
	Expires  int64  `json:"e"`
}

// provider is what changes between the AIs.
type provider interface {
	authorize(challenge, state string) string
	trade(ctx context.Context, code, verifier, state string) (string, error)
}

// flow keeps the pending link of each user and calls the provider's token endpoint.
type flow struct {
	name   string
	token  string
	store  credential.Repository
	client *http.Client
	now    func() time.Time
	self   provider
}

// Link returns the login link of user: the pending one while it lasts, else a new one.
func (f *flow) Link(ctx context.Context, user string) (string, error) {
	link, err := f.pending(ctx, user)
	if err != nil {
		return "", err
	}
	if link == nil || link.Expires-ReuseMargin < f.now().Unix() {
		link = &pending{Verifier: encode(random()), State: encode(random()), Expires: f.now().Unix() + LinkSeconds}
		content, _ := json.Marshal(link)
		if err := f.store.Save(ctx, user, f.kind(), string(content)); err != nil {
			return "", err
		}
	}
	digest := sha256.Sum256([]byte(link.Verifier))
	return f.self.authorize(encode(digest[:]), link.State), nil
}

// Exchange returns the credential to save for user from the pasted code.
func (f *flow) Exchange(ctx context.Context, user, code string) (string, error) {
	link, err := f.pending(ctx, user)
	if err != nil {
		return "", err
	}
	if link == nil || link.Expires < f.now().Unix() {
		return "", errors.Unauthorizedf("the link expired")
	}
	return f.self.trade(ctx, strings.TrimSpace(code), link.Verifier, link.State)
}

func (f *flow) kind() string {
	return "login-" + f.name
}

// pending returns the user's last link, nil when there is none or it is unreadable.
func (f *flow) pending(ctx context.Context, user string) (*pending, error) {
	raw, err := f.store.Get(ctx, user, f.kind())
	if errors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var link pending
	if json.Unmarshal([]byte(raw), &link) != nil {
		return nil, nil
	}
	return &link, nil
}

// post sends body to the token endpoint and returns its JSON answer.
func (f *flow) post(ctx context.Context, kind string, body []byte) (map[string]any, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, f.token, bytes.NewReader(body))
	if err != nil {
		return nil, errors.NewServiceUnavailable(err, "login "+f.name)
	}
	request.Header.Set("Content-Type", kind)
	response, err := f.client.Do(request)
	if err != nil {
		return nil, errors.NewServiceUnavailable(err, "login "+f.name)
	}
	defer func() { _ = response.Body.Close() }()
	content, _ := io.ReadAll(response.Body)
	switch {
	case response.StatusCode >= http.StatusInternalServerError:
		return nil, errors.ServiceUnavailablef("login %s: HTTP %d", f.name, response.StatusCode)
	case response.StatusCode >= http.StatusBadRequest:
		return nil, errors.Unauthorizedf("the code was not accepted (already used or incomplete)")
	}
	var answer map[string]any
	if json.Unmarshal(content, &answer) != nil {
		return nil, errors.ServiceUnavailablef("login %s: the answer is not JSON", f.name)
	}
	if token, _ := answer["access_token"].(string); token == "" {
		return nil, errors.ServiceUnavailablef("login %s: answer without a token", f.name)
	}
	return answer, nil
}

// claudeLogin saves the long-lived OAuth token of the Claude subscription.
type claudeLogin struct{ flow }

func (*claudeLogin) authorize(challenge, state string) string {
	return ClaudeAuthorize + "?" + url.Values{"code": {"true"}, "client_id": {ClaudeClient}, "response_type": {"code"},
		"redirect_uri": {ClaudeRedirect}, "scope": {ClaudeScope}, "code_challenge": {challenge},
		"code_challenge_method": {"S256"}, "state": {state}}.Encode()
}

// trade checks the state of the pasted "<code>#<state>" against the link's.
func (c *claudeLogin) trade(ctx context.Context, code, verifier, state string) (string, error) {
	value, pasted, _ := strings.Cut(code, "#")
	if value == "" || pasted != state {
		return "", errors.Unauthorizedf("this code is not from your latest link")
	}
	body, _ := json.Marshal(map[string]any{"grant_type": "authorization_code", "code": value,
		"redirect_uri": ClaudeRedirect, "client_id": ClaudeClient, "code_verifier": verifier, "state": state,
		"expires_in": ClaudeExpires})
	answer, err := c.post(ctx, "application/json", body)
	if err != nil {
		return "", err
	}
	return answer["access_token"].(string), nil
}

// geminiLogin saves the Gemini CLI's oauth_creds.json of the user's Google account.
type geminiLogin struct {
	flow
	app Gemini
}

func (g *geminiLogin) authorize(challenge, state string) string {
	return GoogleAuthorize + "?" + url.Values{"client_id": {g.app.Client}, "redirect_uri": {GeminiRedirect},
		"response_type": {"code"}, "access_type": {"offline"}, "prompt": {"consent"}, "scope": {GeminiScope},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "state": {state}}.Encode()
}

// trade ignores the state: the page shows only the code.
func (g *geminiLogin) trade(ctx context.Context, code, verifier, _ string) (string, error) {
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {GeminiRedirect},
		"client_id": {g.app.Client}, "client_secret": {g.app.Secret}, "code_verifier": {verifier}}
	answer, err := g.post(ctx, "application/x-www-form-urlencoded", []byte(form.Encode()))
	if err != nil {
		return "", err
	}
	refresh, _ := answer["refresh_token"].(string)
	if refresh == "" {
		return "", errors.Unauthorizedf("Google did not return the whole login")
	}
	expires := 3600.0
	switch value := answer["expires_in"].(type) {
	case float64:
		expires = value
	case string:
		if parsed, err := json.Number(value).Float64(); err == nil {
			expires = parsed
		}
	}
	creds := map[string]any{"access_token": answer["access_token"], "refresh_token": refresh,
		"scope": or(answer["scope"], GeminiScope), "token_type": or(answer["token_type"], "Bearer"),
		"expiry_date": g.now().Add(time.Duration(expires * float64(time.Second))).UnixMilli()}
	if id, _ := answer["id_token"].(string); id != "" {
		creds["id_token"] = id
	}
	content, _ := json.Marshal(creds)
	return string(content), nil
}

func or(value any, fallback string) any {
	if text, _ := value.(string); text != "" {
		return text
	}
	return fallback
}

func random() []byte {
	data := make([]byte, 32)
	_, _ = rand.Read(data)
	return data
}

func encode(data []byte) string {
	return base64.RawURLEncoding.EncodeToString(data)
}
