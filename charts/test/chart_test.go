// Package chart_test checks that the chat-agent Helm chart renders what each install needs,
// set only by values. It runs `helm` from PATH.
package chart_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const chart = "../chat-agent"

type manifest = map[string]any

func helm(args ...string) (string, error) {
	cmd := exec.Command("helm", args...)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return "", errors.New(stderr.String())
	}
	return out.String(), nil
}

func tryRender(values ...string) ([]manifest, error) {
	args := []string{"template", "acme", chart, "--namespace", "bots"}
	for _, v := range values {
		args = append(args, "--set-json", v)
	}
	out, err := helm(args...)
	if err != nil {
		return nil, err
	}
	var docs []manifest
	dec := yaml.NewDecoder(strings.NewReader(out))
	for {
		var doc manifest
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return docs, nil
		}
		if err != nil {
			return nil, err
		}
		if doc != nil {
			docs = append(docs, doc)
		}
	}
}

func render(t *testing.T, values ...string) []manifest {
	t.Helper()
	docs, err := tryRender(values...)
	if err != nil {
		t.Fatalf("helm template: %v", err)
	}
	return docs
}

// at walks a manifest by map keys and list indexes.
func at(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[k]
		case int:
			l, _ := v.([]any)
			if k >= len(l) {
				return nil
			}
			v = l[k]
		}
	}
	return v
}

func kinds(docs []manifest) map[string]bool {
	out := map[string]bool{}
	for _, d := range docs {
		out[d["kind"].(string)+"/"+at(d, "metadata", "name").(string)] = true
	}
	return out
}

func find(t *testing.T, docs []manifest, kind, name string) manifest {
	t.Helper()
	for _, d := range docs {
		if d["kind"] == kind && at(d, "metadata", "name") == name {
			return d
		}
	}
	t.Fatalf("no %s/%s in %v", kind, name, kinds(docs))
	return nil
}

func container(d manifest) any { return at(d, "spec", "template", "spec", "containers", 0) }

func env(d manifest) map[string]any {
	out := map[string]any{}
	list, _ := at(container(d), "env").([]any)
	for _, e := range list {
		m := e.(map[string]any)
		if v, ok := m["value"]; ok {
			out[m["name"].(string)] = v
		} else {
			out[m["name"].(string)] = m["valueFrom"]
		}
	}
	return out
}

// same compares through JSON so literals in the tests match decoded YAML.
func same(t *testing.T, got any, want string) {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("bad want %s: %v", want, err)
	}
	gb, _ := json.Marshal(got)
	var g any
	_ = json.Unmarshal(gb, &g)
	if !reflect.DeepEqual(g, w) {
		t.Errorf("got %s, want %s", gb, want)
	}
}

func contains(t *testing.T, list any, want string) {
	t.Helper()
	var w any
	_ = json.Unmarshal([]byte(want), &w)
	gb, _ := json.Marshal(list)
	var items []any
	_ = json.Unmarshal(gb, &items)
	for _, i := range items {
		if reflect.DeepEqual(i, w) {
			return
		}
	}
	t.Errorf("%s not in %s", want, gb)
}

func TestLintPassesWithDefaultsAndEverythingOn(t *testing.T) {
	if _, err := helm("lint", chart); err != nil {
		t.Fatal(err)
	}
	if _, err := helm("lint", chart, "--set", "indexer.enabled=true", "--set", "tokenStore.type=kubernetes",
		"--set", "ingress.enabled=true", "--set", "ingress.host=chat.acme.example"); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultsRenderTheChatInstanceOnly(t *testing.T) {
	same(t, kinds(render(t)), `{"ServiceAccount/acme-chat-agent":true,"ConfigMap/acme-chat-agent-tenant":true,
		"Deployment/acme-chat-agent":true,"Service/acme-chat-agent":true}`)
}

func TestImageDefaultsToTheChartAppVersion(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(chart, "Chart.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		AppVersion string `yaml:"appVersion"`
	}
	if err := yaml.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	d := find(t, render(t), "Deployment", "acme-chat-agent")
	image := "ghcr.io/xgodev/chat-agent:v" + meta.AppVersion
	same(t, at(container(d), "image"), `"`+image+`"`)
	same(t, at(d, "spec", "template", "spec", "initContainers", 0, "image"), `"`+image+`"`)
}

func TestTheAgentUserCannotReachTheMetadataServer(t *testing.T) {
	d := find(t, render(t), "Deployment", "acme-chat-agent")
	init := at(d, "spec", "template", "spec", "initContainers", 0)
	same(t, at(init, "securityContext"), `{"runAsUser":0,"capabilities":{"add":["NET_ADMIN"]}}`)
	script, _ := at(init, "command", 2).(string)
	if !strings.Contains(script, "--uid-owner 1001-1033 -d 169.254.0.0/16 -j REJECT") {
		t.Errorf("metadata server not blocked: %q", script)
	}
	if strings.Contains(script, "KUBERNETES_SERVICE_HOST") {
		t.Errorf("API blocked without the kubernetes token store: %q", script)
	}
}

func TestTenantJSONComesFromValues(t *testing.T) {
	docs := render(t, `tenant.config={"acme":{"models":{"claude":"sonnet"}}}`)
	var tenant any
	cm := find(t, docs, "ConfigMap", "acme-chat-agent-tenant")
	if err := json.Unmarshal([]byte(at(cm, "data", "tenant.json").(string)), &tenant); err != nil {
		t.Fatal(err)
	}
	same(t, tenant, `{"acme":{"models":{"claude":"sonnet"}}}`)
	d := find(t, docs, "Deployment", "acme-chat-agent")
	contains(t, at(d, "spec", "template", "spec", "volumes"), `{"name":"tenant","configMap":{"name":"acme-chat-agent-tenant"}}`)
	contains(t, at(container(d), "volumeMounts"), `{"name":"tenant","mountPath":"/etc/chat-agent"}`)
}

func TestAnExistingTenantConfigMapReplacesTheRenderedOne(t *testing.T) {
	docs := render(t, `tenant.existingConfigMap="acme-tenant"`)
	if kinds(docs)["ConfigMap/acme-chat-agent-tenant"] {
		t.Error("rendered a tenant ConfigMap next to the existing one")
	}
	d := find(t, docs, "Deployment", "acme-chat-agent")
	contains(t, at(d, "spec", "template", "spec", "volumes"), `{"name":"tenant","configMap":{"name":"acme-tenant"}}`)
}

func TestEnvAndSecretEnvReachTheChatInstance(t *testing.T) {
	e := env(find(t, render(t,
		`marketplace.url="https://git.example/acme/marketplace.git"`,
		`marketplace.tokenKey="plugin-token"`,
		`existingSecret="acme-secrets"`,
		`chat.env={"INTERNAL_PKG_CLIENT_GOOGLE_AUDIENCE":"https://chat.acme.example/"}`,
		`chat.secretEnv={"INTERNAL_PKG_CLIENT_LEARNING_GITLAB_TOKEN":"issue-token"}`,
	), "Deployment", "acme-chat-agent"))
	same(t, e["INTERNAL_PKG_DOMAIN_SERVICE_MARKETPLACE_LOADER_URL"], `"https://git.example/acme/marketplace.git"`)
	same(t, e["INTERNAL_PKG_DOMAIN_SERVICE_MARKETPLACE_LOADER_REF"], `"main"`)
	same(t, e["INTERNAL_PKG_CLIENT_GOOGLE_AUDIENCE"], `"https://chat.acme.example/"`)
	same(t, e["BOOST_FACTORY_ECHO_PORT"], `"8080"`)
	same(t, e["INTERNAL_PKG_DOMAIN_REPOSITORY_CREDENTIAL_IMPLEMENTATION"], `"secretmanager"`)
	same(t, e["INTERNAL_PKG_DOMAIN_SERVICE_MESSAGE_REPLIER_IMPLEMENTATION"], `"chat"`)
	same(t, e["INTERNAL_PKG_DOMAIN_REPOSITORY_CONVERSATION_IMPLEMENTATION"], `"gcs"`)
	same(t, e["INTERNAL_PKG_CLIENT_LEARNING_GITLAB_TOKEN"], `{"secretKeyRef":{"name":"acme-secrets","key":"issue-token"}}`)
	same(t, e["INTERNAL_PKG_DOMAIN_SERVICE_MARKETPLACE_LOADER_TOKEN"], `{"secretKeyRef":{"name":"acme-secrets","key":"plugin-token"}}`)
}

func TestSecretEnvWithoutAnExistingSecretRefusesToRender(t *testing.T) {
	_, err := tryRender(`chat.secretEnv={"INTERNAL_PKG_CLIENT_LEARNING_GITLAB_TOKEN":"issue-token"}`)
	if err == nil || !strings.Contains(err.Error(), "existingSecret") {
		t.Errorf("want an error naming existingSecret, got %v", err)
	}
}

func TestTheIndexerIsItsOwnDeploymentWithAVolume(t *testing.T) {
	docs := render(t, "indexer.enabled=true", `indexer.persistence.storageClass="fast"`)
	k := kinds(docs)
	for _, want := range []string{"Deployment/acme-chat-agent-indexer", "Service/acme-chat-agent-indexer",
		"PersistentVolumeClaim/acme-chat-agent-indexer"} {
		if !k[want] {
			t.Errorf("no %s", want)
		}
	}
	ix := find(t, docs, "Deployment", "acme-chat-agent-indexer")
	same(t, at(ix, "spec", "strategy"), `{"type":"Recreate"}`)
	e := env(ix)
	same(t, at(container(ix), "args"), `["/usr/local/bin/chat-agent-indexer"]`)
	same(t, e["INTERNAL_PKG_DOMAIN_SERVICE_DOCS_INDEXER_DIRECTORY"], `"/data/docs"`)
	same(t, e["INTERNAL_PKG_CLIENT_DOCS_EMBEDDER_MODEL__DIRECTORY"], `"/data/docs-model"`)
	contains(t, at(container(ix), "volumeMounts"), `{"name":"data","mountPath":"/data"}`)
	pvc := find(t, docs, "PersistentVolumeClaim", "acme-chat-agent-indexer")
	same(t, at(pvc, "spec", "storageClassName"), `"fast"`)
	same(t, at(pvc, "spec", "resources", "requests", "storage"), `"2Gi"`)
	same(t, env(find(t, docs, "Deployment", "acme-chat-agent"))["INTERNAL_PKG_CLIENT_DOCS_REMOTE_URL"], `"http://acme-chat-agent-indexer:8080"`)
}

func TestWithoutTheIndexerTheChatInstanceHasNoDocsURL(t *testing.T) {
	if _, ok := env(find(t, render(t), "Deployment", "acme-chat-agent"))["INTERNAL_PKG_CLIENT_DOCS_REMOTE_URL"]; ok {
		t.Error("the docs URL is set without an indexer")
	}
}

func TestKubernetesTokenStoreGetsItsRoleAndBlocksTheAPIForTheAgent(t *testing.T) {
	docs := render(t, `tokenStore.type="kubernetes"`)
	same(t, at(find(t, docs, "Role", "acme-chat-agent-tokens"), "rules"),
		`[{"apiGroups":[""],"resources":["secrets"],"verbs":["get","create","patch"]}]`)
	rb := find(t, docs, "RoleBinding", "acme-chat-agent-tokens")
	same(t, at(rb, "subjects"), `[{"kind":"ServiceAccount","name":"acme-chat-agent","namespace":"bots"}]`)
	same(t, at(rb, "roleRef"), `{"apiGroup":"rbac.authorization.k8s.io","kind":"Role","name":"acme-chat-agent-tokens"}`)
	d := find(t, docs, "Deployment", "acme-chat-agent")
	same(t, env(d)["INTERNAL_PKG_DOMAIN_REPOSITORY_CREDENTIAL_IMPLEMENTATION"], `"kubernetes"`)
	script, _ := at(d, "spec", "template", "spec", "initContainers", 0, "command", 2).(string)
	if !strings.Contains(script, `-d "$KUBERNETES_SERVICE_HOST" -j REJECT`) {
		t.Errorf("API not blocked for the agent: %q", script)
	}
}

func TestKubernetesTokenStoreInAnotherNamespacePutsTheRoleThere(t *testing.T) {
	docs := render(t, `tokenStore.type="kubernetes"`, `tokenStore.namespace="tokens"`)
	same(t, at(find(t, docs, "Role", "acme-chat-agent-tokens"), "metadata", "namespace"), `"tokens"`)
	same(t, at(find(t, docs, "RoleBinding", "acme-chat-agent-tokens"), "metadata", "namespace"), `"tokens"`)
	same(t, env(find(t, docs, "Deployment", "acme-chat-agent"))["INTERNAL_PKG_DATASTORE_CREDENTIAL_KUBERNETES_NAMESPACE"], `"tokens"`)
}

func TestOtherTokenStoresGetNoRole(t *testing.T) {
	docs := render(t, `tokenStore.type="vault"`)
	for k := range kinds(docs) {
		if strings.HasPrefix(k, "Role") {
			t.Errorf("rendered %s for vault", k)
		}
	}
	same(t, env(find(t, docs, "Deployment", "acme-chat-agent"))["INTERNAL_PKG_DOMAIN_REPOSITORY_CREDENTIAL_IMPLEMENTATION"], `"vault"`)
}

func TestIngressExposesTheChatInstanceOverHTTPS(t *testing.T) {
	ing := find(t, render(t, "ingress.enabled=true", `ingress.host="chat.acme.example"`,
		`ingress.className="nginx"`, `ingress.tlsSecret="chat-tls"`), "Ingress", "acme-chat-agent")
	same(t, at(ing, "spec", "ingressClassName"), `"nginx"`)
	same(t, at(ing, "spec", "tls"), `[{"hosts":["chat.acme.example"],"secretName":"chat-tls"}]`)
	same(t, at(ing, "spec", "rules", 0, "host"), `"chat.acme.example"`)
	same(t, at(ing, "spec", "rules", 0, "http", "paths", 0, "backend", "service"),
		`{"name":"acme-chat-agent","port":{"number":8080}}`)
}

func TestPubSubModeHasNoService(t *testing.T) {
	docs := render(t, `chat.mode="pubsub"`)
	if kinds(docs)["Service/acme-chat-agent"] {
		t.Error("a Service in pubsub mode")
	}
	d := find(t, docs, "Deployment", "acme-chat-agent")
	c := container(d)
	same(t, at(c, "args"), `["/usr/local/bin/chat-agent-pubsub"]`)
	for _, key := range []string{"ports", "readinessProbe", "livenessProbe"} {
		if _, ok := c.(map[string]any)[key]; !ok {
			t.Errorf("no %s in pubsub mode: the pod serves /healthz and the MCP servers", key)
		}
	}
	if env(d)["INTERNAL_PKG_DOMAIN_SERVICE_AGENT_MCP_SERVERS_URL"] != "http://127.0.0.1:8080/mcp" {
		t.Error("the MCP servers URL does not follow chat.port")
	}
	if env(d)["INTERNAL_PKG_DOMAIN_SERVICE_AGENT_PROXY_URL"] != "http://127.0.0.1:8080/credentials" {
		t.Error("the credential proxy URL does not follow chat.port")
	}
}

func TestAnUnknownModeRefusesToRender(t *testing.T) {
	_, err := tryRender(`chat.mode="indexer"`)
	if err == nil || !strings.Contains(err.Error(), "http, pubsub or web") {
		t.Errorf("want an error naming the modes, got %v", err)
	}
}

func TestAdaptersComeFromValues(t *testing.T) {
	e := env(find(t, render(t, `adapters.conversations="memory"`, `adapters.verifier="anyone"`), "Deployment", "acme-chat-agent"))
	same(t, e["INTERNAL_PKG_DOMAIN_REPOSITORY_CONVERSATION_IMPLEMENTATION"], `"memory"`)
	same(t, e["INTERNAL_PKG_DOMAIN_SERVICE_REQUEST_VERIFIER_IMPLEMENTATION"], `"anyone"`)
	same(t, e["INTERNAL_PKG_DOMAIN_REPOSITORY_OUTBOX_IMPLEMENTATION"], `"gcs"`)
	same(t, e["INTERNAL_PKG_DOMAIN_SERVICE_FILE_PUBLISHER_IMPLEMENTATION"], `"gcs"`)
	same(t, e["INTERNAL_PKG_DOMAIN_SERVICE_ATTACHMENT_DOWNLOADER_IMPLEMENTATION"], `"chat"`)
}

func TestProbesHitHealthz(t *testing.T) {
	for _, name := range []string{"acme-chat-agent", "acme-chat-agent-indexer"} {
		c := container(find(t, render(t, "indexer.enabled=true"), "Deployment", name))
		same(t, at(c, "readinessProbe"), `{"httpGet":{"path":"/healthz","port":"http"}}`)
		same(t, at(c, "livenessProbe"), `{"httpGet":{"path":"/healthz","port":"http"}}`)
	}
}

func TestWebModeRunsTheWebAppWithAServiceAndWebAdapters(t *testing.T) {
	docs := render(t, `chat.mode="web"`, `chat.port=9000`, `adapters.web="memory"`)
	if !kinds(docs)["Service/acme-chat-agent"] {
		t.Error("no Service in web mode: browsers reach the page through it")
	}
	d := find(t, docs, "Deployment", "acme-chat-agent")
	same(t, at(container(d), "args"), `["/usr/local/bin/chat-agent-web"]`)
	e := env(d)
	same(t, e["CHAT__AGENT__WEB_SERVER_WEB_PORT"], `"9000"`)
	same(t, e["INTERNAL_PKG_DOMAIN_REPOSITORY_WEB_IMPLEMENTATION"], `"memory"`)
	same(t, e["INTERNAL_PKG_DOMAIN_SERVICE_MESSAGE_REPLIER_IMPLEMENTATION"], `"web"`)
	same(t, e["INTERNAL_PKG_DOMAIN_SERVICE_ATTACHMENT_DOWNLOADER_IMPLEMENTATION"], `"web"`)
	same(t, e["INTERNAL_PKG_DOMAIN_SERVICE_AGENT_MCP_SERVERS_URL"], `"http://127.0.0.1:9000/mcp"`)
	same(t, e["INTERNAL_PKG_DOMAIN_SERVICE_AGENT_PROXY_URL"], `"http://127.0.0.1:9000/credentials"`)
}

func TestOnlyWebModeGetsTheWebSettings(t *testing.T) {
	e := env(find(t, render(t), "Deployment", "acme-chat-agent"))
	for _, key := range []string{"CHAT__AGENT__WEB_SERVER_WEB_PORT", "INTERNAL_PKG_DOMAIN_REPOSITORY_WEB_IMPLEMENTATION"} {
		if _, ok := e[key]; ok {
			t.Errorf("%s outside web mode", key)
		}
	}
	same(t, e["INTERNAL_PKG_DOMAIN_SERVICE_MESSAGE_REPLIER_IMPLEMENTATION"], `"chat"`)
}
