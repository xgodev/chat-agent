// Package gcp makes short-lived Google access tokens from a person's Google Cloud login, for
// the credential proxy: the login stays in the bot.
package gcp

import (
	"context"
	"encoding/json"

	"github.com/xgodev/boost/model/errors"
	googleoauth "golang.org/x/oauth2/google"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
)

// Options say where the logins are renewed.
// @Config
type Options struct {
	TokenURL string `default:"https://oauth2.googleapis.com/token" desc:"Google's token endpoint, the only one a person's Google Cloud login is sent to"`
}

// Provide provides the minter of the proxy.
// @Provide(index=0)
func Provide(o *Options) proxy.Minter {
	return Minter(o.TokenURL)
}

// Minter returns the proxy's minter: credentials (the authorized_user JSON of `gcloud auth application-default login`)
// become a cloud-platform access token, always asked of tokenURL whatever token_uri the JSON
// names. A JSON that is no login is NotValid.
func Minter(tokenURL string) proxy.Minter {
	return func(ctx context.Context, credentials string) (proxy.Token, error) {
		var login map[string]any
		if err := json.Unmarshal([]byte(credentials), &login); err != nil {
			return proxy.Token{}, errors.NewNotValid(err, "the Google Cloud login is not JSON")
		}
		login["token_uri"] = tokenURL
		fixed, _ := json.Marshal(login)
		found, err := googleoauth.CredentialsFromJSONWithType(ctx, fixed, googleoauth.AuthorizedUser, google.CloudPlatform)
		if err != nil {
			return proxy.Token{}, errors.NewNotValid(err, "the Google Cloud login cannot make tokens")
		}
		token, err := found.TokenSource.Token()
		if err != nil {
			return proxy.Token{}, errors.NewServiceUnavailable(err, "Google refused the Google Cloud login")
		}
		return proxy.Token{Value: token.AccessToken, Expiry: token.Expiry}, nil
	}
}
