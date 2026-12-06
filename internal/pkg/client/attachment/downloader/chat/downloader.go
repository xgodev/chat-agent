// Package chat downloads the files attached to chat messages with the Google Chat API's
// media.download, which takes the app's chat.bot.
package chat

import (
	"context"
	"net/http"

	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/attachment/downloader"
)

// API is the Google Chat REST API.
const API = "https://chat.googleapis.com/v1"

type service struct {
	api  google.API
	base string
}

// New provides the downloader on the Chat API.
// @Provide(index=0)
func New(o *google.Options) (downloader.Downloader, error) {
	client, err := google.Client(context.Background(), o.ChatServiceAccount, google.ChatScope)
	if err != nil {
		return nil, err
	}
	return &service{api: google.API{Client: client, Timeout: o.Timeout}, base: API}, nil
}

// Download returns the bytes of the attachment resource; an Internal error when Chat refuses
// it or cannot be reached.
func (s *service) Download(ctx context.Context, resource string) ([]byte, error) {
	response, err := s.api.Do(ctx, http.MethodGet, s.base+"/media/"+resource+"?alt=media", nil, nil)
	if err != nil {
		return nil, errors.NewInternal(err, "chat API unreachable")
	}
	if response.Status >= http.StatusBadRequest {
		return nil, errors.Internalf("chat media: HTTP %d", response.Status)
	}
	return response.Body, nil
}
