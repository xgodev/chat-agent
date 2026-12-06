package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost"
	"go.uber.org/fx"

	app "github.com/xgodev/chat-agent/gen/builder/chat-agent-indexer"
)

const tenant = `{"acme": {"models": {"claude": "opus", "gemini": "pro"}, "tools": [],
	"max_turns": 5, "system_prompt": "be brief", "credentials": [], "docs_path": "docs"}}`

// TestApp checks that every dependency of app chat-agent-indexer has a provider.
func TestApp(t *testing.T) {
	file := filepath.Join(t.TempDir(), "tenant.json")
	require.NoError(t, os.WriteFile(file, []byte(tenant), 0o600))
	t.Setenv("INTERNAL_PKG_DOMAIN_SERVICE_TENANT_LOADER_FILE", file)
	boost.Start()
	require.NoError(t, fx.ValidateApp(append(app.Modules(), fx.NopLogger)...))
}
