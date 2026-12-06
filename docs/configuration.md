# Configuration

Two places: environment variables (how this install runs) and `tenant.json` (what makes
it one company's agent). Nothing customer-specific lives in the code or the image.

## Environment variables

| Variable | Default | Meaning |
|---|---|---|
| `CHAT_AGENT_MARKETPLACE_URL` | — | Git URL of the marketplace. Required unless `CHAT_AGENT_MARKETPLACE_ROOT` |
| `CHAT_AGENT_MARKETPLACE_REF` | `main` | Branch to follow |
| `CHAT_AGENT_PLUGIN_TOKEN` | — | Read token of a private marketplace |
| `CHAT_AGENT_PLUGIN_DIR` | `/tmp/marketplace` | Where the clones live |
| `CHAT_AGENT_PLUGIN_REFRESH_MINUTES` | `5` | How often to look for a new commit |
| `CHAT_AGENT_MARKETPLACE_ROOT` | — | A fixed local checkout instead of a clone; wins over the URL |
| `CHAT_AGENT_TENANT_FILE` | `tenant.json` (image: `/etc/chat-agent/tenant.json`) | The tenant config |
| `CHAT_AGENT_LOCAL` | — | `1`: replies go to the log, no Chat auth, tokens and subjects in memory |
| `CHAT_AGENT_MODE` | `http` | `http` or `pubsub` (a chat instance), or `indexer` (the [docs indexer](#docs-search-search_docs), no chat) |
| `CHAT_AGENT_AUDIENCE` | — | The URL Chat calls, checked in its token. Required in HTTP mode outside local mode |
| `CHAT_AGENT_SUBSCRIPTION` | — | `projects/<p>/subscriptions/<s>` of the Chat events. Required in Pub/Sub mode |
| `CHAT_AGENT_PUBLIC_URL` | the audience | Public base URL, used in the webhook URL the bot gives out and in the OAuth callback (`<url>/oauth/callback`). Without it the `oauth` tokens are off |
| `CHAT_AGENT_CHAT_SERVICE_ACCOUNT` | — | Service account of the Chat app's project the pod impersonates to post |
| `CHAT_AGENT_CHAT_TIMEOUT` | `10` | Seconds of each call to the Chat and cloud APIs |
| `CHAT_AGENT_TOKEN_STORE` | `gcp-secret-manager` | Where the user tokens are kept: `gcp-secret-manager`, `vault` or `kubernetes` (see [token stores](#token-stores)). Ignored in local mode |
| `CHAT_AGENT_TOKEN_PROJECT` | — | `gcp-secret-manager`: project of the Secret Manager. Required by that store |
| `CHAT_AGENT_VAULT_ADDR` | — | `vault`: address of the Vault server. Required by that store |
| `CHAT_AGENT_VAULT_TOKEN_FILE` | — | `vault`: file with the Vault token, read on every call (the Vault Agent keeps it fresh). Required by that store |
| `CHAT_AGENT_VAULT_MOUNT` | `secret` | `vault`: mount of the KV v2 engine |
| `CHAT_AGENT_VAULT_NAMESPACE` | — | `vault`: Vault namespace (Vault Enterprise / HCP) |
| `CHAT_AGENT_VAULT_CA_FILE` | system CAs | `vault`: CA bundle that signs the Vault certificate |
| `CHAT_AGENT_TOKEN_NAMESPACE` | the pod's namespace | `kubernetes`: namespace of the token Secrets |
| `CHAT_AGENT_HISTORY_BUCKET` | — | Bucket of conversations, images, files and outbox |
| `CHAT_AGENT_IMAGE_SIGNER` | the Chat service account | Service account that signs the image and file links |
| `CHAT_AGENT_MAX_CONCURRENT` | `4` | Questions answered at once; the others wait |
| `CHAT_AGENT_QUESTION_TIMEOUT` | `120` | Seconds a question may run, counted from when it starts |
| `CHAT_AGENT_AGENT_CLI` | `chat-agent-session` next to the Python (image: `/usr/local/bin/claude-agent`) | What runs as the agent CLI of each question |
| `CHAT_AGENT_AGENT_HOME` | `/home/agent` | `HOME` of the agent user (read by `claude-agent`) |
| `CHAT_AGENT_BROWSER_MCP` | — (image: `/usr/local/bin/browser-mcp`) | Command of the headless browser MCP; unset: no browser |
| `CHAT_AGENT_DOCS_URL` | — | Chat instances: base URL of the docs indexer (e.g. `http://chat-agent-indexer:8080`); unset: no `search_docs` |
| `CHAT_AGENT_DOCS_MODEL_DIR` | — | Indexer: folder of the vectors (and of the local model). Required in indexer mode; ignored by chat instances |
| `CHAT_AGENT_DOCS_EMBEDDER` | `onnx` | Indexer: the embedding model, `onnx`, `voyage` or `vertex` ([docs search](#docs-search-search_docs)) |
| `CHAT_AGENT_DOCS_MODEL` | — | Indexer: the model name for `voyage` (e.g. `voyage-3.5`) or `vertex` (e.g. `text-embedding-005`) |
| `CHAT_AGENT_DOCS_THREADS` | `1` | Indexer, `onnx`: CPU threads of the local model |
| `CHAT_AGENT_VOYAGE_API_KEY` | — | Indexer, `voyage`: the Voyage AI API key |
| `CHAT_AGENT_VERTEX_PROJECT` | — | Indexer, `vertex`: the Google Cloud project |
| `CHAT_AGENT_VERTEX_LOCATION` | `us-central1` | Indexer, `vertex`: its region, or `global` |
| `CHAT_AGENT_ISSUE_TOKEN` | — | GitLab token that opens learning items; unset: the agent cannot learn |
| `CHAT_AGENT_GITLAB_URL` | `https://gitlab.com` | GitLab host of the learning queue |
| `CHAT_AGENT_LEARNING_NOTIFY` | — | Comma-separated emails told in Chat about each new learning item |
| `PORT` | `8080` | HTTP port |

## tenant.json

One file, one top key: the tenant name. Example with every field:

```json
{
  "acme": {
    "models": {"claude": "sonnet", "gemini": "flash"},
    "tools": ["Skill", "Read", "Grep", "Glob", "Bash", "WebFetch"],
    "max_turns": 40,
    "system_prompt": "You answer the people of Acme.",
    "credentials": ["claude"],
    "optional_credentials": ["tracker", "gcp", "gitlab"],
    "instructions": ".chat-agent/instructions.md",
    "allowed_sites": ["*.acme.example"],
    "gemini_project": "acme-gemini",
    "dependency_marketplaces": {"claude-plugins-official": "anthropics/claude-plugins-official"},
    "whole_marketplaces": [],
    "issues_project": "acme/learning",
    "docs_path": "docs",
    "tokens": {
      "tracker": {
        "env": "TRACKER_TOKEN",
        "email_env": "TRACKER_EMAIL",
        "title": "Tracker token",
        "steps": ["Open the tracker, Settings > Tokens, and create a read token."],
        "sample": "trk_",
        "use": "Read the person's tickets in the tracker."
      },
      "gitlab": {"env": "GITLAB_TOKEN", "title": "GitLab token", "sample": "glpat-"},
      "gcp": {"env": "CHAT_AGENT_GCP_CREDENTIALS", "title": "Google Cloud login", "sample": "{"}
    }
  }
}
```

| Field | Required | Meaning |
|---|---|---|
| top key | yes | Tenant name: 1-40 characters of `a-z`, `0-9` and inner `-`. Prefixes every secret and object |
| `models` | yes | Default model of each AI: Claude `opus`, `sonnet` or `haiku`; Gemini `pro`, `flash` or `flash-lite` |
| `tools` | yes | The closed list of agent tools. `Skill` is needed to load skills. The bot's MCP tools (browser, `search_docs`, learning, `send_message`) are added by the bot |
| `max_turns` | yes | Agent turns per question |
| `system_prompt` | yes | The agent's system prompt |
| `credentials` | yes | Kinds a person must save before any answer, usually `claude` (and/or `gemini`) |
| `optional_credentials` | no | Kinds used when saved; the agent asks for one only when a question needs it |
| `instructions` | no | The agent's instructions file, relative to the marketplace root (default `.chat-agent/instructions.md`) |
| `allowed_sites` | no | Sites the browser may always open (Playwright globs; a host without scheme means `*://host/**`) |
| `gemini_project` | no | Google Cloud project of the Gemini login; unset: each user's own |
| `dependency_marketplaces` | no | Marketplace name → what `claude plugin marketplace add` takes (`owner/repo` on GitHub) |
| `whole_marketplaces` | no | Of those, the ones whose every plugin is installed |
| `issues_project` | no | GitLab project (`group/project`) of the learning queue |
| `docs_path` | no | Marketplace folder indexed by `search_docs` |
| `tokens` | no | The user tokens of this company, below |

Exactly one tenant per file, and only the fields above: the bot refuses to start otherwise.

### User tokens

Each entry `<name>` of `tokens` adds the chat command `/token <name> <value>` and reaches
the agent in the environment variable `env`.

| Token field | Meaning |
|---|---|
| `env` | Required. Environment variable the agent gets the token in |
| `email_env` | Also pass the person's email in this variable (APIs whose basic auth is email + token) |
| `title` | Shown to the person (default `Token <name>`) |
| `steps` | Numbered steps shown to the person to make the token |
| `sample` | Start of a valid token, shown in the example `/token` line |
| `use` | Tells the agent what the token allows |
| `oauth` | The token is a per-user OAuth login to a remote MCP server, below. `env` is then optional (default `CHAT_AGENT_OAUTH_<NAME>`) |
| `check` | What a pasted value must look like; otherwise the bot does not save it and says why, below |
| `refresh` | The value is a login the bot keeps and renews with its refresh token, below. Not with `oauth` |

`claude` and `gemini` are built in: they are the AI logins (see [usage](usage.md)).

Variables the agent session gives meaning to:

- `CHAT_AGENT_GCP_CREDENTIALS`: the JSON that `gcloud auth application-default login`
  writes. The session writes it to a file of its own and points
  `GOOGLE_APPLICATION_CREDENTIALS`, gcloud (own config dir) and kubectl (own kubeconfig,
  `gke-gcloud-auth-plugin` with application default credentials) at it.
- `GITLAB_TOKEN` and `BITBUCKET_TOKEN`: git gets a credential helper for
  `https://gitlab.com` and `https://bitbucket.org` that answers with that token.

Any other `env` is just an environment variable that skills and tools can read.

### Checking a pasted token

`check` refuses a pasted value that cannot work, with the reason and the steps again.

| `check` field | Meaning |
|---|---|
| `equals` | Object of field → value the pasted JSON must have |
| `required` | Fields the pasted JSON must have, not empty |
| `pattern` | Regex the whole pasted value (trimmed) must match |
| `message` | The one answer for any problem (default: a generic reason) |

`equals` or `required` make the value a JSON object. For example, the file that
`gcloud auth application-default login` writes:

```json
"gcp": {
  "env": "CHAT_AGENT_GCP_CREDENTIALS",
  "check": {
    "equals": {"type": "authorized_user"},
    "required": ["client_id", "client_secret", "refresh_token"]
  }
}
```

### A pasted login the bot renews

With `refresh`, the person pastes a login: a JSON object with `access_token` and, to be
renewable, `refresh_token` and `expires_in` (seconds). It may be URL-encoded and may
come as a cookie, `<cookie>=<value>`; or it is a bare access token matching `bare`, which
works until it expires and is not renewed. The bot stores the whole login with its
expiry and the agent gets only the access token in `env`.

The bot renews the login `margin` seconds before it expires by POSTing `body` to `url`,
each string `{refresh_token}` in it replaced by the refresh token, and stores the new
login (a new refresh token included) after every renewal. The refresh token may be
single use and the pasted login may be the person's own browser session, which renews it
too; so the bot also renews it once right when it is saved (`on_save`) and keeps a
refresh token nobody else has. Only one renewal per person and token runs at a time. A
refused renewal (4xx) is logged with its status and the first 200 characters of the
answer, never a token; the access token is used until it expires and then the person is
asked to paste a new login. While the endpoint fails (5xx, no answer, no login in it),
the saved token is kept.

| `refresh` field | Meaning |
|---|---|
| `url` | Required. Renewal endpoint |
| `body` | Required. Body of the renewal POST, with `{refresh_token}` where the token goes |
| `form` | `true`: send `body` as a form, not JSON |
| `answer` | Dot path of the new login in the answer (default: the whole answer). A string there is read as a JSON login |
| `margin` | Seconds before expiry to renew (default 300) |
| `on_save` | Renew once when saved (default `true`) |
| `cookie` | Cookie name the pasted value may start with (`<cookie>=`) |
| `bare` | Regex of a bare access token the person may paste instead |

A pasted value that is no login is refused (the `check` `message`, when set, is the
answer). For example, a portal whose renewal answers `{"jsonToken": "<login JSON>"}`:

```json
"portal": {
  "env": "PORTAL_TOKEN",
  "title": "Portal login",
  "steps": ["Sign in to the portal and copy the value of the portal.token cookie."],
  "sample": "portal.token=",
  "refresh": {
    "url": "https://portal.example.com/auth/refresh",
    "body": {"refreshToken": "{refresh_token}"},
    "answer": "jsonToken",
    "margin": 3600,
    "cookie": "portal.token",
    "bare": "[A-Za-z0-9._-]{20,}"
  }
}
```

### OAuth login to a remote MCP server

A token with `oauth` is not pasted: `/token <name>` (and the guide the agent shows when it
is missing) gives the person a link, only theirs and valid for 1 hour. They authorize in
the browser, the provider sends them back to `<CHAT_AGENT_PUBLIC_URL>/oauth/callback`, and
the bot saves the tokens in the user tokens store. Each question then reaches the MCP
server as the person: the access token goes in its `Authorization: Bearer` header (never in
the agent's shell), refreshed 5 minutes before it expires. When the refresh is refused, the
person gets a new link.

The server must allow dynamic client registration with no secret
(`token_endpoint_auth_method: none`), PKCE S256 and the `authorization_code` and
`refresh_token` grants. The bot registers once per process with the callback above as its
redirect URI. The `state` of each link is signed with a key the bot makes on first use and
keeps in the user tokens store (user `chat-agent-bot`, kind `oauth-state-key`), so any
replica takes the callback.

| `oauth` field | Meaning |
|---|---|
| `mcp_url` | Required. The MCP server (streamable HTTP) the agent calls with the token |
| `authorize` | Required. Authorization endpoint |
| `token` | Required. Token endpoint |
| `register` | Required. Dynamic client registration endpoint |
| `scope` | Scope asked in the registration and the link |
| `resource` | Resource indicator (RFC 8707) sent in the link and the token requests |
| `params` | Extra query parameters of the authorization link |

```json
"tokens": {
  "metrics": {
    "title": "Metrics login",
    "steps": ["You need an account on the metrics provider."],
    "use": "The metrics MCP server answers as the person.",
    "oauth": {
      "mcp_url": "https://mcp.example.com/mcp",
      "authorize": "https://auth.example.com/oauth/authorize",
      "token": "https://auth.example.com/oauth/token",
      "register": "https://auth.example.com/oauth/register",
      "scope": "mcp:read",
      "resource": "https://mcp.example.com"
    }
  }
}
```

## The marketplace

A git repository of Claude Code plugins, on any git host. The bot follows one branch
(`CHAT_AGENT_MARKETPLACE_REF`) with `git ls-remote` every
`CHAT_AGENT_PLUGIN_REFRESH_MINUTES` and clones each new commit (`--depth 1`) into its own
folder under `CHAT_AGENT_PLUGIN_DIR`, keeping only the current and the previous commit: a
question already running keeps reading its folder. `/sync` in the chat refreshes at once.

A private repository takes `CHAT_AGENT_PLUGIN_TOKEN`. It goes to git as the header
`Authorization: Basic base64(x-access-token:<token>)`, set through git's environment, never
in the URL, a command line, the folder or the logs. GitHub and GitLab accept a token that
way.

Layout:

```
.claude-plugin/marketplace.json     {"name": "acme", "plugins": [{"source": "./plugins/team"}]}
plugins/team/.claude-plugin/plugin.json
plugins/team/skills/<skill>/SKILL.md
.chat-agent/instructions.md         the agent's instructions (field `instructions`)
docs/                               the company docs (field `docs_path`)
```

A plugin's `plugin.json` may declare plugins of other marketplaces it needs:

```json
{"dependencies": [{"name": "superpowers", "marketplace": "claude-plugins-official"}]}
```

On each refresh the bot installs (user scope, in the agent's `HOME`) and updates every
declared dependency, adding its marketplace from `dependency_marketplaces`. A failure
there is logged and the plugins already installed stay.

### Instructions

The file at `instructions` is copied into each question's folder as `CLAUDE.md` (Claude)
or `GEMINI.md` (Gemini). Without a readable file there, the agent uses the instructions
shipped with the bot (`src/chat_agent/agent_claude.md`).

### Browser

With `CHAT_AGENT_BROWSER_MCP` set, each question gets a headless Chromium (in-memory
profile, nothing kept between questions). It may only open `allowed_sites` plus the origin
of every URL written in the marketplace plugins' text files.

## Docs search (`search_docs`)

The docs search is optional: without an indexer (no `CHAT_AGENT_DOCS_URL`) there is no
`search_docs` and nothing is loaded.

The index runs in its own process, the **indexer**, shared by every chat instance of the
company: the same image started with `CHAT_AGENT_MODE=indexer`. Chat instances never load
the model nor keep vectors.

- **Indexer**: `CHAT_AGENT_MODE=indexer`, `CHAT_AGENT_DOCS_MODEL_DIR`, the same marketplace
  variables and tenant file as the chat instances, and the tenant's `docs_path`. It keeps
  its own copy of the marketplace (no plugin is installed: no agent runs there), indexes
  every markdown file under `docs_path`, one vector per section (title to next title), with
  the model `CHAT_AGENT_DOCS_EMBEDDER` names. It serves only `GET /healthz` and
  `GET /docs/search?question=...&limit=...` (503 until the first index is built).
- **Chat instances**: `CHAT_AGENT_DOCS_URL` set to the indexer's base URL, and the same
  `docs_path`. They give the agent `search_docs` (to both Claude and Gemini) and send each
  search to the indexer; each hit is pointed at the file in the instance's own marketplace
  copy, so the agent can `Read` it.
- No `docs_path` or no `CHAT_AGENT_DOCS_URL`: no `search_docs`.

The embedding models (`CHAT_AGENT_DOCS_EMBEDDER`):

| Name | Model | Settings | The docs' text |
|---|---|---|---|
| `onnx` (default) | voyage-4-nano (ONNX, int8) on the indexer's CPU | `CHAT_AGENT_DOCS_THREADS` | stays in the deployment |
| `voyage` | the Voyage AI API | `CHAT_AGENT_VOYAGE_API_KEY`, `CHAT_AGENT_DOCS_MODEL` | is sent to Voyage AI |
| `vertex` | Vertex AI text embeddings, with the indexer's own Google identity | `CHAT_AGENT_VERTEX_PROJECT`, `CHAT_AGENT_VERTEX_LOCATION`, `CHAT_AGENT_DOCS_MODEL` | is sent to Vertex AI |

A missing setting stops the indexer at startup. Another model is one adapter (an
`Embedder`) and one line in `adapters/embedders.py`.

- `onnx` downloads the model files once from Hugging Face (`onnx-community/voyage-4-nano-ONNX`,
  a pinned revision) into the folder; a `.ready` file marks the download done.
- The vectors are kept in `vectors.db` in the same folder, by model and by the hash of each
  section: a restart or a new commit only embeds what is new, and another model embeds
  everything again.
- The indexer looks for a new marketplace commit to index every 60 seconds; until the first
  index is built, `search_docs` tells the agent to grep the docs folder instead. An
  unreachable indexer makes `search_docs` return an error; the rest of the bot keeps
  working.
- The agent calls `search_docs` with a question and gets each matching file's path,
  section titles and a snippet, one hit per file.

## Learning queue

Set `CHAT_AGENT_ISSUE_TOKEN` (a GitLab token that may open and comment issues) and the
tenant's `issues_project`. The agent then gets two tools: `search` (looks for an open or
closed item that already covers a request) and `record` (opens an item, or adds to one).

- Each new item is told in Chat to the people in `CHAT_AGENT_LEARNING_NOTIFY`.
- Every 5 minutes the bot looks for items closed since the last look and tells, in Chat,
  the person who asked for each one.

The GitLab host is `CHAT_AGENT_GITLAB_URL`.

## Token stores

The user tokens (`/token`, the AI logins, the AI and model choices, webhook tokens) live in
one store, picked by `CHAT_AGENT_TOKEN_STORE`. Each store reads its own settings; a missing
one refuses the start with its name. Permissions per store: [install](install.md#3-token-store).

| `CHAT_AGENT_TOKEN_STORE` | Where | One user token is |
|---|---|---|
| `gcp-secret-manager` | GCP Secret Manager of `CHAT_AGENT_TOKEN_PROJECT` | secret `chat-agent-<tenant>-user-<kind>-<sha256(email)[:32]>` |
| `vault` | HashiCorp Vault KV v2 at `CHAT_AGENT_VAULT_ADDR` | entry `<mount>/chat-agent/<tenant>/user/<kind>/<sha256(email)[:32]>`, key `token` |
| `kubernetes` | Kubernetes Secrets of the cluster the pod runs in, with the pod's account | Secret `chat-agent-<sha256(tenant/kind/email)[:40]>`, key `token` |

Another store (AWS Secrets Manager, Azure Key Vault, ...) is one module in
`src/chat_agent/adapters/` with an `open_store(env, tenant, timeout)` and one line in
`adapters/token_stores.py`; nothing else changes.
