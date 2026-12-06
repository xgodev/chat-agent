// Package gcs keeps what the bot posted outside an answer in a Cloud Storage bucket: one JSON
// list per chat space, read and deleted by the next question there. The bucket's lifecycle
// deletes what no question took in 7 days.
package gcs

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/outbox"
)

// Prefix is the folder of the outbox under the tenant.
const Prefix = "outbox"

type store struct {
	api  google.API
	base string
}

// New provides the outbox in o.Bucket for the tenant of command.
// @Provide(index=0)
func New(o *google.Options, command *entity.Command) (outbox.Repository, error) {
	client, err := google.Client(context.Background(), "", google.CloudPlatform)
	if err != nil {
		return nil, err
	}
	return &store{api: google.API{Client: client, Timeout: o.Timeout},
		base: google.Storage + "/" + o.Bucket + "/" + command.Name + "/" + Prefix}, nil
}

// Add appends text to what <tenant>/outbox/<space>.json already has.
func (s *store) Add(ctx context.Context, space, text string) error {
	sent, err := s.read(ctx, space)
	if err != nil {
		return err
	}
	content, _ := json.Marshal(append(sent, text))
	_, err = s.do(ctx, http.MethodPut, space, content, map[string]string{"Content-Type": "application/json"})
	return err
}

// Take returns what space has, deleting it; nothing kept means no delete.
func (s *store) Take(ctx context.Context, space string) ([]string, error) {
	sent, err := s.read(ctx, space)
	if err != nil || len(sent) == 0 {
		return sent, err
	}
	if _, err := s.do(ctx, http.MethodDelete, space, nil, nil); err != nil {
		return nil, err
	}
	return sent, nil
}

func (s *store) read(ctx context.Context, space string) ([]string, error) {
	response, err := s.do(ctx, http.MethodGet, space, nil, nil)
	if err != nil || response.Status == http.StatusNotFound {
		return nil, err
	}
	var sent []string
	if err := json.Unmarshal(response.Body, &sent); err != nil {
		return nil, errors.NewServiceUnavailable(err, "GCS: invalid outbox")
	}
	return sent, nil
}

// do calls the space's object; a ServiceUnavailable error when GCS fails (a missing object is
// not).
func (s *store) do(ctx context.Context, method, space string, body []byte, header map[string]string) (google.Response, error) {
	response, err := s.api.Do(ctx, method, s.base+"/"+google.Quote(space)+".json", body, header)
	if err != nil {
		return response, errors.NewServiceUnavailable(err, "GCS unreachable")
	}
	if response.Status >= http.StatusBadRequest && response.Status != http.StatusNotFound {
		return response, errors.ServiceUnavailablef("GCS: HTTP %d", response.Status)
	}
	return response, nil
}
