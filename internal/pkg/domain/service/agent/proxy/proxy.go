// Package proxy keeps the asking person's logins (git hosts, Google Cloud) in the bot while a
// question runs, so the agent user never gets their value.
//
// Open takes the logins out of the question's env and gives the agent, instead, a random token
// of that question and the settings that send git, gcloud and kubectl to the bot: git reaches
// each host through the bot (url.<proxy>/git/<host>/.insteadOf), which adds the person's token;
// gcloud and kubectl ask the bot for a short-lived access token made from the person's Google
// Cloud login, never its refresh token. The token exists only while its question runs.
package proxy

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"strconv"
	"sync"
	"time"

	"github.com/xgodev/boost/model/errors"
)

// GCPEnv is the env var of the person's Google Cloud login (the JSON that `gcloud auth
// application-default login` writes).
const GCPEnv = "CHAT_AGENT_GCP_CREDENTIALS"

// The env vars Open hands to the agent session for Google Cloud.
const (
	// URLEnv is where the agent reaches the proxy.
	URLEnv = "CHAT_AGENT_CREDENTIALS_URL"
	// TokenEnv is the question's token, sent as Authorization: Bearer.
	TokenEnv = "CHAT_AGENT_CREDENTIALS_TOKEN"
)

// The paths of the proxy, under its URL.
const (
	// GitPath starts the path of a git host: <GitPath>/<host name>/<path on the host>.
	GitPath = "/git/"
	// GCPTokenPath answers a Google access token, as text.
	GCPTokenPath = "/gcp/token"
	// GCPKubernetesPath answers a Google access token as a kubectl ExecCredential.
	GCPKubernetesPath = "/gcp/kubernetes"
)

// Host is a git host the proxy reaches with a person's token.
type Host struct {
	// Name is the host's segment in the proxy's path.
	Name string
	// URL is the host's address, without a trailing slash.
	URL string
	// User is the basic auth user that goes with the token.
	User string
	// Env is the env var of the person's token.
	Env string
}

// Hosts are the git hosts of the agent.
var Hosts = []Host{
	{Name: "gitlab", URL: "https://gitlab.com", User: "oauth2", Env: "GITLAB_TOKEN"},
	{Name: "bitbucket", URL: "https://bitbucket.org", User: "x-bitbucket-api-token-auth", Env: "BITBUCKET_TOKEN"},
}

// Token is a short-lived access token.
type Token struct {
	// Value is the token.
	Value string
	// Expiry is when it stops working.
	Expiry time.Time
}

// Minter makes an access token from a person's Google Cloud login.
type Minter func(ctx context.Context, credentials string) (Token, error)

// margin is how long before its expiry a kept access token is made again.
const margin = 5 * time.Minute

// grant is what one question may use: its person's tokens by host name and Google login.
type grant struct {
	git    map[string]string
	gcp    string
	mu     sync.Mutex
	access Token
}

// Proxy keeps the logins of the questions running now.
type Proxy struct {
	url   string
	hosts map[string]Host
	order []Host
	mint  Minter
	now   func() time.Time
	mu    sync.Mutex
	open  map[string]*grant
}

// New returns the proxy the agent reaches at url (http://127.0.0.1:<port>/credentials), making
// Google access tokens with mint and reaching hosts.
func New(url string, mint Minter, now func() time.Time, hosts ...Host) *Proxy {
	byName := make(map[string]Host, len(hosts))
	for _, host := range hosts {
		byName[host.Name] = host
	}
	return &Proxy{url: url, hosts: byName, order: hosts, mint: mint, now: now, open: map[string]*grant{}}
}

// Open takes the person's logins out of env and returns the env that makes the agent use them
// through the proxy, and the close that makes its token invalid. With no login, both do nothing.
func (p *Proxy) Open(env map[string]string) (map[string]string, func()) {
	g := &grant{git: map[string]string{}, gcp: env[GCPEnv]}
	delete(env, GCPEnv)
	for _, host := range p.order {
		if token, ok := env[host.Env]; ok {
			delete(env, host.Env)
			g.git[host.Name] = token
		}
	}
	if len(g.git) == 0 && g.gcp == "" {
		return map[string]string{}, func() {}
	}
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	token := base64.RawURLEncoding.EncodeToString(raw)
	p.mu.Lock()
	p.open[token] = g
	p.mu.Unlock()
	agent := map[string]string{}
	count := 0
	for _, host := range p.order {
		if _, ok := g.git[host.Name]; ok {
			agent["GIT_CONFIG_KEY_"+strconv.Itoa(count)] = "url." + p.url + GitPath + host.Name + "/.insteadOf"
			agent["GIT_CONFIG_VALUE_"+strconv.Itoa(count)] = host.URL + "/"
			count++
		}
	}
	if count > 0 {
		agent["GIT_CONFIG_KEY_"+strconv.Itoa(count)] = "http." + p.url + "/.extraHeader"
		agent["GIT_CONFIG_VALUE_"+strconv.Itoa(count)] = "Authorization: Bearer " + token
		agent["GIT_CONFIG_COUNT"] = strconv.Itoa(count + 1)
		agent["GIT_TERMINAL_PROMPT"] = "0"
	}
	if g.gcp != "" {
		agent[URLEnv] = p.url
		agent[TokenEnv] = token
	}
	return agent, func() {
		p.mu.Lock()
		delete(p.open, token)
		p.mu.Unlock()
	}
}

// Upstream is where a git request goes and the login it carries.
type Upstream struct {
	// URL is the host's address.
	URL string
	// User and Password are the basic auth of the request.
	User, Password string
}

// Git returns the upstream of host for the question of token: Unauthorized for a token of no
// running question, NotFound for a host the proxy does not reach and Forbidden for one whose
// token the person did not save.
func (p *Proxy) Git(token, host string) (Upstream, error) {
	g, err := p.grant(token)
	if err != nil {
		return Upstream{}, err
	}
	known, ok := p.hosts[host]
	if !ok {
		return Upstream{}, errors.NewNotFound(nil, "unknown host "+host)
	}
	password, ok := g.git[host]
	if !ok {
		return Upstream{}, errors.NewForbidden(nil, "no "+host+" token in this question")
	}
	return Upstream{URL: known.URL, User: known.User, Password: password}, nil
}

// Google returns an access token of the Google Cloud login of the question of token, kept until
// margin before it expires: Unauthorized for a token of no running question, Forbidden when the
// person saved no Google Cloud login, and the mint's error.
func (p *Proxy) Google(ctx context.Context, token string) (Token, error) {
	g, err := p.grant(token)
	if err != nil {
		return Token{}, err
	}
	if g.gcp == "" {
		return Token{}, errors.NewForbidden(nil, "no Google Cloud login in this question")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.access.Value != "" && p.now().Add(margin).Before(g.access.Expiry) {
		return g.access, nil
	}
	access, err := p.mint(ctx, g.gcp)
	if err != nil {
		return Token{}, err
	}
	g.access = access
	return access, nil
}

func (p *Proxy) grant(token string) (*grant, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	g, ok := p.open[token]
	if !ok {
		return nil, errors.NewUnauthorized(nil, "invalid token")
	}
	return g, nil
}
