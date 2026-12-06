// Package anyone accepts every request, for a local run.
package anyone

import (
	"context"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/request/verifier"
)

type service struct{}

// New provides the verifier that accepts everything.
// @Provide(index=0)
// @Default
func New() verifier.Verifier {
	return service{}
}

// Verify accepts the request whatever the header says.
func (service) Verify(context.Context, string) error {
	return nil
}
