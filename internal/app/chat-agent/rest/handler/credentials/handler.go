// Package credentials serves /credentials, the bot's credential proxy for the agent's git,
// gcloud and kubectl: the person's logins stay in the bot.
package credentials

import (
	"crypto/tls"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/peer"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
)

// userOf returns the uid that opened the connection of a request: a question's token works
// only from its own user. Tests replace it.
var userOf = peer.Of

// bearer starts the Authorization header of the question's token.
const bearer = "Bearer "

// Handler answers the agent with the logins of its question.
type Handler struct {
	proxy *proxy.Proxy
}

// New provides the handler.
// @Provide(index=0)
func New(credentials *proxy.Proxy) *Handler {
	return &Handler{proxy: credentials}
}

// Git sends a git request to the host, with the person's token instead of the question's.
// Redirects to the host come back through the proxy.
// @REST(method=GET, path=/credentials/git/:host/*, app=chat-agent)
// @REST(method=POST, path=/credentials/git/:host/*, app=chat-agent)
// @REST(method=GET, path=/credentials/git/:host/*, server=web, app=chat-agent-web)
// @REST(method=POST, path=/credentials/git/:host/*, server=web, app=chat-agent-web)
func (h *Handler) Git(c echo.Context) error {
	upstream, err := h.proxy.Git(token(c), c.Param("host"), userOf(c.Request()))
	if err != nil {
		return detail(c, err)
	}
	rest := c.Param("*")
	base, _ := url.Parse(upstream.URL)
	local := strings.TrimSuffix(c.Request().URL.Path, rest)
	forward := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host, r.Out.URL.Path, r.Out.URL.RawPath = base.Scheme, base.Host, "/"+rest, ""
			r.Out.Host = ""
			r.Out.Header.Del(echo.HeaderAuthorization)
			r.Out.SetBasicAuth(upstream.User, upstream.Password)
		},
		ModifyResponse: func(response *http.Response) error {
			if location := response.Header.Get(echo.HeaderLocation); strings.HasPrefix(location, upstream.URL+"/") {
				response.Header.Set(echo.HeaderLocation, local+strings.TrimPrefix(location, upstream.URL+"/"))
			}
			return nil
		},
	}
	forward.ServeHTTP(c.Response(), c.Request())
	return nil
}

// GKE sends a kubectl request to a GKE cluster, with the person's Google access token instead
// of the question's token. Upgrades (exec, port-forward, logs -f) go through as they are.
// @REST(method=GET, path=/credentials/gke/:project/:location/:cluster/*, app=chat-agent)
// @REST(method=POST, path=/credentials/gke/:project/:location/:cluster/*, app=chat-agent)
// @REST(method=PUT, path=/credentials/gke/:project/:location/:cluster/*, app=chat-agent)
// @REST(method=PATCH, path=/credentials/gke/:project/:location/:cluster/*, app=chat-agent)
// @REST(method=DELETE, path=/credentials/gke/:project/:location/:cluster/*, app=chat-agent)
// @REST(method=GET, path=/credentials/gke/:project/:location/:cluster/*, server=web, app=chat-agent-web)
// @REST(method=POST, path=/credentials/gke/:project/:location/:cluster/*, server=web, app=chat-agent-web)
// @REST(method=PUT, path=/credentials/gke/:project/:location/:cluster/*, server=web, app=chat-agent-web)
// @REST(method=PATCH, path=/credentials/gke/:project/:location/:cluster/*, server=web, app=chat-agent-web)
// @REST(method=DELETE, path=/credentials/gke/:project/:location/:cluster/*, server=web, app=chat-agent-web)
func (h *Handler) GKE(c echo.Context) error {
	cluster, access, err := h.proxy.GKE(c.Request().Context(), token(c), userOf(c.Request()), c.Param("project"), c.Param("location"), c.Param("cluster"))
	if err != nil {
		return detail(c, err)
	}
	base, err := url.Parse(cluster.URL)
	if err != nil {
		return detail(c, errors.NewNotValid(err, "the cluster's address"))
	}
	rest := c.Param("*")
	forward := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host, r.Out.URL.Path, r.Out.URL.RawPath = base.Scheme, base.Host, "/"+rest, ""
			r.Out.Host = ""
			r.Out.Header.Set(echo.HeaderAuthorization, bearer+access)
		},
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: cluster.CA, MinVersion: tls.VersionTLS12}},
		ModifyResponse: func(response *http.Response) error {
			response.Header.Del("WWW-Authenticate")
			return nil
		},
	}
	forward.ServeHTTP(c.Response(), c.Request())
	return nil
}

// token is the question's token of the request.
func token(c echo.Context) string {
	authorization := c.Request().Header.Get(echo.HeaderAuthorization)
	if !strings.HasPrefix(authorization, bearer) {
		return ""
	}
	return strings.TrimPrefix(authorization, bearer)
}

// detail answers err with its status.
func detail(c echo.Context, err error) error {
	code := http.StatusBadGateway
	switch {
	case errors.IsUnauthorized(err):
		code = http.StatusUnauthorized
	case errors.IsForbidden(err):
		code = http.StatusForbidden
	case errors.IsNotFound(err):
		code = http.StatusNotFound
	case errors.IsNotValid(err):
		code = http.StatusBadRequest
	}
	return c.JSON(code, map[string]string{"detail": err.Error()})
}
