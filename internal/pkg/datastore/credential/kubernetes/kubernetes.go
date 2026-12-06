// Package kubernetes keeps the users' tokens in Kubernetes Secrets: one Secret per user and kind,
// in the cluster the pod runs in, with the pod's own account.
package kubernetes

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/credential"
)

// App labels the Secrets and starts their names.
const App = "chat-agent"

// MergePatch is the content type of the patch that replaces a token.
const MergePatch = "application/merge-patch+json"

// Options are the Kubernetes settings.
// @Config
type Options struct {
	Namespace string        `default:"" desc:"namespace of the token Secrets; empty is the pod's own"`
	Account   string        `default:"/var/run/secrets/kubernetes.io/serviceaccount" desc:"folder of the pod's account: token, ca.crt, namespace"`
	Timeout   time.Duration `default:"30s" desc:"how long one call to the Kubernetes API may take"`
}

type store struct {
	client    *http.Client
	secrets   string
	tokenFile string
	tenant    string
}

// New provides the store for the tenant of command, at the API in KUBERNETES_SERVICE_HOST and
// KUBERNETES_SERVICE_PORT (443 when empty).
// @Provide(index=0)
func New(o *Options, command *entity.Command) (credential.Repository, error) {
	host := os.Getenv("KUBERNETES_SERVICE_HOST")
	if host == "" {
		return nil, errors.NewNotValid(nil, "the kubernetes store runs in a pod: KUBERNETES_SERVICE_HOST is empty")
	}
	port := os.Getenv("KUBERNETES_SERVICE_PORT")
	if port == "" {
		port = "443"
	}
	namespace := o.Namespace
	if namespace == "" {
		content, err := os.ReadFile(filepath.Join(o.Account, "namespace"))
		if err != nil {
			return nil, errors.NewNotValid(err, "the kubernetes store needs a namespace: none set and no pod namespace file")
		}
		namespace = strings.TrimSpace(string(content))
	}
	pem, err := os.ReadFile(filepath.Join(o.Account, "ca.crt"))
	pool := x509.NewCertPool()
	if err != nil || !pool.AppendCertsFromPEM(pem) {
		return nil, errors.NotValidf("the pod's CA file in %s", o.Account)
	}
	client := &http.Client{Timeout: o.Timeout, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
	return &store{client: client, tokenFile: filepath.Join(o.Account, "token"), tenant: command.Name,
		secrets: "https://" + net.JoinHostPort(host, port) + "/api/v1/namespaces/" + namespace + "/secrets"}, nil
}

// name returns chat-agent-<sha256(tenant/kind/email)[:40]>: any tenant or kind fits the Secret
// naming rules and the name reveals nobody.
func (s *store) name(user, kind string) string {
	digest := sha256.Sum256([]byte(s.tenant + "/" + kind + "/" + strings.ToLower(user)))
	return App + "-" + hex.EncodeToString(digest[:])[:40]
}

// Get returns the kind token of user, a NotFound error when the Secret does not exist.
func (s *store) Get(ctx context.Context, user, kind string) (string, error) {
	status, body, err := s.call(ctx, http.MethodGet, s.secrets+"/"+s.name(user, kind), "", nil, http.StatusNotFound)
	if err != nil {
		return "", err
	}
	if status == http.StatusNotFound {
		return "", errors.NotFoundf("%s token", kind)
	}
	var secret struct {
		Data struct {
			Token []byte `json:"token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &secret); err != nil {
		return "", errors.NewServiceUnavailable(err, "Kubernetes: invalid answer")
	}
	return string(secret.Data.Token), nil
}

// Save creates the user's Secret, or replaces its token when it exists. The token never
// reaches an error.
func (s *store) Save(ctx context.Context, user, kind, token string) error {
	name := s.name(user, kind)
	data := map[string][]byte{"token": []byte(token)}
	created, _ := json.Marshal(map[string]any{"apiVersion": "v1", "kind": "Secret", "type": "Opaque",
		"metadata": map[string]any{"name": name, "labels": map[string]string{"app.kubernetes.io/managed-by": App},
			"annotations": map[string]string{App + "/tenant": s.tenant, App + "/kind": kind}},
		"data": data})
	status, _, err := s.call(ctx, http.MethodPost, s.secrets, "application/json", created, http.StatusConflict)
	if err != nil || status != http.StatusConflict {
		return err
	}
	patch, _ := json.Marshal(map[string]any{"data": data})
	_, _, err = s.call(ctx, http.MethodPatch, s.secrets+"/"+name, MergePatch, patch)
	return err
}

// call sends body with the pod's account token (read on every call: Kubernetes rotates it); a
// ServiceUnavailable error when the API fails, unless the status is accepted.
func (s *store) call(ctx context.Context, method, address, kind string, body []byte, accepted ...int) (int, []byte, error) {
	token, err := os.ReadFile(s.tokenFile)
	if err != nil {
		return 0, nil, errors.NewServiceUnavailable(err, "Kubernetes: cannot read the service account token")
	}
	request, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return 0, nil, errors.NewServiceUnavailable(err, "Kubernetes: bad request")
	}
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	if kind != "" {
		request.Header.Set("Content-Type", kind)
	}
	response, err := s.client.Do(request)
	if err != nil {
		return 0, nil, errors.NewServiceUnavailable(err, "Kubernetes unreachable")
	}
	defer func() { _ = response.Body.Close() }()
	content, _ := io.ReadAll(response.Body)
	if response.StatusCode >= http.StatusBadRequest && !slices.Contains(accepted, response.StatusCode) {
		return 0, nil, errors.ServiceUnavailablef("Kubernetes: HTTP %d", response.StatusCode)
	}
	return response.StatusCode, content, nil
}
