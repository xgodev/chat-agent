// Package web holds what the server of the web chat is built with: boost's usual plugins, every
// login method of boost (each off until its config turns it on) and the paths served without
// login.
package web

import (
	"context"
	"strings"

	"github.com/labstack/echo/v4"
	boostecho "github.com/xgodev/boost/factory/contrib/labstack/echo/v4"
	jwt "github.com/xgodev/boost/factory/contrib/labstack/echo/v4/plugins/contrib/golang-jwt/jwt/v5"
	"github.com/xgodev/boost/factory/contrib/labstack/echo/v4/plugins/extra/auth"
	"github.com/xgodev/boost/factory/contrib/labstack/echo/v4/plugins/extra/auth/apikey"
	"github.com/xgodev/boost/factory/contrib/labstack/echo/v4/plugins/extra/auth/header"
	"github.com/xgodev/boost/factory/contrib/labstack/echo/v4/plugins/extra/auth/oidc"
	"github.com/xgodev/boost/factory/contrib/labstack/echo/v4/plugins/extra/auth/password"
	"github.com/xgodev/boost/factory/contrib/labstack/echo/v4/plugins/extra/auth/saml"
	errorhandler "github.com/xgodev/boost/factory/contrib/labstack/echo/v4/plugins/extra/error_handler"
	"github.com/xgodev/boost/factory/contrib/labstack/echo/v4/plugins/local/extra/health"
	logger "github.com/xgodev/boost/factory/contrib/labstack/echo/v4/plugins/local/wrapper/log"
	"github.com/xgodev/boost/factory/contrib/labstack/echo/v4/plugins/native/recover"
	"github.com/xgodev/boost/factory/contrib/labstack/echo/v4/plugins/native/requestid"
	"github.com/xgodev/boost/model/identity"

	"github.com/xgodev/chat-agent/internal/app/chat-agent-web/rest/handler/page"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp/chat"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp/docs"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/mcp/learn"
)

// PublicMethod is the name of the chain entry that only lists the public paths.
const PublicMethod = "public"

// Public are the paths served without login: the page and its files, the health check, the
// avatar, the OAuth callback of /token, the webhook and the MCP door (both check their own
// Bearer token).
func Public() []string {
	paths := append([]string{}, page.Public...)
	return append(paths, "/healthz", "/bot.png", "/oauth/callback", "/webhook",
		"/mcp/"+chat.Name, "/mcp/"+learn.Name, "/mcp/"+docs.Name)
}

// Plugins provides the plugins of the web server, in order.
// @Provide(name=web, index=0)
func Plugins() []boostecho.Plugin {
	return []boostecho.Plugin{
		recover.Register,
		requestid.Register,
		logger.Register,
		errorhandler.Register,
		health.Register,
		Register,
		jwt.Register,
		apikey.Register,
		header.Register,
		password.Register,
		oidc.Register,
		saml.Register,
	}
}

// CredentialsMethod is the name of the chain entry that lets the agent reach the credential
// proxy.
const CredentialsMethod = "credentials"

// credentials is the route prefix of the credential proxy.
const credentials = "/credentials/"

// Register adds the public paths to the login chain of server, and the credential proxy's routes,
// whose paths vary (a git host's path) and which check their own Bearer token.
func Register(ctx context.Context, server *boostecho.Server) error {
	auth.Add(ctx, server, auth.Method{Name: PublicMethod, SkipPaths: Public()})
	auth.Add(ctx, server, auth.Method{Name: CredentialsMethod, Authenticate: proxied})
	return nil
}

// proxied lets a request of the credential proxy's routes through as the agent; any other
// request carries none of this method's credentials.
func proxied(c echo.Context) (*identity.Identity, error) {
	if !strings.HasPrefix(c.Path(), credentials) {
		return nil, nil
	}
	return &identity.Identity{Subject: "agent", Client: CredentialsMethod}, nil
}
