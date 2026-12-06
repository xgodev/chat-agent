package anyone

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestVerify(t *testing.T) {
	assert.NoError(t, New().Verify(context.Background(), ""))
	assert.NoError(t, New().Verify(context.Background(), "Bearer anything"))
}
