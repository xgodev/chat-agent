// Package gcs keeps the users' subjects in a Cloud Storage bucket: one object per user and
// subject, with the transcript.
//
// Only the bot process (the pod's account) reaches the bucket; the agent user gets the
// transcript through the answerer's handoff folder. The bucket's lifecycle deletes objects 7
// days after the last save.
package gcs

import (
	"context"
	"net/http"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/repository/conversation"
)

// Metadata headers of an object.
const (
	// SessionHeader holds the session id.
	SessionHeader = "x-goog-meta-session"
	// IAHeader holds the AI of the transcript; history saved before /ia has none and is the
	// default AI's.
	IAHeader = "x-goog-meta-ia"
)

type store struct {
	api  google.API
	base string
}

// New provides the store in o.Bucket for the tenant of command.
// @Provide(index=0)
func New(o *google.Options, command *entity.Command) (conversation.Repository, error) {
	client, err := google.Client(context.Background(), "", google.CloudPlatform)
	if err != nil {
		return nil, err
	}
	return &store{api: google.API{Client: client, Timeout: o.Timeout}, base: google.Storage + "/" + o.Bucket + "/" + command.Name}, nil
}

// Load returns the subject saved in <tenant>/<sha256(email)>/<subject>.jsonl, a NotFound error
// when the object does not exist (or expired).
func (s *store) Load(ctx context.Context, user, subject string) (*entity.Saved, error) {
	response, err := s.do(ctx, http.MethodGet, user, subject, nil, nil)
	if err != nil {
		return nil, err
	}
	if response.Status == http.StatusNotFound {
		return nil, errors.NotFoundf("subject %s", subject)
	}
	id := response.Header.Get(SessionHeader)
	if id == "" {
		return nil, errors.ServiceUnavailablef("GCS: object without a session id")
	}
	updated, err := http.ParseTime(response.Header.Get("Last-Modified"))
	if err != nil {
		return nil, errors.NewServiceUnavailable(err, "GCS: object without Last-Modified")
	}
	ia := response.Header.Get(IAHeader)
	if ia == "" {
		ia = entity.DefaultIA
	}
	return &entity.Saved{Session: entity.Session{ID: id, Transcript: response.Body, IA: ia}, Updated: updated.UTC()}, nil
}

// Save writes the transcript of session over the subject's object.
func (s *store) Save(ctx context.Context, user, subject string, session entity.Session) error {
	if session.Transcript == nil {
		return errors.NotValidf("session without a transcript")
	}
	_, err := s.do(ctx, http.MethodPut, user, subject, session.Transcript, map[string]string{
		"Content-Type": "application/x-ndjson", SessionHeader: session.ID, IAHeader: session.IA})
	return err
}

// Drop deletes the subject's object; one already gone is fine.
func (s *store) Drop(ctx context.Context, user, subject string) error {
	_, err := s.do(ctx, http.MethodDelete, user, subject, nil, nil)
	return err
}

// do calls the object; a ServiceUnavailable error when GCS fails (a missing object is not).
func (s *store) do(ctx context.Context, method, user, subject string, body []byte, header map[string]string) (google.Response, error) {
	address := google.UserFolder(s.base, user) + "/" + google.Quote(subject) + ".jsonl"
	response, err := s.api.Do(ctx, method, address, body, header)
	if err != nil {
		return response, errors.NewServiceUnavailable(err, "GCS unreachable")
	}
	if response.Status >= http.StatusBadRequest && response.Status != http.StatusNotFound {
		return response, errors.ServiceUnavailablef("GCS: HTTP %d", response.Status)
	}
	return response, nil
}
