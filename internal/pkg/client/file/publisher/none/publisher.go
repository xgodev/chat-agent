// Package none publishes no file, for a local run: the answers go without their images and
// files.
package none

import "github.com/xgodev/chat-agent/internal/pkg/domain/service/file/publisher"

// New provides no publisher: the receiver leaves the answer's files out.
// @Provide(index=0)
// @Default
func New() publisher.Publisher {
	return nil
}
