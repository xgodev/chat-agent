# Install

chat-agent runs as one container: a FastAPI server that receives Google Chat events and
starts one agent CLI process (Claude or Gemini) per question. This page covers the image,
the Google Cloud resources, the Google Chat app and the Kubernetes pod.

## 1. The image

Each version tag `v*` of this repo publishes `ghcr.io/xgodev/chat-agent:<tag>` (GitHub
Actions, `.github/workflows/image.yml`). `:latest` follows the last release tag, never a
prerelease one (a tag with `-`, such as `v1.2.0-rc.1`). The package is private.

To build it locally instead:

```bash
docker build -t chat-agent .
```

### A tenant's image

A tenant keeps its own repository with its `tenant.json` and a Dockerfile on top of a
pinned version:

```dockerfile
FROM ghcr.io/xgodev/chat-agent:v0.1.0
COPY tenant.json /etc/chat-agent/tenant.json
```

The tenant file then travels with the image instead of a mounted ConfigMap (a mounted file
at `/etc/chat-agent/tenant.json` still wins over the copied one).

### Pulling from another CI

The package is private, so the tenant's CI logs in to GHCR before the build:

1. Create a token that reads the package: a GitHub fine-grained or classic personal access
   token of an account with read access to `xgodev/chat-agent`, scope `read:packages`.
2. Store it in the CI as a masked secret (here `GHCR_TOKEN`) with the account name
   (`GHCR_USER`).
3. Log in before `docker build`:

```bash
echo "$GHCR_TOKEN" | docker login ghcr.io -u "$GHCR_USER" --password-stdin
docker build -t <tenant registry>/chat-agent:<version> .
docker push <tenant registry>/chat-agent:<version>
```

In a GitHub Actions workflow of a repository that was given read access to the package
(package settings > Manage Actions access), `GITHUB_TOKEN` with `packages: read` is enough.

The cluster then pulls the tenant's image from the tenant's own registry and needs no
GHCR access.

### What it holds

The image holds the bot (Python 3.12, `/app/.venv`) and everything the agent may run:
Claude Agent SDK (with its bundled Claude CLI), Gemini CLI 0.71.1, Playwright MCP 0.0.86 on
`chromium-headless-shell`, git, Node/npm, Java 21 and Maven, Go and golangci-lint, helm,
kubectl, gcloud with `gke-gcloud-auth-plugin`, ripgrep, jq, Graphviz, and matplotlib,
openpyxl and python-docx on the system Python.

Defaults set by the image:

| Variable | Value |
|---|---|
| `CHAT_AGENT_TENANT_FILE` | `/etc/chat-agent/tenant.json` |
| `CHAT_AGENT_AGENT_CLI` | `/usr/local/bin/claude-agent` |
| `CHAT_AGENT_BROWSER_MCP` | `/usr/local/bin/browser-mcp` |
| `PORT` | `8080` |

The entrypoint is `tini`, which reaps the processes each question leaves behind, and the
command is `/app/.venv/bin/chat-agent`. The container runs as user `bot` (uid 1000).

### Two users

- `bot` (uid 1000) runs the server and holds the pod's cloud identity.
- `agent` (uid 1001) runs the CLI of each question. `/usr/local/bin/claude-agent` switches
  to it with a `setpriv` that only the `bot` group may run, clears the groups and drops
  every capability, so the agent never becomes `bot` again. Its `HOME` is
  `CHAT_AGENT_AGENT_HOME` (default `/home/agent`); keep it on a volume and the plugins
  installed there survive a restart.

The agent must not reach the metadata server, or it would get the pod's token. The pod
does that with an iptables rule (see the pod below). The bot also removes its own
`CHAT_AGENT_*` settings (the marketplace token among them) from the agent's environment.

## 2. Google Cloud resources

The bot uses the runtime's default credentials (Workload Identity on GKE). Give that
account:

| Resource | Setting | What the account needs |
|---|---|---|
| Secret Manager in one project (token store `gcp-secret-manager`, the default) | `CHAT_AGENT_TOKEN_PROJECT` | Create secrets, add versions and read them (each user token is a secret) |
| A GCS bucket (optional) | `CHAT_AGENT_HISTORY_BUCKET` | Read, write and delete objects |
| A service account that signs links (optional) | `CHAT_AGENT_IMAGE_SIGNER` | The pod account may call its `signBlob` (Service Account Token Creator); it reads the bucket |
| The Chat app's service account (optional) | `CHAT_AGENT_CHAT_SERVICE_ACCOUNT` | The pod account may impersonate it (Service Account Token Creator) |
| A Pub/Sub subscription (Pub/Sub mode) | `CHAT_AGENT_SUBSCRIPTION` | Subscriber on it |

What the bot stores:

- With the `gcp-secret-manager` token store, secrets `chat-agent-<tenant>-user-<kind>-<hash>`, labels `app=chat-agent` and
  `tenant=<tenant>`, where `<hash>` is the first 32 hex digits of the sha256 of the
  user's email. They hold the users' tokens, AI choice, model choice, webhook tokens and
  the DM space of each person.
- Objects in the bucket, all under `<tenant>/`:
  - `<tenant>/<sha256(email)>/<subject>.jsonl`: the conversation of a subject.
  - `<tenant>/<sha256(email)>/images/<id>.png` and `.../files/<id>/<name>`: what an answer
    produced. The links are V4 signed URLs valid for 7 days, so a lifecycle rule may delete
    these objects after 7 days.
  - `<tenant>/outbox/<space>.json`: what the bot posted outside an answer, read by the
    next question in that chat.

Without a bucket nothing is remembered between questions and answers carry no images or
files. Without `CHAT_AGENT_IMAGE_SIGNER`, the links are signed by
`CHAT_AGENT_CHAT_SERVICE_ACCOUNT`; with neither, there are no images or files.

The tenant name prefixes every secret and object, so several tenants may share one
project and one bucket.

## 3. Token store

`CHAT_AGENT_TOKEN_STORE` picks where the user tokens live ([token
stores](configuration.md#token-stores)). What each store needs:

- `gcp-secret-manager` (default): the Secret Manager permissions of section 2.
- `vault`: a KV v2 engine (`CHAT_AGENT_VAULT_MOUNT`, default `secret`) and a Vault token
  in `CHAT_AGENT_VAULT_TOKEN_FILE`, usually written and renewed by the Vault Agent
  injector. Its policy:

  ```hcl
  path "secret/data/chat-agent/*" {
    capabilities = ["create", "read", "update"]
  }
  ```

- `kubernetes`: the pod's own account may handle Secrets in the token namespace
  (`CHAT_AGENT_TOKEN_NAMESPACE`, default the pod's). Keep that namespace for the bot: who
  can read Secrets there reads every user token. For the same reason the agent (uid 1001)
  must not reach the cluster API with the pod's account: add an init container like
  `block-metadata` (section 5) whose command is
  `sh -c 'iptables -A OUTPUT -m owner --uid-owner 1001 -d "$KUBERNETES_SERVICE_HOST" -j REJECT'`.

  ```yaml
  apiVersion: rbac.authorization.k8s.io/v1
  kind: Role
  metadata: {name: chat-agent-tokens}
  rules:
    - apiGroups: [""]
      resources: [secrets]
      verbs: [get, create, patch]
  ---
  apiVersion: rbac.authorization.k8s.io/v1
  kind: RoleBinding
  metadata: {name: chat-agent-tokens}
  subjects: [{kind: ServiceAccount, name: chat-agent}]
  roleRef: {apiGroup: rbac.authorization.k8s.io, kind: Role, name: chat-agent-tokens}
  ```

## 4. The Google Chat app

In the Google Cloud console, Google Chat API > Configuration:

1. App name, avatar URL `https://<public host>/bot.png` (the bot serves it), description.
2. Turn on "Receive 1:1 messages" and "Join spaces and group conversations".
3. Connection settings, one of:
   - **HTTP endpoint URL**: `https://<public host>/`. Set `CHAT_AGENT_AUDIENCE` to that
     same URL: the bot checks that each request carries a Google Chat ID token
     (issuer `chat@system.gserviceaccount.com`) for that audience, and answers 401
     otherwise.
   - **Cloud Pub/Sub**: a topic Chat publishes to and a subscription on it. Set
     `CHAT_AGENT_MODE=pubsub` and `CHAT_AGENT_SUBSCRIPTION=projects/<project>/subscriptions/<name>`.
     The bot pulls the events and needs no public endpoint; it then serves only
     `GET /healthz`.
4. Slash commands (optional): `/token`, `/ia`, `/model`, `/new`, `/sync`, `/webhook`. The
   bot also takes them typed as plain text starting with `/`, so registering them only
   adds them to Chat's menu.

The bot posts with the `chat.bot` scope. That scope only works for a service account of
the Chat app's project: when the pod runs in another project, set
`CHAT_AGENT_CHAT_SERVICE_ACCOUNT` to a service account of the app's project and let the
pod account impersonate it.

## 5. The pod

Example for Kubernetes. Replace the image, the names and the secret values.

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: chat-agent
spec:
  replicas: 1
  selector:
    matchLabels: {app: chat-agent}
  template:
    metadata:
      labels: {app: chat-agent}
    spec:
      serviceAccountName: chat-agent
      initContainers:
        # Refuse the metadata server to the agent user (uid 1001).
        - name: block-metadata
          image: chat-agent
          securityContext:
            runAsUser: 0
            capabilities: {add: [NET_ADMIN]}
          command: [iptables, -A, OUTPUT, -m, owner, --uid-owner, "1001",
                    -d, 169.254.0.0/16, -j, REJECT]
      containers:
        - name: chat-agent
          image: chat-agent
          ports: [{containerPort: 8080}]
          env:
            - {name: CHAT_AGENT_MARKETPLACE_URL, value: https://github.com/acme/marketplace.git}
            - {name: CHAT_AGENT_AUDIENCE, value: https://chat-agent.acme.example/}
            - {name: CHAT_AGENT_TOKEN_PROJECT, value: acme-chat-agent}
            - {name: CHAT_AGENT_HISTORY_BUCKET, value: acme-chat-agent-history}
            - {name: CHAT_AGENT_DOCS_URL, value: "http://chat-agent-indexer:8080"}
            - {name: CHAT_AGENT_PLUGIN_TOKEN, valueFrom: {secretKeyRef: {name: chat-agent, key: plugin-token}}}
          readinessProbe: {httpGet: {path: /healthz, port: 8080}}
          livenessProbe: {httpGet: {path: /healthz, port: 8080}}
          volumeMounts:
            - {name: tenant, mountPath: /etc/chat-agent}
      volumes:
        - name: tenant
          configMap: {name: chat-agent-tenant}   # holds tenant.json
```

### The docs indexer (optional)

With a `docs_path` in the tenant, `search_docs` needs one indexer per company, shared by
every chat instance: the same image, in indexer mode, with a volume for the model and the
vectors. With the default local model (`onnx`) it needs no cloud identity, no token store
and no Chat access.

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: chat-agent-indexer
spec:
  replicas: 1
  strategy: {type: Recreate}   # one pod at a time on the volume
  selector:
    matchLabels: {app: chat-agent-indexer}
  template:
    metadata:
      labels: {app: chat-agent-indexer}
    spec:
      containers:
        - name: indexer
          image: chat-agent
          ports: [{containerPort: 8080}]
          env:
            - {name: CHAT_AGENT_MODE, value: indexer}
            - {name: CHAT_AGENT_MARKETPLACE_URL, value: https://github.com/acme/marketplace.git}
            - {name: CHAT_AGENT_DOCS_MODEL_DIR, value: /data/docs-model}
            - {name: CHAT_AGENT_DOCS_THREADS, value: "2"}
            # Or a cloud model instead of the local one:
            # - {name: CHAT_AGENT_DOCS_EMBEDDER, value: voyage}
            # - {name: CHAT_AGENT_DOCS_MODEL, value: voyage-3.5}
            # - {name: CHAT_AGENT_VOYAGE_API_KEY, valueFrom: {secretKeyRef: {name: chat-agent, key: voyage-key}}}
            # Vertex AI: CHAT_AGENT_DOCS_EMBEDDER=vertex, CHAT_AGENT_VERTEX_PROJECT,
            # CHAT_AGENT_DOCS_MODEL, and a Google identity allowed to call Vertex AI.
            - {name: CHAT_AGENT_PLUGIN_TOKEN, valueFrom: {secretKeyRef: {name: chat-agent, key: plugin-token}}}
          readinessProbe: {httpGet: {path: /healthz, port: 8080}}
          livenessProbe: {httpGet: {path: /healthz, port: 8080}}
          volumeMounts:
            - {name: tenant, mountPath: /etc/chat-agent}
            - {name: data, mountPath: /data}
      volumes:
        - name: tenant
          configMap: {name: chat-agent-tenant}   # the same tenant.json
        - name: data
          persistentVolumeClaim: {claimName: chat-agent-indexer}
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: chat-agent-indexer
spec:
  accessModes: [ReadWriteOnce]
  resources: {requests: {storage: 2Gi}}
---
apiVersion: v1
kind: Service
metadata:
  name: chat-agent-indexer
spec:
  selector: {app: chat-agent-indexer}
  ports: [{port: 8080, targetPort: 8080}]
```

The chat Deployment above reaches it through `CHAT_AGENT_DOCS_URL`. Keep the Service
internal (ClusterIP): the searches carry no credential.

Notes:

- At startup the bot clones the marketplace before it serves; the plugins the marketplace
  depends on are installed afterwards, in the background, so the liveness probe is not
  held.
- Each question is a CLI process; `CHAT_AGENT_MAX_CONCURRENT` (default 4) caps how many run
  at once. Size the pod's CPU and memory for that many CLIs plus a headless Chromium each.
- The indexer's `CHAT_AGENT_DOCS_MODEL_DIR` should be on a volume that survives restarts:
  the local model is downloaded there once and the vectors are kept there, so a restart
  only embeds what changed. With `onnx`, size the indexer's CPU for
  `CHAT_AGENT_DOCS_THREADS`; the chat pods need no CPU nor memory for the model.
- In HTTP mode the endpoint must be reachable by Google Chat over https.

Next: [configuration](configuration.md), then [usage](usage.md).
