package proxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"
)

const value = "the-real-value"

// egress starts p's egress proxy and returns a client that goes through it and trusts p's
// authority.
func egress(t *testing.T, p *Proxy) *http.Client {
	server := httptest.NewServer(p.Egress())
	t.Cleanup(server.Close)
	address, _ := url.Parse(server.URL)
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM([]byte(p.CA()))
	transport := &http.Transport{Proxy: http.ProxyURL(address), TLSClientConfig: &tls.Config{RootCAs: pool}}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport}
}

// trusting is a transport that trusts upstream's certificate.
func trusting(upstream *httptest.Server) *http.Transport {
	return upstream.Client().Transport.(*http.Transport).Clone()
}

func TestEgressSwaps(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		assert.Equal(t, "/p/"+value, r.URL.Path)
		assert.Equal(t, "k="+value, r.URL.RawQuery)
		assert.Equal(t, "Bearer "+value, r.Header.Get("Authorization"))
		w.Header().Set("X-Echo", value)
		_, _ = w.Write([]byte("got " + string(body)))
	}))
	defer upstream.Close()
	p := New(Config{Transport: trusting(upstream)})
	agent, closer := p.Open(map[string]string{"KEY": value}, []Secret{{Env: "KEY", Hosts: []string{"127.0.0.1"}}}, ann)
	defer closer()
	standIn := agent["KEY"]
	client := egress(t, p)

	request, _ := http.NewRequest(http.MethodPost, upstream.URL+"/p/"+standIn+"?k="+standIn, strings.NewReader("body "+standIn))
	request.Header.Set("Authorization", "Bearer "+standIn)
	response, err := client.Do(request)
	require.NoError(t, err)
	body, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	assert.Equal(t, "got body "+value, strings.ReplaceAll(string(body), standIn, value), "the answer keeps the stand-in")
	assert.Equal(t, "got body "+standIn, string(body))
	assert.Equal(t, standIn, response.Header.Get("X-Echo"))

	// A body of unknown length (an upload) goes on as it is.
	request, _ = http.NewRequest(http.MethodPost, upstream.URL+"/p/"+standIn+"?k="+standIn,
		io.MultiReader(strings.NewReader("raw")))
	request.Header.Set("Authorization", "Bearer "+standIn)
	response, err = client.Do(request)
	require.NoError(t, err)
	body, _ = io.ReadAll(response.Body)
	_ = response.Body.Close()
	assert.Equal(t, "got raw", string(body))
}

func TestEgressFailures(t *testing.T) {
	upstream := httptest.NewTLSServer(http.NotFoundHandler())
	address := upstream.URL
	upstream.Close()
	p := New(Config{Mint: Minters{"broken": func(context.Context, string) (Token, error) {
		return Token{}, errors.New("refused")
	}}})
	agent, closer := p.Open(map[string]string{"KEY": value, "LOGIN": "l"}, []Secret{
		{Env: "KEY", Hosts: []string{"127.0.0.1"}},
		{Env: "LOGIN", Hosts: []string{"127.0.0.1"}, Mint: "broken"},
	}, ann)
	defer closer()
	client := egress(t, p)

	response, err := client.Get(address + "/?k=" + agent["LOGIN"])
	require.NoError(t, err)
	body, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	assert.Equal(t, http.StatusBadGateway, response.StatusCode)
	assert.Contains(t, string(body), "refused")

	response, err = client.Get(address + "/?k=" + agent["KEY"])
	require.NoError(t, err)
	_ = response.Body.Close()
	assert.Equal(t, http.StatusBadGateway, response.StatusCode, "the host is down")
}

func TestEgressTunnels(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("plain " + r.Header.Get("Authorization")))
	}))
	defer upstream.Close()
	p := New(Config{})
	server := httptest.NewServer(p.Egress())
	defer server.Close()
	address, _ := url.Parse(server.URL)
	transport := trusting(upstream)
	transport.Proxy = http.ProxyURL(address)
	defer transport.CloseIdleConnections()
	request, _ := http.NewRequest(http.MethodGet, upstream.URL, nil)
	request.Header.Set("Authorization", "x")
	response, err := (&http.Client{Transport: transport}).Do(request)
	require.NoError(t, err)
	body, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	assert.Equal(t, "plain x", string(body), "a host no credential is for is not opened")

	conn, err := net.Dial("tcp", address.Host)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	_, _ = conn.Write([]byte("CONNECT 127.0.0.1:1 HTTP/1.1\r\nHost: 127.0.0.1:1\r\n\r\n"))
	answer, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadGateway, answer.StatusCode)
}

// hijackless is a ResponseWriter whose hijack fails.
type hijackless struct{ *httptest.ResponseRecorder }

func (hijackless) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, errors.New("no")
}

func TestEgressRefuses(t *testing.T) {
	upstream := httptest.NewServer(http.NotFoundHandler())
	defer upstream.Close()
	host := strings.TrimPrefix(upstream.URL, "http://")
	p := New(Config{})
	handler := p.Egress()

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://example.com/", nil))
	assert.Equal(t, http.StatusMethodNotAllowed, w.Code)

	connect := httptest.NewRequest(http.MethodConnect, host, nil)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, connect)
	assert.Equal(t, http.StatusInternalServerError, w.Code)

	handler.ServeHTTP(hijackless{httptest.NewRecorder()}, connect)
	_, closer := p.Open(map[string]string{"KEY": value}, []Secret{{Env: "KEY", Hosts: []string{"127.0.0.1"}}}, ann)
	defer closer()
	handler.ServeHTTP(hijackless{httptest.NewRecorder()}, connect)
}

// failing is a writer that fails.
type failing struct{}

func (failing) Write([]byte) (int, error) { return 0, errors.New("gone") }

func TestCopySwapped(t *testing.T) {
	pairs := map[string]string{"secret": "[s]"}
	var out strings.Builder
	require.NoError(t, copySwapped(&out, iotest.OneByteReader(strings.NewReader("a secret and secret")), pairs))
	assert.Equal(t, "a [s] and [s]", out.String(), "a key split across reads is swapped")

	out.Reset()
	assert.EqualError(t, copySwapped(&out, iotest.TimeoutReader(iotest.OneByteReader(strings.NewReader("ab"))), nil), "timeout")
	assert.Equal(t, "a", out.String())

	assert.EqualError(t, copySwapped(failing{}, strings.NewReader("abcdefgh"), pairs), "gone")
	assert.EqualError(t, copySwapped(failing{}, strings.NewReader("ab"), pairs), "gone")

	recorder := httptest.NewRecorder()
	require.NoError(t, copySwapped(recorder, strings.NewReader("abcdefgh"), pairs))
	assert.True(t, recorder.Flushed)
}

func TestOneConn(t *testing.T) {
	client, server := net.Pipe()
	defer func() { _ = client.Close() }()
	l := &oneConn{conn: server, done: make(chan struct{})}
	assert.Equal(t, server.LocalAddr(), l.Addr())
	conn, err := l.Accept()
	require.NoError(t, err)
	require.NoError(t, conn.Close())
	_, err = l.Accept()
	assert.ErrorIs(t, err, net.ErrClosed)
	assert.NoError(t, l.Close())
	assert.NoError(t, (&oneConn{done: make(chan struct{})}).Close())
}

func TestLeaf(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a := newAuthority(now)
	named := a.leaf("api.example.com", now)
	assert.Equal(t, []string{"api.example.com"}, named.Leaf.DNSNames)
	assert.Same(t, named, a.leaf("api.example.com", now.Add(5*24*time.Hour)))
	assert.NotSame(t, named, a.leaf("api.example.com", now.Add(6*24*time.Hour+time.Minute)), "made again a day before it expires")
	ip := a.leaf("127.0.0.1", now)
	assert.Empty(t, ip.Leaf.DNSNames)
	assert.True(t, ip.Leaf.IPAddresses[0].Equal(net.ParseIP("127.0.0.1")))
	pool := x509.NewCertPool()
	pool.AddCert(a.cert)
	_, err := named.Leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "api.example.com", CurrentTime: now})
	assert.NoError(t, err)
}

func TestProvide(t *testing.T) {
	lc := fxtest.NewLifecycle(t)
	p := Provide(lc, &Options{URL: "http://bot/credentials", Egress: "127.0.0.1:0"}, Minters{}, nil)
	assert.Equal(t, "http://127.0.0.1:0", p.EgressURL)
	lc.RequireStart().RequireStop()

	lc = fxtest.NewLifecycle(t)
	Provide(lc, &Options{Egress: "no-such-address"}, nil, nil)
	assert.Error(t, lc.Start(context.Background()))
}

func TestEgressSwapsOnlyTheSendersStandIns(t *testing.T) {
	seen := make(chan string, 1)
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Get("Authorization")
	}))
	defer upstream.Close()
	p := New(Config{Transport: trusting(upstream)})
	_, closeAnn := p.Open(map[string]string{"KEY": "ann-value"}, []Secret{{Env: "KEY", Hosts: []string{"127.0.0.1"}}}, ann)
	defer closeAnn()
	bobEnv, closeBob := p.Open(map[string]string{"KEY": value}, []Secret{{Env: "KEY", Hosts: []string{"127.0.0.1"}}}, bob)
	defer closeBob()
	client := egress(t, p) // its connections come from ann's user (TestMain)

	request, _ := http.NewRequest(http.MethodGet, upstream.URL, nil)
	request.Header.Set("Authorization", "Bearer "+bobEnv["KEY"])
	response, err := client.Do(request)
	require.NoError(t, err)
	_ = response.Body.Close()
	assert.Equal(t, "Bearer "+bobEnv["KEY"], <-seen, "bob's stand-in sent by ann's user goes on as a stand-in")
}
