package proxy

import (
	"bytes"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/peer"
)

// userOf returns the uid that opened the connection of a request; tests replace it.
var userOf = peer.Of

// maxSwapBody is the biggest request body the egress proxy reads to swap stand-ins; a bigger
// one (an upload) goes on as it is.
const maxSwapBody = 32 << 20

// dialTimeout is how long reaching a host may take.
const dialTimeout = 30 * time.Second

// Egress returns the handler of the agent's HTTPS proxy (HTTPS_PROXY). A CONNECT to a host a
// credential of the question of the connecting user (peer.Of) is for is opened: the proxy shows a certificate of its own
// authority, swaps the stand-ins for the values in the request and the values back for the
// stand-ins in the answer. A CONNECT to any other host is tunneled as it is.
func (p *Proxy) Egress() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "only CONNECT", http.StatusMethodNotAllowed)
			return
		}
		host, user := r.URL.Hostname(), userOf(r)
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "no hijack", http.StatusInternalServerError)
			return
		}
		if len(p.standsFor(host, user)) == 0 {
			p.tunnel(w, hijacker, r.Host)
			return
		}
		client, _, err := hijacker.Hijack()
		if err != nil {
			return
		}
		_, _ = client.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
		secure := tls.Server(client, &tls.Config{
			MinVersion: tls.VersionTLS12,
			NextProtos: []string{"http/1.1"},
			GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
				return p.ca.leaf(host, p.Now()), nil
			},
		})
		listener := &oneConn{conn: secure, done: make(chan struct{})}
		server := &http.Server{Handler: p.forward(r.Host, user), ReadHeaderTimeout: dialTimeout}
		_ = server.Serve(listener)
	})
}

// tunnel joins the agent and address as they are.
func (p *Proxy) tunnel(w http.ResponseWriter, hijacker http.Hijacker, address string) {
	upstream, err := net.DialTimeout("tcp", address, dialTimeout)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	client, _, err := hijacker.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
	_, _ = client.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
	var wait sync.WaitGroup
	wait.Add(2)
	pipe := func(to, from net.Conn) {
		defer wait.Done()
		_, _ = io.Copy(to, from)
		_ = to.Close()
	}
	go pipe(upstream, client)
	go pipe(client, upstream)
	wait.Wait()
}

// forward sends a request the agent made to address on, with the stand-ins of user swapped.
func (p *Proxy) forward(address string, user int) http.Handler {
	host, _, _ := net.SplitHostPort(address)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stands := p.standsFor(host, user)
		var body []byte
		swapBody := r.ContentLength >= 0 && r.ContentLength <= maxSwapBody
		if swapBody {
			body, _ = io.ReadAll(r.Body)
		}
		head := r.URL.RequestURI() + "\n" + headerText(r.Header)
		toValue := map[string]string{}
		for standIn, s := range stands {
			if !strings.Contains(head, standIn) && !bytes.Contains(body, []byte(standIn)) {
				continue
			}
			value, err := s.resolve(r.Context())
			if err != nil {
				http.Error(w, "the credential could not be used: "+err.Error(), http.StatusBadGateway)
				return
			}
			toValue[standIn] = value
		}
		out := r.Clone(r.Context())
		out.RequestURI = ""
		out.URL.Scheme, out.URL.Host = "https", address
		out.Host = r.Host
		out.URL.Path, out.URL.RawPath = swap(r.URL.Path, toValue), ""
		out.URL.RawQuery = swap(r.URL.RawQuery, toValue)
		for name, values := range out.Header {
			for i, value := range values {
				values[i] = swap(value, toValue)
			}
			out.Header[name] = values
		}
		if swapBody {
			body = []byte(swap(string(body), toValue))
			out.Body, out.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
		}
		response, err := p.Transport.RoundTrip(out)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer func() { _ = response.Body.Close() }()
		// The answer may echo a value sent now or before: it goes back as its stand-in.
		toStand := map[string]string{}
		for standIn, s := range stands {
			if value := s.known(); value != "" {
				toStand[value] = standIn
			}
		}
		for name, values := range response.Header {
			for _, value := range values {
				w.Header().Add(name, swap(value, toStand))
			}
		}
		w.Header().Del("Content-Length")
		w.WriteHeader(response.StatusCode)
		_ = copySwapped(w, response.Body, toStand)
	})
}

// headerText is every header value, one per line.
func headerText(header http.Header) string {
	var text strings.Builder
	for _, values := range header {
		for _, value := range values {
			text.WriteString(value + "\n")
		}
	}
	return text.String()
}

// swap replaces each key of pairs in text by its value.
func swap(text string, pairs map[string]string) string {
	for from, to := range pairs {
		text = strings.ReplaceAll(text, from, to)
	}
	return text
}

// copySwapped copies from to w as it comes (a stream of events stays a stream), with each key
// of pairs replaced by its value, even across reads: it holds back the last bytes that may
// start a key.
func copySwapped(w io.Writer, from io.Reader, pairs map[string]string) error {
	keep := 0
	for key := range pairs {
		keep = max(keep, len(key)-1)
	}
	flusher, _ := w.(http.Flusher)
	var pending []byte
	chunk := make([]byte, 32<<10)
	for {
		n, err := from.Read(chunk)
		if n > 0 {
			pending = []byte(swap(string(append(pending, chunk[:n]...)), pairs))
			if cut := len(pending) - keep; cut > 0 {
				if _, werr := w.Write(pending[:cut]); werr != nil {
					return werr
				}
				pending = append([]byte{}, pending[cut:]...)
				if flusher != nil {
					flusher.Flush()
				}
			}
		}
		if err != nil {
			_, werr := w.Write(pending)
			if err == io.EOF {
				err = nil
			}
			if werr != nil {
				return werr
			}
			return err
		}
	}
}

// oneConn is a listener of one connection: Accept gives it once, then waits for it to close.
type oneConn struct {
	conn net.Conn
	once sync.Once
	done chan struct{}
	used bool
}

func (l *oneConn) Accept() (net.Conn, error) {
	if !l.used {
		l.used = true
		return &closing{Conn: l.conn, close: func() { l.once.Do(func() { close(l.done) }) }}, nil
	}
	<-l.done
	return nil, net.ErrClosed
}

func (l *oneConn) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *oneConn) Addr() net.Addr {
	return l.conn.LocalAddr()
}

// closing tells its listener when it closes.
type closing struct {
	net.Conn
	close func()
}

func (c *closing) Close() error {
	err := c.Conn.Close()
	c.close()
	return err
}
