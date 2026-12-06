// Package log writes the answers to the log instead of posting them to the chat, for a local
// run.
package log

import (
	"context"

	"github.com/xgodev/boost/wrapper/log"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/message/replier"
)

type service struct{}

// New provides the log replier.
// @Provide(index=0)
// @Default
func New() replier.Replier {
	return service{}
}

// Post logs text and its buttons with the thread it would go to and names a fake message.
func (service) Post(ctx context.Context, space, thread, text string, buttons []entity.Button) (string, error) {
	log.FromContext(ctx).Infof("%s: %s %v", thread, text, buttons)
	return space + "/messages/local", nil
}

// Update logs the new content of message.
func (service) Update(ctx context.Context, message string, update entity.Update) error {
	log.FromContext(ctx).Infof("%s: %s %v %v %v", message, update.Text, update.Images, update.Files, update.Buttons)
	return nil
}
