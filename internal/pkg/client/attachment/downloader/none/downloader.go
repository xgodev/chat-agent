// Package none downloads no attachment, for a local run: the questions go without their files.
package none

import "github.com/xgodev/chat-agent/internal/pkg/domain/service/attachment/downloader"

// New provides no downloader: the receiver leaves the attached files out.
// @Provide(index=0)
// @Default
func New() downloader.Downloader {
	return nil
}
