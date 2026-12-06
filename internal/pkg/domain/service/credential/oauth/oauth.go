// Package oauth logs each person into the remote MCP servers the tenant declares (oauth kinds)
// with OAuth 2.1, through the bot's own callback, so the person never pastes anything.
//
// Each server must allow dynamic client registration with no secret
// (token_endpoint_auth_method none), PKCE S256 and the authorization_code and refresh_token
// grants.
package oauth

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
)

// Settings of the login.
const (
	// CallbackPath is where the person's browser comes back with the code.
	CallbackPath = "/oauth/callback"
	// LinkSeconds is how long a link lasts.
	LinkSeconds = 3600
	// RefreshMargin is how many seconds before it expires an access token is refreshed.
	RefreshMargin = 300
	// DefaultExpiry is how many seconds an access token lasts when the server does not say.
	DefaultExpiry = 3600
	// BotUser keeps the bot's own records in the credential store.
	BotUser = "chat-agent-bot"
	// StateKeyKind is the record of the key that signs the states.
	StateKeyKind = "oauth-state-key"
	// ClientName is the name the bot registers with.
	ClientName = "chat-agent"
)

// Options are the settings of the login.
// @Config
type Options struct {
	PublicURL string        `default:"" desc:"the bot's public URL, where the browser comes back after an OAuth login; empty turns the oauth kinds off"`
	Timeout   time.Duration `default:"30s" desc:"how long one call to an OAuth server may take"`
}

// Service makes the links, takes the callback and refreshes the tokens of every oauth kind,
// without pod state.
//
// The state of a link is the user, the kind, a nonce and an expiry, signed with a key kept in
// the store (made on first use), so any replica can take the callback. The PKCE verifier is
// derived from the key and the nonce, so it never shows in a URL. The client id of each server
// comes from a registration made once per process; it goes with the tokens, since a refresh
// must use the client that got them.
type Service struct {
	store    credential.Repository
	servers  map[string]entity.OAuthServer
	callback string
	client   *http.Client
	now      func() time.Time
	mu       sync.Mutex
	clients  map[string]string
	key      []byte
}

// Provide provides the login of the tenant's oauth kinds; nil without any or without a public
// URL.
// @Provide(index=0)
func Provide(store credential.Repository, command *entity.Command, o *Options) *Service {
	return New(store, command.Kinds(), o.PublicURL, &http.Client{Timeout: o.Timeout})
}

// New returns the login of the oauth kinds, the callback under publicURL; nil without any or
// without publicURL.
func New(store credential.Repository, kinds map[string]entity.CredentialKind, publicURL string, client *http.Client) *Service {
	servers := map[string]entity.OAuthServer{}
	for name, kind := range kinds {
		if kind.OAuth != nil {
			servers[name] = *kind.OAuth
		}
	}
	if len(servers) == 0 || publicURL == "" {
		return nil
	}
	return &Service{store: store, servers: servers, callback: strings.TrimRight(publicURL, "/") + CallbackPath,
		client: client, now: time.Now, clients: map[string]string{}}
}

// Link returns the authorization link of kind that only user completes, valid for LinkSeconds.
func (s *Service) Link(ctx context.Context, user, kind string) (string, error) {
	server := s.servers[kind]
	key, err := s.stateKey(ctx)
	if err != nil {
		return "", err
	}
	clientID, err := s.registered(ctx, kind)
	if err != nil {
		return "", err
	}
	nonce := encode(random(16))
	payload, _ := json.Marshal(map[string]any{"u": user, "k": kind, "n": nonce, "e": s.now().Unix() + LinkSeconds})
	state := encode(payload)
	state += "." + sign(key, state)
	challenge := sha256.Sum256([]byte(verifier(key, nonce)))
	query := url.Values{}
	for name, value := range server.Params {
		query.Set(name, value)
	}
	query.Set("response_type", "code")
	query.Set("client_id", clientID)
	query.Set("redirect_uri", s.callback)
	query.Set("state", state)
	query.Set("code_challenge", encode(challenge[:]))
	query.Set("code_challenge_method", "S256")
	if server.Resource != "" {
		query.Set("resource", server.Resource)
	}
	if server.Scope != "" {
		query.Set("scope", server.Scope)
	}
	return server.Authorize + "?" + query.Encode(), nil
}

// Complete trades the callback's code for tokens and saves them; it returns the user and the
// kind. A NotValid error for a forged or expired state; a ServiceUnavailable error when the
// server or the store fails, an Unauthorized one when the server refuses the code.
func (s *Service) Complete(ctx context.Context, code, state string) (string, string, error) {
	key, err := s.stateKey(ctx)
	if err != nil {
		return "", "", err
	}
	user, kind, nonce, err := s.check(key, state)
	if err != nil {
		return "", "", err
	}
	clientID, err := s.registered(ctx, kind)
	if err != nil {
		return "", "", err
	}
	form := s.form(kind, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {s.callback},
		"client_id": {clientID}, "code_verifier": {verifier(key, nonce)}})
	data, err := s.token(ctx, kind, form)
	if err == nil && data == nil {
		err = errors.Unauthorizedf("%s refused the authorization", kind)
	}
	if err != nil {
		return "", "", err
	}
	_, err = s.save(ctx, user, kind, clientID, data, "")
	return user, kind, err
}

// saved is what the store keeps of an oauth kind.
type saved struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresAt    int64  `json:"expires_at"`
	ClientID     string `json:"client_id"`
}

// AccessToken returns a valid access token of user for kind, refreshed when about to expire. A
// NotFound error when the user never authorized or the refresh is refused (expired or revoked):
// the user must authorize again.
func (s *Service) AccessToken(ctx context.Context, user, kind string) (string, error) {
	raw, err := s.store.Get(ctx, user, kind)
	if err != nil {
		return "", err
	}
	var login saved
	if err := json.Unmarshal([]byte(raw), &login); err != nil {
		return "", errors.NewServiceUnavailable(err, "invalid saved "+kind+" login")
	}
	if login.ExpiresAt-RefreshMargin > s.now().Unix() {
		return login.AccessToken, nil
	}
	data, err := s.refresh(ctx, kind, login)
	if err != nil {
		return "", err
	}
	return s.save(ctx, user, kind, login.ClientID, data, login.RefreshToken)
}

func (s *Service) refresh(ctx context.Context, kind string, login saved) (map[string]any, error) {
	if login.RefreshToken == "" {
		return nil, errors.NotFoundf("%s login expired", kind)
	}
	data, err := s.token(ctx, kind, s.form(kind, url.Values{"grant_type": {"refresh_token"},
		"refresh_token": {login.RefreshToken}, "client_id": {login.ClientID}}))
	if err == nil && data == nil {
		err = errors.NotFoundf("%s login refused", kind)
	}
	return data, err
}

// Wrap returns inner that hands a fresh access token for the oauth kinds: the store keeps the
// whole token answer, the agent only ever gets the access token.
func (s *Service) Wrap(inner credential.Repository) credential.Repository {
	return &store{inner: inner, oauth: s}
}

type store struct {
	inner credential.Repository
	oauth *Service
}

// Get returns the access token of an oauth kind; any other kind straight from the store.
func (w *store) Get(ctx context.Context, user, kind string) (string, error) {
	if _, ok := w.oauth.servers[kind]; ok {
		return w.oauth.AccessToken(ctx, user, kind)
	}
	return w.inner.Get(ctx, user, kind)
}

// Save stores token as it is.
func (w *store) Save(ctx context.Context, user, kind, token string) error {
	return w.inner.Save(ctx, user, kind, token)
}

func (s *Service) check(key []byte, state string) (string, string, string, error) {
	payload, signature, _ := strings.Cut(state, ".")
	if !hmac.Equal([]byte(signature), []byte(sign(key, payload))) {
		return "", "", "", errors.NewNotValid(nil, "invalid signature")
	}
	content, _ := base64.RawURLEncoding.DecodeString(payload)
	var data struct {
		User  string `json:"u"`
		Kind  string `json:"k"`
		Nonce string `json:"n"`
		Ends  int64  `json:"e"`
	}
	if err := json.Unmarshal(content, &data); err != nil {
		return "", "", "", errors.NewNotValid(err, "unreadable state")
	}
	if data.Ends < s.now().Unix() {
		return "", "", "", errors.NewNotValid(nil, "the link expired")
	}
	if _, ok := s.servers[data.Kind]; !ok {
		return "", "", "", errors.NewNotValid(nil, "unknown credential")
	}
	return data.User, data.Kind, data.Nonce, nil
}

// save stores the token answer (a refresh may not rotate the refresh token) and returns the
// access token.
func (s *Service) save(ctx context.Context, user, kind, clientID string, data map[string]any, oldRefresh string) (string, error) {
	login := saved{ClientID: clientID, RefreshToken: oldRefresh, ExpiresAt: s.now().Unix() + DefaultExpiry}
	login.AccessToken, _ = data["access_token"].(string)
	if refreshToken, _ := data["refresh_token"].(string); refreshToken != "" {
		login.RefreshToken = refreshToken
	}
	if seconds, ok := data["expires_in"].(float64); ok {
		login.ExpiresAt = s.now().Unix() + int64(seconds)
	}
	content, _ := json.Marshal(login)
	return login.AccessToken, s.store.Save(ctx, user, kind, string(content))
}

// form adds the server's resource to form.
func (s *Service) form(kind string, form url.Values) url.Values {
	if resource := s.servers[kind].Resource; resource != "" {
		form.Set("resource", resource)
	}
	return form
}

// token returns the token endpoint's answer; nil when it refuses the grant (4xx).
func (s *Service) token(ctx context.Context, kind string, form url.Values) (map[string]any, error) {
	status, body, err := s.post(ctx, s.servers[kind].Token, "application/x-www-form-urlencoded", []byte(form.Encode()))
	switch {
	case err != nil:
		return nil, err
	case status >= http.StatusInternalServerError:
		return nil, errors.ServiceUnavailablef("%s token endpoint: HTTP %d", kind, status)
	case status >= http.StatusBadRequest:
		return nil, nil
	}
	var data map[string]any
	if json.Unmarshal(body, &data) != nil || data["access_token"] == nil {
		return nil, errors.ServiceUnavailablef("%s token endpoint: answer without a token", kind)
	}
	return data, nil
}

// registered returns the client id of kind's server, registering the bot once per process.
func (s *Service) registered(ctx context.Context, kind string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id, ok := s.clients[kind]; ok {
		return id, nil
	}
	server := s.servers[kind]
	registration := map[string]any{"client_name": ClientName, "redirect_uris": []string{s.callback},
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
		"token_endpoint_auth_method": "none"}
	if server.Scope != "" {
		registration["scope"] = server.Scope
	}
	content, _ := json.Marshal(registration)
	status, body, err := s.post(ctx, server.Register, "application/json", content)
	if err == nil && status >= http.StatusBadRequest {
		err = errors.ServiceUnavailablef("%s client registration: HTTP %d", kind, status)
	}
	var answer struct {
		ClientID string `json:"client_id"`
	}
	if err == nil && (json.Unmarshal(body, &answer) != nil || answer.ClientID == "") {
		err = errors.ServiceUnavailablef("%s client registration: answer without a client id", kind)
	}
	if err != nil {
		return "", err
	}
	s.clients[kind] = answer.ClientID
	return answer.ClientID, nil
}

// stateKey returns the key that signs the states, shared by the replicas through the store:
// made on first use and read again after saving, so two replicas racing to make it end up with
// the same latest version.
func (s *Service) stateKey(ctx context.Context) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key != nil {
		return s.key, nil
	}
	key, err := s.store.Get(ctx, BotUser, StateKeyKind)
	if errors.IsNotFound(err) {
		if err = s.store.Save(ctx, BotUser, StateKeyKind, encode(random(32))); err == nil {
			key, err = s.store.Get(ctx, BotUser, StateKeyKind)
		}
	}
	if err != nil {
		return nil, err
	}
	s.key = []byte(key)
	return s.key, nil
}

func (s *Service) post(ctx context.Context, address, kind string, body []byte) (int, []byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return 0, nil, errors.NewServiceUnavailable(err, "bad OAuth endpoint")
	}
	request.Header.Set("Content-Type", kind)
	response, err := s.client.Do(request)
	if err != nil {
		return 0, nil, errors.NewServiceUnavailable(err, "OAuth server unreachable")
	}
	defer func() { _ = response.Body.Close() }()
	content, _ := io.ReadAll(response.Body)
	return response.StatusCode, content, nil
}

func random(size int) []byte {
	data := make([]byte, size)
	_, _ = rand.Read(data)
	return data
}

func encode(data []byte) string {
	return base64.RawURLEncoding.EncodeToString(data)
}

func sign(key []byte, payload string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payload))
	return encode(mac.Sum(nil))
}

func verifier(key []byte, nonce string) string {
	return sign(key, "pkce:"+nonce)
}
