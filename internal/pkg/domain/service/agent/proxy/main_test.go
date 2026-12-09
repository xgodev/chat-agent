package proxy

import (
	"net/http"
	"os"
	"testing"
)

// The uids of the tests' questions: ann's, which the tests' connections come from, and bob's.
const (
	ann = 1002
	bob = 1003
)

// TestMain has every connection of the tests come from ann: the tests run where the kernel's
// socket tables may not exist.
func TestMain(m *testing.M) {
	userOf = func(*http.Request) int { return ann }
	os.Exit(m.Run())
}
