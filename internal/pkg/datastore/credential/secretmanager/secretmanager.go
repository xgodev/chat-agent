// Package secretmanager keeps the users' tokens in Google Cloud Secret Manager: one secret per
// user and kind, the token in its versions.
package secretmanager

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
)

// API is the Secret Manager REST API.
const API = "https://secretmanager.googleapis.com/v1"

// App labels the secrets and starts their names.
const App = "chat-agent"

type store struct {
	api    google.API
	base   string
	tenant string
}

// New provides the store in the Secret Manager of o.TokenProject for the tenant of command.
// @Provide(index=0)
func New(o *google.Options, command *entity.Command) (credential.Repository, error) {
	if o.TokenProject == "" {
		return nil, errors.NewNotValid(nil, "the secretmanager store needs a token project")
	}
	client, err := google.Client(context.Background(), "", google.CloudPlatform)
	if err != nil {
		return nil, err
	}
	return &store{api: google.API{Client: client, Timeout: o.Timeout},
		base: API + "/projects/" + o.TokenProject + "/secrets", tenant: command.Name}, nil
}

// secret returns chat-agent-<tenant>-user-<kind>-<sha256(email)[:32]>: tenants sharing a project
// never meet, and the hash of the lowercased email (Chat may send it with another case) reveals
// nobody.
func (s *store) secret(user, kind string) string {
	digest := sha256.Sum256([]byte(strings.ToLower(user)))
	return App + "-" + s.tenant + "-user-" + kind + "-" + hex.EncodeToString(digest[:])[:32]
}

// Get returns the latest saved kind token of user, a NotFound error when the secret does not
// exist.
func (s *store) Get(ctx context.Context, user, kind string) (string, error) {
	response, err := s.call(ctx, http.MethodGet, s.base+"/"+s.secret(user, kind)+"/versions/latest:access", nil, http.StatusNotFound)
	if err != nil {
		return "", err
	}
	if response.Status == http.StatusNotFound {
		return "", errors.NotFoundf("%s token", kind)
	}
	var access struct {
		Payload struct {
			Data []byte `json:"data"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(response.Body, &access); err != nil {
		return "", errors.NewServiceUnavailable(err, "Secret Manager: invalid answer")
	}
	return string(access.Payload.Data), nil
}

// Save creates the secret if missing, then adds token as its newest version. The token never
// reaches an error.
func (s *store) Save(ctx context.Context, user, kind, token string) error {
	secret := s.secret(user, kind)
	created, _ := json.Marshal(map[string]any{"replication": map[string]any{"automatic": map[string]any{}},
		"labels": map[string]string{"app": App, "tenant": s.tenant}})
	if _, err := s.call(ctx, http.MethodPost, s.base+"?"+url.Values{"secretId": {secret}}.Encode(), created, http.StatusConflict); err != nil {
		return err
	}
	version, _ := json.Marshal(map[string]any{"payload": map[string]any{"data": []byte(token)}})
	_, err := s.call(ctx, http.MethodPost, s.base+"/"+secret+":addVersion", version)
	return err
}

// call sends body; a ServiceUnavailable error when Secret Manager fails, unless the status is
// accepted.
func (s *store) call(ctx context.Context, method, address string, body []byte, accepted ...int) (google.Response, error) {
	response, err := s.api.Do(ctx, method, address, body, map[string]string{"Content-Type": "application/json"})
	if err != nil {
		return response, errors.NewServiceUnavailable(err, "Secret Manager unreachable")
	}
	if response.Status >= http.StatusBadRequest && !slices.Contains(accepted, response.Status) {
		return response, errors.ServiceUnavailablef("Secret Manager: HTTP %d", response.Status)
	}
	return response, nil
}
