# Install

chat-agent runs as one container: a FastAPI server that receives Google Chat events and
starts one agent CLI process (Claude or Gemini) per question. This page covers the image,
the Google Cloud resources, the Google Chat app and the Helm chart.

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

The avatar the Chat app shows (`GET /bot.png`) is built into the bot. A tenant's own image
goes in the same Dockerfile, with the variable that points the bot at it:

```dockerfile
COPY avatar.png /usr/share/chat-agent/bot.png
ENV INTERNAL_APP_CHAT__AGENT_REST_HANDLER_AVATAR_FILE=/usr/share/chat-agent/bot.png
```

Not under `/etc/chat-agent`: the Helm chart mounts the tenant ConfigMap over that folder,
which would hide the file. A path that cannot be read stops the bot at startup.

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

The image holds the bot (Go: `chat-agent`, `chat-agent-pubsub`, `chat-agent-indexer` and
`agent-session` in `/usr/local/bin`, with the onnxruntime library) and everything the agent
may run: the Claude CLI, Gemini CLI 0.71.1, Playwright MCP 0.0.86 on
`chromium-headless-shell`, git, Node/npm, Java 21 and Maven, Go and golangci-lint, helm,
kubectl, gcloud with `gke-gcloud-auth-plugin`, ripgrep, jq, Graphviz, and matplotlib,
openpyxl and python-docx on the system Python.

Defaults set by the image:

| Variable | Value |
|---|---|
| `INTERNAL_PKG_DOMAIN_SERVICE_TENANT_LOADER_FILE` | `/etc/chat-agent/tenant.json` |
| `INTERNAL_PKG_CLIENT_QUESTION_ANSWERER_AGENT_PROGRAM` | `/usr/local/bin/claude-agent` |
| `INTERNAL_PKG_DOMAIN_SERVICE_QUESTION_ANSWERER_CHAIN_BROWSER` | `/usr/local/bin/browser-mcp` |

The entrypoint is `tini`, which reaps the processes each question leaves behind, and the
command is `/usr/local/bin/chat-agent` (HTTP, port `BOOST_FACTORY_ECHO_PORT`, default
8080); the Pub/Sub door and the indexer are the same image with the command
`/usr/local/bin/chat-agent-pubsub` or `/usr/local/bin/chat-agent-indexer`. The container runs as user `bot` (uid 1000).

### The users

- `bot` (uid 1000) runs the server and holds the pod's cloud identity.
- `agent` (uid 1001) installs the plugins. Its `HOME` is `CHAT_AGENT_AGENT_HOME` (default
  `/home/agent`); keep it on a volume and the plugins installed there survive a restart.
- `agent1`..`agent32` (uids 1002-1033) run the questions: each running question gets one of
  its own, so no question reads another's `/proc/<pid>/environ`, files or `HOME`. At most 32
  questions run at once (`INTERNAL_PKG_DOMAIN_SERVICE_QUESTION_ANSWERER_CHAIN_MAX__CONCURRENT`
  must stay at or below it).
- `/usr/local/bin/claude-agent` switches to the question's user with a `setpriv` that only
  the `bot` group may run, drops the bot's groups and every capability, so the agent never
  becomes `bot` again.

The agent must not reach the metadata server, or it would get the pod's token. The pod
does that with an iptables rule (see the pod below). The bot also removes its own
settings (`INTERNAL_PKG_*`, `BOOST_*`, `CHAT_AGENT_*`; the marketplace token among them) from
the agent's environment.

## 2. Google Cloud resources

The bot uses the runtime's default credentials (Workload Identity on GKE). Give that
account:

| Resource | Setting | What the account needs |
|---|---|---|
| Secret Manager in one project (token store `secretmanager`) | `INTERNAL_PKG_CLIENT_GOOGLE_TOKEN__PROJECT` | Create secrets, add versions and read them (each user token is a secret) |
| A GCS bucket (the `gcs` adapters) | `INTERNAL_PKG_CLIENT_GOOGLE_BUCKET` | Read, write and delete objects |
| A service account that signs links (optional) | `INTERNAL_PKG_CLIENT_GOOGLE_IMAGE__SIGNER` | The pod account may call its `signBlob` (Service Account Token Creator); it reads the bucket |
| The Chat app's service account (optional) | `INTERNAL_PKG_CLIENT_GOOGLE_CHAT__SERVICE__ACCOUNT` | The pod account may impersonate it (Service Account Token Creator) |
| A Pub/Sub subscription (Pub/Sub mode) | `BOOST_BOOTSTRAP_FUNCTION_ADAPTER_PUBSUB_SUBSCRIPTIONS` | Subscriber on it |

What the bot stores:

- With the `secretmanager` token store, secrets `chat-agent-<tenant>-user-<kind>-<hash>`, labels `app=chat-agent` and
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

Without the `gcs` adapters ([adapters](configuration.md#adapters)) nothing is remembered
between restarts and answers carry no images or files. Without
`INTERNAL_PKG_CLIENT_GOOGLE_IMAGE__SIGNER`, the links are signed by
`INTERNAL_PKG_CLIENT_GOOGLE_CHAT__SERVICE__ACCOUNT`.

The tenant name prefixes every secret and object, so several tenants may share one
project and one bucket.

## 3. Token store

`INTERNAL_PKG_DOMAIN_REPOSITORY_CREDENTIAL_IMPLEMENTATION` picks where the user tokens live ([token
stores](configuration.md#token-stores)). What each store needs:

- `secretmanager` (the chart's default): the Secret Manager permissions of section 2.
- `vault`: a KV v2 engine (`INTERNAL_PKG_DATASTORE_CREDENTIAL_VAULT_MOUNT`, default
  `secret`) and a Vault token in `INTERNAL_PKG_DATASTORE_CREDENTIAL_VAULT_TOKEN__FILE`, usually written and renewed by the Vault Agent
  injector. Its policy:

  ```hcl
  path "secret/data/chat-agent/*" {
    capabilities = ["create", "read", "update"]
  }
  ```

- `kubernetes`: the pod's own account may handle Secrets in the token namespace
  (`INTERNAL_PKG_DATASTORE_CREDENTIAL_KUBERNETES_NAMESPACE`, default the pod's). Keep that namespace for the bot: who
  can read Secrets there reads every user token. For the same reason the agent users (uids 1001-1033)
  must not reach the cluster API with the pod's account. The chart (section 5) creates the
  Role below and blocks the API for the agent; without the chart, add an init container whose
  command is
  `sh -c 'iptables -A OUTPUT -m owner --uid-owner 1001-1033 -d "$KUBERNETES_SERVICE_HOST" -j REJECT'`.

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
   - **HTTP endpoint URL**: `https://<public host>/`. Set `INTERNAL_PKG_CLIENT_GOOGLE_AUDIENCE` to that
     same URL: the bot checks that each request carries a Google Chat ID token
     (issuer `chat@system.gserviceaccount.com`) for that audience, and answers 401
     otherwise (`INTERNAL_PKG_DOMAIN_SERVICE_REQUEST_VERIFIER_IMPLEMENTATION=chat`).
   - **Cloud Pub/Sub**: a topic Chat publishes to and a subscription on it. Run
     `chat-agent-pubsub` with `BOOST_BOOTSTRAP_FUNCTION_ADAPTER_PUBSUB_SUBSCRIPTIONS=<name>`
     and `BOOST_FACTORY_GCP_PUBSUB_API__OPTIONS_PROJECT__ID=<project>`. The bot pulls the
     events and needs no public endpoint; its port serves only `GET /healthz` and the
     agent's MCP servers, inside the pod (no `/webhook`, no OAuth callback).
4. Slash commands (optional): `/token`, `/ia`, `/model`, `/new`, `/sync`, `/webhook`. The
   bot also takes them typed as plain text starting with `/`, so registering them only
   adds them to Chat's menu.

The bot posts with the `chat.bot` scope. That scope only works for a service account of
the Chat app's project: when the pod runs in another project, set
`INTERNAL_PKG_CLIENT_GOOGLE_CHAT__SERVICE__ACCOUNT` to a service account of the app's project and let the
pod account impersonate it.

## 5. The pod (Helm chart)

Each version tag also publishes the chart `oci://ghcr.io/xgodev/charts/chat-agent`, version
`<tag without v>`, whose image defaults to the same tag. The chart is in `charts/chat-agent`;
its values, with what each one does, are in `charts/chat-agent/values.yaml`.

Example `values.yaml`. Replace the names and the URLs:

```yaml
serviceAccount:
  annotations:
    iam.gke.io/gcp-service-account: chat-agent@acme-chat-agent.iam.gserviceaccount.com
tenant:
  config:                      # the tenant.json of the configuration page
    acme:
      models: {claude: sonnet}
existingSecret: chat-agent     # every secret value below is a key of this Secret
marketplace:
  url: https://github.com/acme/marketplace.git
  tokenKey: plugin-token
tokenStore:
  type: secretmanager          # or vault, or kubernetes (the chart adds its Role)
chat:
  env:
    INTERNAL_PKG_CLIENT_GOOGLE_AUDIENCE: https://chat-agent.acme.example/
    INTERNAL_PKG_CLIENT_GOOGLE_TOKEN__PROJECT: acme-chat-agent
    INTERNAL_PKG_CLIENT_GOOGLE_BUCKET: acme-chat-agent-history
  secretEnv:
    INTERNAL_PKG_CLIENT_LEARNING_GITLAB_TOKEN: issue-token
ingress:
  enabled: true                # Google Chat calls the pod over https
  host: chat-agent.acme.example
  tlsSecret: chat-agent-tls
```

```bash
kubectl -n chat-agent create secret generic chat-agent --from-literal=plugin-token=... --from-literal=issue-token=...
helm install chat-agent oci://ghcr.io/xgodev/charts/chat-agent --version 0.1.0 -n chat-agent -f values.yaml
```

What the chart deploys:

- The chat Deployment, with the init container that refuses the metadata server to the agent
  users (uids 1001-1033), and also the cluster API when `tokenStore.type` is `kubernetes`.
- Its Service (http mode; none in `chat.mode: pubsub`) and, with `ingress.enabled`, the Ingress.
- The ServiceAccount, and for the `kubernetes` token store the Role and RoleBinding of section 3,
  in `tokenStore.namespace` (default the release namespace).
- The tenant ConfigMap from `tenant.config`, or the existing one named by `tenant.existingConfigMap`.

Any other variable of the [configuration](configuration.md) goes in `chat.env` (a value) or
`chat.secretEnv` (a key of `existingSecret`).

### The docs indexer (optional)

With a `docs_path` in the tenant, `search_docs` needs one indexer per company, shared by
every chat instance: the same image running `chat-agent-indexer`, with a volume for the model and the
vectors. With the default local model (`onnx`) it needs no cloud identity, no token store
and no Chat access. `indexer.enabled: true` deploys it with its volume
(`indexer.persistence`) and its internal Service, and points the chat instances at it
(`INTERNAL_PKG_CLIENT_DOCS_REMOTE_URL`):

```yaml
indexer:
  enabled: true
  env:
    INTERNAL_PKG_CLIENT_DOCS_EMBEDDER_THREADS: "2"
    # Or a cloud model instead of the local one:
    # INTERNAL_PKG_CLIENT_DOCS_EMBEDDER_NAME: voyage
    # INTERNAL_PKG_CLIENT_DOCS_EMBEDDER_MODEL: voyage-3.5
  # secretEnv:
  #   INTERNAL_PKG_CLIENT_DOCS_EMBEDDER_VOYAGE__KEY: voyage-key
  # Vertex AI: INTERNAL_PKG_CLIENT_DOCS_EMBEDDER_NAME=vertex, ..._VERTEX__PROJECT,
  # ..._MODEL, and a Google identity allowed to call Vertex AI.
```

Keep the indexer's Service internal (ClusterIP, as the chart makes it): the searches carry no
credential.

Notes:

- At startup the bot clones the marketplace before it serves; the plugins the marketplace
  depends on are installed afterwards, in the background, so the liveness probe is not
  held.
- Each question is a CLI process; `INTERNAL_PKG_DOMAIN_SERVICE_QUESTION_ANSWERER_CHAIN_MAX__CONCURRENT` (default 4) caps how many run
  at once. Size the pod's CPU and memory for that many CLIs plus a headless Chromium each.
- The indexer's model and vectors folders (the chart puts both on its volume) should be on a volume that survives restarts:
  the local model is downloaded there once and the vectors are kept there, so a restart
  only embeds what changed. With `onnx`, size the indexer's CPU for
  `INTERNAL_PKG_CLIENT_DOCS_EMBEDDER_THREADS`; the chat pods need no CPU nor memory for the model.
- In HTTP mode the endpoint must be reachable by Google Chat over https.

Next: [configuration](configuration.md), then [usage](usage.md).
