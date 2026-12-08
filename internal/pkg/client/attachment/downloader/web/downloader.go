// Package web reads the files attached in the web channel from the uploads of its store.
package web

import (
	"context"

	repository "github.com/xgodev/chat-agent/internal/pkg/domain/repository/web"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/attachment/downloader"
)

type service struct {
	store repository.Repository
}

// New provides the web downloader.
// @Provide(index=0)
func New(store repository.Repository) downloader.Downloader {
	return service{store: store}
}

// Download returns the content of the upload whose id is resource.
func (s service) Download(ctx context.Context, resource string) ([]byte, error) {
	_, content, err := s.store.Upload(ctx, resource)
	return content, err
}
