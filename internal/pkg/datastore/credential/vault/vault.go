// Package vault keeps the users' tokens on HashiCorp Vault's KV v2: one entry per user and kind.
package vault

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
)

// App starts the path of the entries.
const App = "chat-agent"

// Options are the Vault settings.
// @Config
type Options struct {
	Address   string        `default:"" desc:"Vault address, as https://vault:8200"`
	TokenFile string        `default:"" desc:"file with the Vault token, read on every call so the Vault Agent can renew it"`
	Mount     string        `default:"secret" desc:"mount of the KV v2 engine"`
	Namespace string        `default:"" desc:"Vault namespace, empty for none"`
	CAFile    string        `default:"" desc:"CA bundle that signs Vault's certificate, empty for the system ones"`
	Timeout   time.Duration `default:"30s" desc:"how long one call to Vault may take"`
}

type store struct {
	client    *http.Client
	base      string
	tokenFile string
	namespace string
}

// New provides the store at o.Address for the tenant of command.
// @Provide(index=0)
func New(o *Options, command *entity.Command) (credential.Repository, error) {
	if o.Address == "" || o.TokenFile == "" {
		return nil, errors.NewNotValid(nil, "the vault store needs an address and a token file")
	}
	client := &http.Client{Timeout: o.Timeout}
	if o.CAFile != "" {
		pem, err := os.ReadFile(o.CAFile)
		pool := x509.NewCertPool()
		if err != nil || !pool.AppendCertsFromPEM(pem) {
			return nil, errors.NotValidf("the vault CA file %s", o.CAFile)
		}
		client.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}
	}
	return &store{client: client, tokenFile: o.TokenFile, namespace: o.Namespace,
		base: strings.TrimRight(o.Address, "/") + "/v1/" + o.Mount + "/data/" + App + "/" + command.Name + "/user"}, nil
}

// Get returns the latest kind token of user at <mount>/chat-agent/<tenant>/user/<kind>/
// <sha256(email)[:32]>, a NotFound error when the entry does not exist.
func (s *store) Get(ctx context.Context, user, kind string) (string, error) {
	status, body, err := s.call(ctx, http.MethodGet, user, kind, nil)
	if err != nil {
		return "", err
	}
	if status == http.StatusNotFound {
		return "", errors.NotFoundf("%s token", kind)
	}
	var entry struct {
		Data struct {
			Data struct {
				Token string `json:"token"`
			} `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &entry); err != nil {
		return "", errors.NewServiceUnavailable(err, "Vault: invalid answer")
	}
	return entry.Data.Data.Token, nil
}

// Save writes token as the newest version of the user's entry. The token never reaches an error.
func (s *store) Save(ctx context.Context, user, kind, token string) error {
	body, _ := json.Marshal(map[string]any{"data": map[string]string{"token": token}})
	status, _, err := s.call(ctx, http.MethodPost, user, kind, body)
	if err == nil && status == http.StatusNotFound {
		err = errors.ServiceUnavailablef("Vault: HTTP %d", status)
	}
	return err
}

// call sends body to the entry; a ServiceUnavailable error when Vault fails (a missing entry
// is not).
func (s *store) call(ctx context.Context, method, user, kind string, body []byte) (int, []byte, error) {
	token, err := os.ReadFile(s.tokenFile)
	if err != nil {
		return 0, nil, errors.NewServiceUnavailable(err, "Vault: cannot read the token file")
	}
	digest := sha256.Sum256([]byte(strings.ToLower(user)))
	request, err := http.NewRequestWithContext(ctx, method, s.base+"/"+kind+"/"+hex.EncodeToString(digest[:])[:32], bytes.NewReader(body))
	if err != nil {
		return 0, nil, errors.NewServiceUnavailable(err, "Vault: bad request")
	}
	request.Header.Set("X-Vault-Token", strings.TrimSpace(string(token)))
	request.Header.Set("Content-Type", "application/json")
	if s.namespace != "" {
		request.Header.Set("X-Vault-Namespace", s.namespace)
	}
	response, err := s.client.Do(request)
	if err != nil {
		return 0, nil, errors.NewServiceUnavailable(err, "Vault unreachable")
	}
	defer func() { _ = response.Body.Close() }()
	content, _ := io.ReadAll(response.Body)
	if response.StatusCode >= http.StatusBadRequest && response.StatusCode != http.StatusNotFound {
		return 0, nil, errors.ServiceUnavailablef("Vault: HTTP %d", response.StatusCode)
	}
	return response.StatusCode, content, nil
}
