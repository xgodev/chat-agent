package credentials

import (
	"net/http"
	"os"
	"testing"
)

// The uids of the tests' questions: ann's, which the tests' requests come from, and bob's.
const (
	ann = 1002
	bob = 1003
)

func TestMain(m *testing.M) {
	userOf = func(*http.Request) int { return ann }
	os.Exit(m.Run())
}
