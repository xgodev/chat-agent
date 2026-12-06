package servers

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestProvide(t *testing.T) {
	endpoints, closeIt := Provide(&Options{URL: "http://bot/mcp"}, nil).Open("ana@x.com")
	defer closeIt()
	assert.Equal(t, "http://bot/mcp/chat", endpoints["chat"].URL)
}
