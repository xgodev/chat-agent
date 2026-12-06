package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost"
	"go.uber.org/fx"

	app "github.com/xgodev/chat-agent/gen/builder/chat-agent-pubsub"
)

const tenant = `{"acme": {"models": {"claude": "opus", "gemini": "pro"}, "tools": [],
	"max_turns": 5, "system_prompt": "be brief", "credentials": []}}`

// TestApp checks that every dependency of app chat-agent-pubsub has a provider, with the
// Google Cloud implementations it runs with.
func TestApp(t *testing.T) {
	for env, name := range map[string]string{
		"INTERNAL_PKG_DOMAIN_REPOSITORY_CONVERSATION_IMPLEMENTATION":       "gcs",
		"INTERNAL_PKG_DOMAIN_REPOSITORY_CREDENTIAL_IMPLEMENTATION":         "secretmanager",
		"INTERNAL_PKG_DOMAIN_REPOSITORY_OUTBOX_IMPLEMENTATION":             "gcs",
		"INTERNAL_PKG_DOMAIN_SERVICE_ATTACHMENT_DOWNLOADER_IMPLEMENTATION": "chat",
		"INTERNAL_PKG_DOMAIN_SERVICE_FILE_PUBLISHER_IMPLEMENTATION":        "gcs",
		"INTERNAL_PKG_DOMAIN_SERVICE_MESSAGE_REPLIER_IMPLEMENTATION":       "chat",
		"INTERNAL_PKG_DOMAIN_SERVICE_REQUEST_VERIFIER_IMPLEMENTATION":      "chat",
	} {
		t.Setenv(env, name)
	}
	file := filepath.Join(t.TempDir(), "tenant.json")
	require.NoError(t, os.WriteFile(file, []byte(tenant), 0o600))
	t.Setenv("INTERNAL_PKG_DOMAIN_SERVICE_TENANT_LOADER_FILE", file)
	boost.Start()
	require.NoError(t, fx.ValidateApp(append(app.Modules(), fx.NopLogger)...))
}
