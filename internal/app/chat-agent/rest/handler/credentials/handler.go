// Package credentials serves /credentials, the bot's credential proxy for the agent's git,
// gcloud and kubectl: the person's logins stay in the bot.
package credentials

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
)

// bearer starts the Authorization header of the question's token.
const bearer = "Bearer "

// execCredential is the kubectl client authentication version of the answer: the one the
// kubeconfig of `gcloud container clusters get-credentials` names.
const execCredential = "client.authentication.k8s.io/v1beta1"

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
	upstream, err := h.proxy.Git(token(c), c.Param("host"))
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

// Token answers a Google access token of the person, as text (gcloud's access token file).
// @REST(method=GET, path=/credentials/gcp/token, app=chat-agent)
// @REST(method=GET, path=/credentials/gcp/token, server=web, app=chat-agent-web)
func (h *Handler) Token(c echo.Context) error {
	access, err := h.proxy.Google(c.Request().Context(), token(c))
	if err != nil {
		return detail(c, err)
	}
	return c.String(http.StatusOK, access.Value)
}

// Kubernetes answers a Google access token of the person as a kubectl ExecCredential (the
// answer of gke-gcloud-auth-plugin).
// @REST(method=GET, path=/credentials/gcp/kubernetes, app=chat-agent)
// @REST(method=GET, path=/credentials/gcp/kubernetes, server=web, app=chat-agent-web)
func (h *Handler) Kubernetes(c echo.Context) error {
	access, err := h.proxy.Google(c.Request().Context(), token(c))
	if err != nil {
		return detail(c, err)
	}
	return c.JSON(http.StatusOK, map[string]any{
		"apiVersion": execCredential,
		"kind":       "ExecCredential",
		"status": map[string]string{
			"token":               access.Value,
			"expirationTimestamp": access.Expiry.UTC().Format(time.RFC3339),
		},
	})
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
