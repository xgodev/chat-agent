// Package plugins reads a copy of the tenant's marketplace: its plugins, their MCP servers, the
// sites they mention and the plugins of other marketplaces they depend on.
package plugins

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/xgodev/boost/model/errors"
)

// Dependency is a plugin of another marketplace that a tenant plugin declares it needs.
type Dependency struct {
	// Name is the plugin name.
	Name string
	// Marketplace is the marketplace it comes from.
	Marketplace string
}

// Ref is name@marketplace, how the CLI names an installed plugin.
func (d Dependency) Ref() string {
	return d.Name + "@" + d.Marketplace
}

type marketplace struct {
	Name    string `json:"name"`
	Plugins []struct {
		Source *string `json:"source"`
	} `json:"plugins"`
}

// Paths returns the folders of every plugin the marketplace at root lists, in its order: a
// NotValid error when the marketplace file is missing or unreadable.
func Paths(root string) ([]string, error) {
	_, paths, err := listed(root)
	return paths, err
}

func listed(root string) (string, []string, error) {
	var raw marketplace
	if err := readJSON(filepath.Join(root, ".claude-plugin", "marketplace.json"), &raw); err != nil {
		return "", nil, errors.NotValidf("invalid marketplace in %s: %v", root, err)
	}
	if raw.Plugins == nil {
		return "", nil, errors.NotValidf("invalid marketplace in %s: no plugins", root)
	}
	paths := make([]string, 0, len(raw.Plugins))
	for _, plugin := range raw.Plugins {
		if plugin.Source == nil {
			return "", nil, errors.NotValidf("invalid marketplace in %s: a plugin without source", root)
		}
		path := filepath.Join(root, *plugin.Source)
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			path = resolved
		}
		paths = append(paths, path)
	}
	return raw.Name, paths, nil
}

// MCPTools returns mcp__plugin_<plugin>_<server> of every server in the plugins' .mcp.json, how
// the CLI names a plugin's MCP server in a tool name; a plugin without .mcp.json adds nothing. A
// NotValid error when one is unreadable.
func MCPTools(paths []string) ([]string, error) {
	var found []string
	for _, path := range paths {
		file := filepath.Join(path, ".mcp.json")
		if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
			continue
		}
		var manifest struct {
			Name *string `json:"name"`
		}
		var declared struct {
			Servers map[string]json.RawMessage `json:"mcpServers"`
		}
		err := readJSON(filepath.Join(path, ".claude-plugin", "plugin.json"), &manifest)
		if err == nil {
			err = readJSON(file, &declared)
		}
		if err == nil && (manifest.Name == nil || declared.Servers == nil) {
			err = errors.New("name or mcpServers missing")
		}
		if err != nil {
			return nil, errors.NotValidf("invalid .mcp.json in %s: %v", path, err)
		}
		servers := make([]string, 0, len(declared.Servers))
		for server := range declared.Servers {
			servers = append(servers, "mcp__plugin_"+*manifest.Name+"_"+server)
		}
		sort.Strings(servers)
		found = append(found, servers...)
	}
	return found, nil
}

var url = regexp.MustCompile(`(https?)://([A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+(?::[0-9]+)?)`)

// Origins returns the origins (scheme://host[:port]) of every URL written in the plugins' text
// files: the sites the plugins talk about, the only ones the browser may open. Binary files
// (with a NUL byte) are skipped; hosts are lowercased; sorted, once each.
func Origins(paths []string) []string {
	found := map[string]bool{}
	for _, path := range paths {
		_ = filepath.WalkDir(path, func(file string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() {
				return nil
			}
			data, err := os.ReadFile(file)
			if err != nil || bytes.IndexByte(data, 0) >= 0 {
				return nil
			}
			for _, match := range url.FindAllSubmatch(data, -1) {
				found[string(match[1])+"://"+strings.ToLower(string(match[2]))] = true
			}
			return nil
		})
	}
	origins := make([]string, 0, len(found))
	for origin := range found {
		origins = append(origins, origin)
	}
	sort.Strings(origins)
	return origins
}

// Dependencies returns every dependency on another marketplace the listed plugins declare,
// once each. A dependency inside the tenant's marketplace itself is left out: those plugins are
// loaded from root already. A NotValid error when a manifest is missing or one entry of its
// dependencies is not {name, marketplace?}.
func Dependencies(root string) ([]Dependency, error) {
	own, paths, err := listed(root)
	if err != nil {
		return nil, err
	}
	var found []Dependency
	seen := map[Dependency]bool{}
	for _, path := range paths {
		declared, err := declared(filepath.Join(path, ".claude-plugin", "plugin.json"), own)
		if err != nil {
			return nil, err
		}
		for _, dependency := range declared {
			if !seen[dependency] {
				seen[dependency] = true
				found = append(found, dependency)
			}
		}
	}
	return found, nil
}

func declared(manifest, own string) ([]Dependency, error) {
	var raw struct {
		Dependencies []struct {
			Name        *string `json:"name"`
			Marketplace *string `json:"marketplace"`
		} `json:"dependencies"`
	}
	if err := readJSON(manifest, &raw); err != nil {
		return nil, errors.NotValidf("invalid plugin.json in %s: %v", manifest, err)
	}
	var found []Dependency
	for _, entry := range raw.Dependencies {
		if entry.Name == nil {
			return nil, errors.NotValidf("invalid plugin.json in %s: a dependency without name", manifest)
		}
		dependency := Dependency{Name: *entry.Name, Marketplace: own}
		if entry.Marketplace != nil {
			dependency.Marketplace = *entry.Marketplace
		}
		if dependency.Marketplace != own {
			found = append(found, dependency)
		}
	}
	return found, nil
}

func readJSON(path string, into any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, into)
}
