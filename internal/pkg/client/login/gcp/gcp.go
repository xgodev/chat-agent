// Package gcp makes short-lived Google access tokens from a person's Google logins (Google
// Cloud and Gemini) and finds GKE clusters, for the credential proxy: the logins stay in the
// bot.
package gcp

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/xgodev/boost/model/errors"
	googleoauth "golang.org/x/oauth2/google"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/client/login/ai"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
)

// Options say where the logins are renewed and the clusters found.
// @Config
type Options struct {
	TokenURL     string        `default:"https://oauth2.googleapis.com/token" desc:"Google's token endpoint, the only one a person's Google login is sent to"`
	ContainerURL string        `default:"https://container.googleapis.com" desc:"the GKE API, where the clusters kubectl reaches through the bot are found"`
	Timeout      time.Duration `default:"30s" desc:"how long finding a cluster may take"`
}

// Provide provides the minters of the proxy: Google Cloud logins and, with the Gemini CLI's
// client, Gemini logins.
// @Provide(index=0)
func Provide(o *Options, gemini *ai.Options) proxy.Minters {
	return proxy.Minters{proxy.MintGCP: Minter(o.TokenURL), proxy.MintGemini: Gemini(o.TokenURL, gemini.GeminiClient, gemini.GeminiSecret)}
}

// ProvideClusters provides the proxy's GKE cluster finder.
// @Provide(index=0)
func ProvideClusters(o *Options) proxy.Clusters {
	return Clusters(o.ContainerURL, &http.Client{Timeout: o.Timeout})
}

// Minter returns the proxy's minter: credentials (the authorized_user JSON of `gcloud auth
// application-default login`) become a cloud-platform access token, always asked of tokenURL
// whatever token_uri the JSON names. A JSON that is no login is NotValid.
func Minter(tokenURL string) proxy.Minter {
	return func(ctx context.Context, credentials string) (proxy.Token, error) {
		var login map[string]any
		if err := json.Unmarshal([]byte(credentials), &login); err != nil {
			return proxy.Token{}, errors.NewNotValid(err, "the Google Cloud login is not JSON")
		}
		return mint(ctx, login, tokenURL)
	}
}

// Gemini returns the minter of Gemini logins (the oauth_creds.json of the Gemini CLI, made
// with the CLI's client, which client and secret name): its refresh token becomes an access
// token at tokenURL.
func Gemini(tokenURL, client, secret string) proxy.Minter {
	return func(ctx context.Context, credentials string) (proxy.Token, error) {
		var creds struct {
			Refresh string `json:"refresh_token"`
		}
		if err := json.Unmarshal([]byte(credentials), &creds); err != nil || creds.Refresh == "" {
			return proxy.Token{}, errors.NewNotValid(err, "the Gemini login has no refresh token")
		}
		return mint(ctx, map[string]any{"type": "authorized_user", "client_id": client,
			"client_secret": secret, "refresh_token": creds.Refresh}, tokenURL)
	}
}

// mint returns an access token of login, asked of tokenURL.
func mint(ctx context.Context, login map[string]any, tokenURL string) (proxy.Token, error) {
	login["token_uri"] = tokenURL
	fixed, _ := json.Marshal(login)
	found, err := googleoauth.CredentialsFromJSONWithType(ctx, fixed, googleoauth.AuthorizedUser, google.CloudPlatform)
	if err != nil {
		return proxy.Token{}, errors.NewNotValid(err, "the Google login cannot make tokens")
	}
	token, err := found.TokenSource.Token()
	if err != nil {
		return proxy.Token{}, errors.NewServiceUnavailable(err, "Google refused the login")
	}
	return proxy.Token{Value: token.AccessToken, Expiry: token.Expiry}, nil
}

// Clusters returns the proxy's cluster finder: the GKE API at base answers the cluster's
// endpoint and certificate authority, asked with the person's access token.
func Clusters(base string, client *http.Client) proxy.Clusters {
	return func(ctx context.Context, access, project, location, name string) (proxy.Cluster, error) {
		address := base + "/v1/projects/" + url.PathEscape(project) + "/locations/" + url.PathEscape(location) +
			"/clusters/" + url.PathEscape(name)
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return proxy.Cluster{}, errors.NewNotValid(err, "the cluster's name")
		}
		request.Header.Set("Authorization", "Bearer "+access)
		response, err := client.Do(request)
		if err != nil {
			return proxy.Cluster{}, errors.NewServiceUnavailable(err, "the GKE API did not answer")
		}
		defer func() { _ = response.Body.Close() }()
		switch {
		case response.StatusCode == http.StatusNotFound:
			return proxy.Cluster{}, errors.NewNotFound(nil, "no cluster "+name+" in "+project+"/"+location)
		case response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusUnauthorized:
			return proxy.Cluster{}, errors.NewForbidden(nil, "the person may not see cluster "+name)
		case response.StatusCode != http.StatusOK:
			return proxy.Cluster{}, errors.NewServiceUnavailable(nil, "the GKE API answered "+response.Status)
		}
		var cluster struct {
			Endpoint   string `json:"endpoint"`
			MasterAuth struct {
				CA string `json:"clusterCaCertificate"`
			} `json:"masterAuth"`
		}
		if err := json.NewDecoder(response.Body).Decode(&cluster); err != nil || cluster.Endpoint == "" {
			return proxy.Cluster{}, errors.NewServiceUnavailable(err, "the GKE API answered no endpoint")
		}
		pem, _ := base64.StdEncoding.DecodeString(cluster.MasterAuth.CA)
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return proxy.Cluster{}, errors.NewServiceUnavailable(nil, "the GKE API answered no certificate authority")
		}
		return proxy.Cluster{URL: "https://" + cluster.Endpoint, CA: pool}, nil
	}
}
