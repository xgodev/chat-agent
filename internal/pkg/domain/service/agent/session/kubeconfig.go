package session

import (
	"os"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/xgodev/chat-agent/internal/pkg/domain/service/agent/proxy"
)

// Kubeconfig points the GKE clusters of the kubeconfig at path to the bot's GKE paths at url,
// with the question's token: kubectl reaches them through the bot, which adds the person's
// access token, so neither the token nor the person's login reach this user. A GKE cluster is
// one gcloud names gke_<project>_<location>_<cluster>; the others stay as they are. A missing
// kubeconfig is no error.
func Kubeconfig(path, url, token string) error {
	content, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var config map[string]any
	if err := yaml.Unmarshal(content, &config); err != nil {
		return err
	}
	gke := map[string]bool{}
	for _, item := range entries(config["clusters"]) {
		name, _ := item["name"].(string)
		parts := strings.Split(name, "_")
		if len(parts) != 4 || parts[0] != "gke" {
			continue
		}
		gke[name] = true
		item["cluster"] = map[string]any{"server": url + proxy.GKEPath + strings.Join(parts[1:], "/")}
	}
	users := map[string]bool{}
	for _, item := range entries(config["contexts"]) {
		context, _ := item["context"].(map[string]any)
		cluster, _ := context["cluster"].(string)
		if user, _ := context["user"].(string); gke[cluster] {
			users[user] = true
		}
	}
	for _, item := range entries(config["users"]) {
		if name, _ := item["name"].(string); users[name] {
			item["user"] = map[string]any{"token": token}
		}
	}
	out, _ := yaml.Marshal(config)
	return os.WriteFile(path, out, 0o600)
}

// entries returns the maps of a kubeconfig list.
func entries(value any) []map[string]any {
	items, _ := value.([]any)
	result := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if entry, ok := item.(map[string]any); ok {
			result = append(result, entry)
		}
	}
	return result
}
