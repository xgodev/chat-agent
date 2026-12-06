package plugins

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"
)

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
}

func market(t *testing.T) string {
	root := t.TempDir()
	write(t, root, map[string]string{
		".claude-plugin/marketplace.json": `{"name": "acme", "plugins": [{"source": "./ops"}, {"source": "./docs"}]}`,
		"ops/.claude-plugin/plugin.json": `{"name": "ops", "dependencies": [
			{"name": "dev", "marketplace": "xgodev"}, {"name": "docs"}, {"name": "dev", "marketplace": "xgodev"}]}`,
		"ops/.mcp.json":                   `{"mcpServers": {"b": {}, "a": {}}}`,
		"ops/skills/x/SKILL.md":           "see https://Grafana.Example.com:3000/d and http://wiki.example.org/x",
		"ops/bin/tool":                    "https://binary.example.com\x00",
		"docs/.claude-plugin/plugin.json": `{"name": "docs", "dependencies": [{"name": "superpowers", "marketplace": "official"}]}`,
		"docs/README.md":                  "https://wiki.example.org/y, http://localhost/no",
	})
	return root
}

func TestPaths(t *testing.T) {
	root := market(t)
	paths, err := Paths(root)
	require.NoError(t, err)
	real, _ := filepath.EvalSymlinks(root)
	assert.Equal(t, []string{filepath.Join(real, "ops"), filepath.Join(real, "docs")}, paths)

	tools, err := MCPTools(paths)
	require.NoError(t, err)
	assert.Equal(t, []string{"mcp__plugin_ops_a", "mcp__plugin_ops_b"}, tools)

	assert.Equal(t, []string{"http://wiki.example.org", "https://grafana.example.com:3000", "https://wiki.example.org"},
		Origins(append(paths, filepath.Join(root, "missing"))))

	dependencies, err := Dependencies(root)
	require.NoError(t, err)
	assert.Equal(t, []Dependency{{"dev", "xgodev"}, {"superpowers", "official"}}, dependencies)
	assert.Equal(t, "dev@xgodev", dependencies[0].Ref())
}

func TestPathsMissingSourceFolder(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{".claude-plugin/marketplace.json": `{"plugins": [{"source": "./gone"}]}`})
	paths, err := Paths(root)
	require.NoError(t, err)
	assert.Equal(t, []string{filepath.Join(root, "gone")}, paths)
}

func TestInvalidMarketplace(t *testing.T) {
	for _, raw := range []string{"", "nope", `{}`, `{"plugins": [{}]}`} {
		root := t.TempDir()
		if raw != "" {
			write(t, root, map[string]string{".claude-plugin/marketplace.json": raw})
		}
		_, err := Paths(root)
		assert.True(t, errors.IsNotValid(err), raw)
		_, err = Dependencies(root)
		assert.True(t, errors.IsNotValid(err), raw)
	}
}

func TestInvalidMCP(t *testing.T) {
	for _, files := range []map[string]string{
		{".mcp.json": `{"mcpServers": {}}`},
		{".mcp.json": `nope`, ".claude-plugin/plugin.json": `{"name": "p"}`},
		{".mcp.json": `{}`, ".claude-plugin/plugin.json": `{"name": "p"}`},
		{".mcp.json": `{"mcpServers": {}}`, ".claude-plugin/plugin.json": `{}`},
	} {
		dir := t.TempDir()
		write(t, dir, files)
		_, err := MCPTools([]string{dir})
		assert.True(t, errors.IsNotValid(err))
	}
}

func TestInvalidDependencies(t *testing.T) {
	for _, manifest := range []string{"", `{"dependencies": [{}]}`, `{"dependencies": 1}`} {
		root := t.TempDir()
		files := map[string]string{".claude-plugin/marketplace.json": `{"plugins": [{"source": "p"}]}`}
		if manifest != "" {
			files["p/.claude-plugin/plugin.json"] = manifest
		}
		write(t, root, files)
		_, err := Dependencies(root)
		assert.True(t, errors.IsNotValid(err), manifest)
	}
}
