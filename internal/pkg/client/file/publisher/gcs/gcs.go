// Package gcs publishes the answer's images and files in a Cloud Storage bucket, each under its
// user, reached by a signed link.
//
// The app cannot attach files to a Chat message (media.upload needs a user's login), so a card
// shows them by link. The bucket stays private: the link is a V4 signed URL, signed by the IAM
// signBlob of the signer account (Workload Identity has no private key; the pod may impersonate
// it and it reads the bucket), valid for 7 days, the most V4 allows. The bucket's lifecycle
// deletes the objects in 7 days.
package gcs

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/file/publisher"
)

// Signing of the links.
const (
	// Host is the Cloud Storage host the links point to.
	Host = "storage.googleapis.com"
	// IAM is the service accounts API that signs.
	IAM = "https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts"
	// Algorithm is the V4 signing algorithm.
	Algorithm = "GOOG4-RSA-SHA256"
	// Expires is how long a link lasts, in seconds: 7 days.
	Expires = 7 * 24 * 3600
)

type service struct {
	api     google.API
	storage string
	iam     string
	folder  string
	signer  string
	now     func() time.Time
	newID   func() string
}

// New provides the publisher in o.Bucket for the tenant of command, signed by o.Signer(); nil
// (no publishing) when no account signs.
// @Provide(index=0)
func New(o *google.Options, command *entity.Command) (publisher.Publisher, error) {
	if o.Signer() == "" {
		return nil, nil
	}
	client, err := google.Client(context.Background(), "", google.CloudPlatform)
	if err != nil {
		return nil, err
	}
	return &service{api: google.API{Client: client, Timeout: o.Timeout}, storage: "https://" + Host, iam: IAM,
		folder: "/" + o.Bucket + "/" + command.Name, signer: o.Signer(), now: time.Now, newID: newID}, nil
}

func newID() string {
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return hex.EncodeToString(id)
}

// Image uploads png to <tenant>/<sha256(email)>/images/<id>.png and returns its signed link.
func (s *service) Image(ctx context.Context, user string, png []byte) (string, error) {
	return s.upload(ctx, google.UserFolder(s.folder, user)+"/images/"+google.Quote(s.newID())+".png", png, "image/png")
}

// File uploads the file to <tenant>/<sha256(email)>/files/<id>/<name> (the name stays the
// link's last part) and returns its signed link.
func (s *service) File(ctx context.Context, user, name string, content []byte) (string, error) {
	kind := mime.TypeByExtension(filepath.Ext(name))
	if kind == "" {
		kind = "application/octet-stream"
	}
	path := google.UserFolder(s.folder, user) + "/files/" + google.Quote(s.newID()) + "/" + google.Quote(name)
	return s.upload(ctx, path, content, kind)
}

func (s *service) upload(ctx context.Context, path string, content []byte, kind string) (string, error) {
	response, err := s.api.Do(ctx, http.MethodPut, s.storage+path, content, map[string]string{"Content-Type": kind})
	if err = check(response, err); err != nil {
		return "", err
	}
	return s.sign(ctx, path)
}

// sign returns the V4 signed GET link of path (Google guide: signing URLs manually).
func (s *service) sign(ctx context.Context, path string) (string, error) {
	moment := s.now().UTC()
	stamp := moment.Format("20060102T150405Z")
	scope := moment.Format("20060102") + "/auto/storage/goog4_request"
	params := url.Values{
		"X-Goog-Algorithm":     {Algorithm},
		"X-Goog-Credential":    {s.signer + "/" + scope},
		"X-Goog-Date":          {stamp},
		"X-Goog-Expires":       {strconv.Itoa(Expires)},
		"X-Goog-SignedHeaders": {"host"},
	}
	query := strings.ReplaceAll(params.Encode(), "+", "%20")
	canonical := strings.Join([]string{"GET", path, query, "host:" + Host + "\n", "host", "UNSIGNED-PAYLOAD"}, "\n")
	digest := sha256.Sum256([]byte(canonical))
	toSign := strings.Join([]string{Algorithm, stamp, scope, hex.EncodeToString(digest[:])}, "\n")
	body, _ := json.Marshal(map[string]string{"payload": base64.StdEncoding.EncodeToString([]byte(toSign))})
	response, err := s.api.Do(ctx, http.MethodPost, s.iam+"/"+s.signer+":signBlob", body, map[string]string{"Content-Type": "application/json"})
	if err = check(response, err); err != nil {
		return "", err
	}
	var signed struct {
		SignedBlob []byte `json:"signedBlob"`
	}
	if err := json.Unmarshal(response.Body, &signed); err != nil {
		return "", errors.NewInternal(err, "IAM: invalid signBlob answer")
	}
	return "https://" + Host + path + "?" + query + "&X-Goog-Signature=" + hex.EncodeToString(signed.SignedBlob), nil
}

func check(response google.Response, err error) error {
	if err != nil {
		return errors.NewInternal(err, "GCS unreachable")
	}
	if response.Status >= http.StatusBadRequest {
		return errors.Internalf("GCS: HTTP %d", response.Status)
	}
	return nil
}
