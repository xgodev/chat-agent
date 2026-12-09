package mcp

import (
	"net/http"
	"os"
	"testing"
)

// TestMain has every request of the tests come from uid 1002, the user of their question.
func TestMain(m *testing.M) {
	userOf = func(*http.Request) int { return 1002 }
	os.Exit(m.Run())
}
