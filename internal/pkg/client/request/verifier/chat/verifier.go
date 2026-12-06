// Package chat checks that a request comes from Google Chat: the OIDC ID token it sends in
// Authorization: Bearer, issued for the bot's endpoint by Chat's own account.
package chat

import (
	"context"
	"strings"

	"github.com/xgodev/boost/model/errors"
	"google.golang.org/api/idtoken"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/domain/service/request/verifier"
)

// Issuer is the account Google Chat signs its ID tokens with.
const Issuer = "chat@system.gserviceaccount.com"

// Validate checks token for audience and returns its claims (idtoken.Validate).
type Validate func(ctx context.Context, token, audience string) (*idtoken.Payload, error)

type service struct {
	audience string
	validate Validate
}

// New provides the verifier of the chat's ID tokens for o.Audience.
// @Provide(index=0)
func New(o *google.Options) verifier.Verifier {
	return NewWith(o.Audience, idtoken.Validate)
}

// NewWith returns the verifier with validate checking the tokens.
func NewWith(audience string, validate Validate) verifier.Verifier {
	return &service{audience: audience, validate: validate}
}

// Verify returns an Unauthorized error unless authorization carries a token Google Chat
// issued for the bot.
func (s *service) Verify(ctx context.Context, authorization string) error {
	token, bearer := strings.CutPrefix(authorization, "Bearer ")
	if !bearer || token == "" {
		return errors.Unauthorizedf("missing bearer token")
	}
	payload, err := s.validate(ctx, token, s.audience)
	if err != nil {
		return errors.NewUnauthorized(err, err.Error())
	}
	if payload.Claims["email"] != Issuer || payload.Claims["email_verified"] != true {
		return errors.Unauthorizedf("token not the chat's")
	}
	return nil
}
