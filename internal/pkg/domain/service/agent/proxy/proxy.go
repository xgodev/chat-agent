// Package proxy keeps every credential of the asking person in the bot while a question runs,
// so the agent user never gets a value: not in its env, not in a file, not in a tool's output.
//
// Open takes the credentials out of the question's env and gives the agent, for each one, a
// stand-in: a random string of that question, valid only while it runs. The agent's HTTPS goes
// through the bot's egress proxy (Egress), which swaps a stand-in for the real value only in a
// request to the hosts its credential is for, and swaps the value back in the answer. A login
// that renews (Google Cloud, Gemini) is turned into short-lived access tokens there; its
// refresh token never leaves the bot. git reaches each host through the bot
// (url.<proxy>/git/<host>/.insteadOf) and kubectl reaches GKE clusters through it
// (<proxy>/gke/<project>/<location>/<cluster>), both with a token of the question.
package proxy

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

// GCPEnv is the env var of the person's Google Cloud login (the JSON that `gcloud auth
// application-default login` writes). The agent gets, in it, the stand-in of an access token.
const GCPEnv = "CHAT_AGENT_GCP_CREDENTIALS"

// The env vars Open hands to the agent session.
const (
	// URLEnv is where the agent reaches the bot's credential paths (git, GKE).
	URLEnv = "CHAT_AGENT_CREDENTIALS_URL"
	// TokenEnv is the question's token, sent as Authorization: Bearer to URLEnv.
	TokenEnv = "CHAT_AGENT_CREDENTIALS_TOKEN"
	// CAEnv is the PEM certificate of the egress proxy's authority, which the agent trusts.
	CAEnv = "CHAT_AGENT_CA"
)

// The paths of the proxy, under its URL.
const (
	// GitPath starts the path of a git host: <GitPath>/<host name>/<path on the host>.
	GitPath = "/git/"
	// GKEPath starts the path of a GKE cluster: <GKEPath><project>/<location>/<cluster>/<path>.
	GKEPath = "/gke/"
)

// The logins the bot turns into short-lived access tokens.
const (
	// MintGCP is a Google Cloud login (authorized_user JSON).
	MintGCP = "gcp"
	// MintGemini is the Gemini CLI's login (its oauth_creds.json).
	MintGemini = "gemini"
)

// GoogleHosts are the hosts a Google login is sent to: Google's APIs.
var GoogleHosts = []string{".googleapis.com"}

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

// Minter makes an access token from a person's login.
type Minter func(ctx context.Context, login string) (Token, error)

// Minters are the minters by login kind (MintGCP, MintGemini).
type Minters map[string]Minter

// Cluster is where a GKE cluster answers.
type Cluster struct {
	// URL is the cluster's API address.
	URL string
	// CA is the cluster's certificate authority.
	CA *x509.CertPool
}

// Clusters finds a GKE cluster with a Google access token.
type Clusters func(ctx context.Context, access, project, location, name string) (Cluster, error)

// margin is how long before its expiry a kept access token is made again.
const margin = 5 * time.Minute

// Secret is a credential of the agent: the env var it comes in, the hosts it is sent to and,
// for a login, how it becomes access tokens.
type Secret struct {
	// Env is the env var of the credential.
	Env string
	// Hosts are the host names it is sent to; one starting with a dot is any host under it.
	// None: it never reaches the agent.
	Hosts []string
	// Mint is the login kind of a login that renews, empty for a value sent as it is.
	Mint string
	// Sample is how the value starts; the stand-in starts the same, for tools that check.
	Sample string
}

// stand is the value behind one stand-in.
type stand struct {
	user   int
	hosts  []string
	value  string
	login  string
	mint   Minter
	now    func() time.Time
	mu     sync.Mutex
	access Token
}

// resolve returns the value to send: the credential, or an access token of the login kept
// until margin before it expires.
func (s *stand) resolve(ctx context.Context) (string, error) {
	if s.mint == nil {
		return s.value, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.access.Value != "" && s.now().Add(margin).Before(s.access.Expiry) {
		return s.access.Value, nil
	}
	access, err := s.mint(ctx, s.login)
	if err != nil {
		return "", err
	}
	s.access = access
	return access.Value, nil
}

// known returns the value sent last, empty when none was: what an answer may echo.
func (s *stand) known() string {
	if s.mint == nil {
		return s.value
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.access.Value
}

// covers tells whether the credential is sent to host.
func (s *stand) covers(host string) bool {
	return covers(s.hosts, host)
}

func covers(hosts []string, host string) bool {
	host = strings.ToLower(host)
	for _, allowed := range hosts {
		allowed = strings.ToLower(allowed)
		if host == allowed || (strings.HasPrefix(allowed, ".") && strings.HasSuffix(host, allowed)) {
			return true
		}
	}
	return false
}

// grant is what one question may use.
type grant struct {
	user     int
	git      map[string]string
	gcp      *stand
	stands   []string
	mu       sync.Mutex
	clusters map[string]Cluster
}

// Config is how the proxy works.
type Config struct {
	// URL is where the agent reaches the credential paths (http://127.0.0.1:<port>/credentials).
	URL string
	// EgressURL is where the agent reaches the egress proxy (http://127.0.0.1:<port>).
	EgressURL string
	// Mint makes access tokens of the logins, by kind.
	Mint Minters
	// Clusters finds GKE clusters.
	Clusters Clusters
	// Transport sends the agent's requests on; nil is a transport of its own.
	Transport http.RoundTripper
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// Hosts are the git hosts.
	Hosts []Host
}

// Proxy keeps the credentials of the questions running now.
type Proxy struct {
	Config
	ca     *authority
	hosts  map[string]Host
	mu     sync.Mutex
	open   map[string]*grant
	stands map[string]*stand
}

// New returns the proxy of config, with an authority of its own made now.
func New(config Config) *Proxy {
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.Transport == nil {
		config.Transport = &http.Transport{ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 8, IdleConnTimeout: time.Minute}
	}
	byName := make(map[string]Host, len(config.Hosts))
	for _, host := range config.Hosts {
		byName[host.Name] = host
	}
	return &Proxy{Config: config, ca: newAuthority(config.Now()), hosts: byName,
		open: map[string]*grant{}, stands: map[string]*stand{}}
}

// CA returns the PEM certificate of the egress proxy's authority.
func (p *Proxy) CA() string {
	return string(p.ca.pem)
}

// Secrets returns the credentials of kinds and the hosts each one is sent to: an oauth kind's
// MCP server, Google's APIs for the Google logins, a git host's own host, else the hosts the
// kind names. A plain kind (no secret, like a project id) is left out: it stays in the env.
func (p *Proxy) Secrets(kinds map[string]entity.CredentialKind) []Secret {
	names := make([]string, 0, len(kinds))
	for name := range kinds {
		names = append(names, name)
	}
	sort.Strings(names)
	var secrets []Secret
	for _, name := range names {
		kind := kinds[name]
		if kind.Plain || kind.Env == "" {
			continue
		}
		secret := Secret{Env: kind.Env, Hosts: kind.Hosts, Sample: kind.Sample}
		switch {
		case kind.Env == GCPEnv:
			secret.Mint, secret.Hosts, secret.Sample = MintGCP, GoogleHosts, ""
		case name == MintGemini:
			secret.Mint, secret.Hosts, secret.Sample = MintGemini, GoogleHosts, ""
		case kind.OAuth != nil:
			if address, err := url.Parse(kind.OAuth.MCPURL); err == nil && address.Hostname() != "" {
				secret.Hosts = []string{address.Hostname()}
			}
		}
		for _, host := range p.Config.Hosts {
			if host.Env == kind.Env {
				address, _ := url.Parse(host.URL)
				secret.Hosts = []string{address.Hostname()}
			}
		}
		secrets = append(secrets, secret)
	}
	return secrets
}

// Open takes secrets out of env and returns the env that has the agent use them through the
// proxy, and the close that makes its stand-ins and token invalid. The stand-ins and the token
// work only from user, the uid the question runs as: another question that reads them cannot
// use them. A secret with no hosts is only taken out. With no secret in env, both do nothing.
func (p *Proxy) Open(env map[string]string, secrets []Secret, user int) (map[string]string, func()) {
	g := &grant{user: user, git: map[string]string{}, clusters: map[string]Cluster{}}
	agent := map[string]string{}
	stands := map[string]*stand{}
	for _, secret := range secrets {
		p.take(env, secret, g, agent, stands)
	}
	if len(g.git) == 0 && len(stands) == 0 {
		return agent, func() {}
	}
	token := random()
	p.mu.Lock()
	p.open[token] = g
	for standIn, s := range stands {
		p.stands[standIn] = s
	}
	p.mu.Unlock()
	if len(stands) > 0 {
		p.egressEnv(agent)
	}
	p.gitEnv(agent, g, token)
	if g.gcp != nil {
		agent[URLEnv] = p.URL
		agent[TokenEnv] = token
	}
	return agent, func() {
		p.mu.Lock()
		delete(p.open, token)
		for _, standIn := range g.stands {
			delete(p.stands, standIn)
		}
		p.mu.Unlock()
	}
}

// take moves secret out of env into g and stands, and puts its stand-in in agent.
func (p *Proxy) take(env map[string]string, secret Secret, g *grant, agent map[string]string,
	stands map[string]*stand) {
	value, ok := env[secret.Env]
	if !ok {
		return
	}
	delete(env, secret.Env)
	for _, host := range p.Config.Hosts {
		if host.Env == secret.Env {
			g.git[host.Name] = value
		}
	}
	if len(secret.Hosts) == 0 {
		return
	}
	s := &stand{user: g.user, hosts: secret.Hosts, value: value, now: p.Now}
	if secret.Mint != "" {
		s.value, s.login, s.mint = "", value, p.Mint[secret.Mint]
	}
	standIn := secret.Sample + "chatagent" + random()
	stands[standIn] = s
	g.stands = append(g.stands, standIn)
	agent[secret.Env] = standIn
	switch secret.Mint {
	case MintGCP:
		g.gcp = s
	case MintGemini:
		agent[secret.Env] = geminiLogin(standIn)
	}
}

// egressEnv has the agent's HTTPS go through the egress proxy and trust its CA.
func (p *Proxy) egressEnv(agent map[string]string) {
	for _, name := range []string{"HTTPS_PROXY", "https_proxy"} {
		agent[name] = p.EgressURL
	}
	for _, name := range []string{"NO_PROXY", "no_proxy"} {
		agent[name] = "127.0.0.1,localhost"
	}
	// Node's own fetch honors the proxy only when asked.
	agent["NODE_USE_ENV_PROXY"] = "1"
	agent[CAEnv] = p.CA()
}

// gitEnv has git reach the person's hosts through the bot with the question's token.
func (p *Proxy) gitEnv(agent map[string]string, g *grant, token string) {
	count := 0
	for _, host := range p.Config.Hosts {
		if _, ok := g.git[host.Name]; ok {
			agent["GIT_CONFIG_KEY_"+strconv.Itoa(count)] = "url." + p.URL + GitPath + host.Name + "/.insteadOf"
			agent["GIT_CONFIG_VALUE_"+strconv.Itoa(count)] = host.URL + "/"
			count++
		}
	}
	if count > 0 {
		agent["GIT_CONFIG_KEY_"+strconv.Itoa(count)] = "http." + p.URL + "/.extraHeader"
		agent["GIT_CONFIG_VALUE_"+strconv.Itoa(count)] = "Authorization: Bearer " + token
		agent["GIT_CONFIG_COUNT"] = strconv.Itoa(count + 1)
		agent["GIT_TERMINAL_PROMPT"] = "0"
	}
}

// geminiLogin is the Gemini CLI login the agent gets: the stand-in as an access token that
// does not expire, and no refresh token (the bot renews the real one).
func geminiLogin(standIn string) string {
	login, _ := json.Marshal(map[string]any{"access_token": standIn, "token_type": "Bearer",
		"expiry_date": int64(4102444800000)})
	return string(login)
}

// Upstream is where a request goes and the login it carries.
type Upstream struct {
	// URL is the host's address.
	URL string
	// User and Password are the basic auth of the request.
	User, Password string
}

// Git returns the upstream of host for the question of token, sent by user: Unauthorized for a
// token of no running question or of another user's question, NotFound for a host the proxy does not reach and Forbidden for one whose
// token the person did not save.
func (p *Proxy) Git(token, host string, user int) (Upstream, error) {
	g, err := p.grant(token, user)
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

// GKE returns the cluster of the question of token, sent by user, and a Google access token of
// its person: Unauthorized for a token of no running question or of another user's question, Forbidden when the person saved no Google
// Cloud login, and the mint's or the lookup's error. A cluster is looked up once per question.
func (p *Proxy) GKE(ctx context.Context, token string, user int, project, location, name string) (Cluster, string, error) {
	g, err := p.grant(token, user)
	if err != nil {
		return Cluster{}, "", err
	}
	if g.gcp == nil {
		return Cluster{}, "", errors.NewForbidden(nil, "no Google Cloud login in this question")
	}
	access, err := g.gcp.resolve(ctx)
	if err != nil {
		return Cluster{}, "", err
	}
	key := project + "/" + location + "/" + name
	g.mu.Lock()
	defer g.mu.Unlock()
	cluster, ok := g.clusters[key]
	if !ok {
		if cluster, err = p.Clusters(ctx, access, project, location, name); err != nil {
			return Cluster{}, "", err
		}
		g.clusters[key] = cluster
	}
	return cluster, access, nil
}

func (p *Proxy) grant(token string, user int) (*grant, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	g, ok := p.open[token]
	if !ok || g.user != user {
		return nil, errors.NewUnauthorized(nil, "invalid token")
	}
	return g, nil
}

// standsFor returns the stand-ins user may send to host now, by stand-in.
func (p *Proxy) standsFor(host string, user int) map[string]*stand {
	p.mu.Lock()
	defer p.mu.Unlock()
	found := map[string]*stand{}
	for standIn, s := range p.stands {
		if s.user == user && s.covers(host) {
			found[standIn] = s
		}
	}
	return found
}

func random() string {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	return base64.RawURLEncoding.EncodeToString(raw)
}
