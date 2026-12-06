package chat

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/xgodev/boost/model/errors"
	"google.golang.org/api/idtoken"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
)

func TestVerify(t *testing.T) {
	claims := map[string]any{"email": Issuer, "email_verified": true}
	var failure error
	v := NewWith("https://bot", func(_ context.Context, token, audience string) (*idtoken.Payload, error) {
		assert.Equal(t, "tok", token)
		assert.Equal(t, "https://bot", audience)
		return &idtoken.Payload{Claims: claims}, failure
	})
	ctx := context.Background()
	assert.NoError(t, v.Verify(ctx, "Bearer tok"))
	for _, header := range []string{"", "Basic tok", "Bearer "} {
		err := v.Verify(ctx, header)
		assert.True(t, errors.IsUnauthorized(err))
		assert.ErrorContains(t, err, "missing bearer token")
	}
	claims["email_verified"] = false
	assert.ErrorContains(t, v.Verify(ctx, "Bearer tok"), "token not the chat's")
	claims["email_verified"], claims["email"] = true, "other@x"
	assert.ErrorContains(t, v.Verify(ctx, "Bearer tok"), "token not the chat's")
	failure = errors.New("expired")
	err := v.Verify(ctx, "Bearer tok")
	assert.True(t, errors.IsUnauthorized(err))
	assert.ErrorContains(t, err, "expired")
}

func TestNew(t *testing.T) {
	err := New(&google.Options{Audience: "https://bot"}).Verify(context.Background(), "Bearer not.a.jwt")
	assert.True(t, errors.IsUnauthorized(err))
}
