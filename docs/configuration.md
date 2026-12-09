# Configuration

Two places: environment variables (how this install runs) and `tenant.json` (what makes
it one company's agent). Nothing customer-specific lives in the code or the image.

## Environment variables

The bot is four programs of the same image: `chat-agent` (the HTTP door, the image's
command), `chat-agent-pubsub` (the Pub/Sub door), `chat-agent-web` (the [web
chat](#web-chat)) and `chat-agent-indexer` (the [docs
indexer](#docs-search-search_docs), no chat). Each setting is an environment variable named
after the Go package that reads it (a capital inside a name becomes `__`, so `modelDirectory`
is `MODEL__DIRECTORY`). The `INTERNAL_PKG_` prefix is part of every name below; the table
leaves it out.

### Adapters

Each port picks one implementation. The defaults run everything in memory, replies go to the
log and anyone may call the door: that is local mode. A real install sets them all (the Helm
chart does).

| Variable | Default | Values |
|---|---|---|
| `DOMAIN_REPOSITORY_CREDENTIAL_IMPLEMENTATION` | `memory` | Where the user tokens live: `secretmanager`, `vault`, `kubernetes` ([token stores](#token-stores)) or `memory` |
| `DOMAIN_REPOSITORY_CONVERSATION_IMPLEMENTATION` | `memory` | The subjects' sessions: `gcs` or `memory` |
| `DOMAIN_REPOSITORY_OUTBOX_IMPLEMENTATION` | `memory` | Messages waiting for a person's first DM: `gcs` or `memory` |
| `DOMAIN_SERVICE_FILE_PUBLISHER_IMPLEMENTATION` | `none` | Images and files of the answer: `gcs` (signed links) or `none` |
| `DOMAIN_SERVICE_ATTACHMENT_DOWNLOADER_IMPLEMENTATION` | `none` | The message's attachments: `chat`, `web` or `none` |
| `DOMAIN_SERVICE_MESSAGE_REPLIER_IMPLEMENTATION` | `log` | Where replies go: `chat`, `web` or `log` |
| `DOMAIN_REPOSITORY_WEB_IMPLEMENTATION` | `memory` | The web chat's conversations and uploads: `gcs` or `memory` |
| `DOMAIN_SERVICE_REQUEST_VERIFIER_IMPLEMENTATION` | `anyone` | Who may call `POST /`: `chat` (Google Chat's ID token for the audience) or `anyone` |

### The bot

| Variable | Default | Meaning |
|---|---|---|
| `DOMAIN_SERVICE_TENANT_LOADER_FILE` | `tenant.json` (image: `/etc/chat-agent/tenant.json`) | The tenant config |
| `DOMAIN_SERVICE_MARKETPLACE_LOADER_URL` | — | Git URL of the marketplace. Required unless `..._ROOT` |
| `DOMAIN_SERVICE_MARKETPLACE_LOADER_REF` | `main` | Branch to follow |
| `DOMAIN_SERVICE_MARKETPLACE_LOADER_TOKEN` | — | Read token of a private marketplace |
| `DOMAIN_SERVICE_MARKETPLACE_LOADER_DIRECTORY` | `/tmp/marketplace` | Where the clones live |
| `DOMAIN_SERVICE_MARKETPLACE_LOADER_REFRESH__EVERY` | `5m` | How often to look for a new commit |
| `DOMAIN_SERVICE_MARKETPLACE_LOADER_ROOT` | — | A fixed local checkout instead of a clone; wins over the URL |
| `DOMAIN_SERVICE_QUESTION_ANSWERER_CHAIN_MAX__CONCURRENT` | `4` | Questions answered at once (at most 32, the agent users of the image); the others wait |
| `DOMAIN_SERVICE_QUESTION_ANSWERER_CHAIN_QUESTION__TIMEOUT` | `2m` | How long a question may run, counted from when it starts |
| `DOMAIN_SERVICE_QUESTION_ANSWERER_CHAIN_BROWSER` | — (image: `/usr/local/bin/browser-mcp`) | Command of the headless browser MCP; empty: no browser |
| `CLIENT_QUESTION_ANSWERER_AGENT_PROGRAM` | — (image: `/usr/local/bin/claude-agent`) | What runs as the agent CLI of each question; empty echoes the question (local mode) |
| `DOMAIN_SERVICE_AGENT_MCP_SERVERS_URL` | `http://127.0.0.1:8080/mcp` | The bot's MCP door (chat, docs, learning) as the agent's CLI reaches it |
| `DOMAIN_SERVICE_AGENT_PROXY_URL` | `http://127.0.0.1:8080/credentials` | The bot's credential paths as the agent's git and kubectl reach them |
| `DOMAIN_SERVICE_AGENT_PROXY_EGRESS` | `127.0.0.1:8089` | Address of the bot's egress proxy, the agent's `HTTPS_PROXY` |
| `CLIENT_LOGIN_GCP_TOKEN__URL` | `https://oauth2.googleapis.com/token` | Google's token endpoint, the only one a person's Google login is sent to |
| `CLIENT_LOGIN_GCP_CONTAINER__URL` | `https://container.googleapis.com` | The GKE API, where the clusters kubectl reaches through the bot are found |
| `CLIENT_LOGIN_GCP_TIMEOUT` | `30s` | How long finding a cluster may take |
| `DOMAIN_SERVICE_WEBHOOK_COMMAND_PUBLIC__URL` | `http://localhost:8080` | Public base URL of the bot, in the webhook URL the bot gives out |
| `DOMAIN_SERVICE_CREDENTIAL_OAUTH_PUBLIC__URL` | — | Public base URL of the OAuth callback (`<url>/oauth/callback`). Empty: the `oauth` tokens are off |
| `CLIENT_LOGIN_AI_GEMINI__CLIENT` | — | OAuth client id of the Gemini CLI (an installed app); empty: no Gemini login |
| `CLIENT_LOGIN_AI_GEMINI__SECRET` | — | The public client secret shipped inside the Gemini CLI |
| `CHAT_AGENT_AGENT_HOME` | `/home/agent` | `HOME` of the agent user (read by `claude-agent`; no `INTERNAL_PKG_` prefix) |
| `INTERNAL_APP_CHAT__AGENT_REST_HANDLER_AVATAR_FILE` | — | Image served at `GET /bot.png`, the Chat app avatar (PNG, JPEG, GIF or WebP); empty: the avatar built into the bot. A path that cannot be read stops the bot at startup (full name, no `INTERNAL_PKG_` prefix) |

### Google Cloud and Google Chat

| Variable | Default | Meaning |
|---|---|---|
| `CLIENT_GOOGLE_AUDIENCE` | — | The URL Chat calls, checked in its ID token (verifier `chat`) |
| `CLIENT_GOOGLE_CHAT__SERVICE__ACCOUNT` | — | Service account of the Chat app's project the pod impersonates to post; empty: the pod's own |
| `CLIENT_GOOGLE_BUCKET` | — | Bucket of the conversations, the outbox and the answer files (the `gcs` adapters) |
| `CLIENT_GOOGLE_IMAGE__SIGNER` | the Chat service account | Service account that signs the image and file links |
| `CLIENT_GOOGLE_TOKEN__PROJECT` | — | `secretmanager`: project of the Secret Manager |
| `CLIENT_GOOGLE_TIMEOUT` | `30s` | How long one call to a Google API may take |

The Pub/Sub door reads boost's own settings (no `INTERNAL_PKG_` prefix):
`BOOST_BOOTSTRAP_FUNCTION_ADAPTER_PUBSUB_SUBSCRIPTIONS` (the subscription of the Chat events)
and `BOOST_FACTORY_GCP_PUBSUB_API__OPTIONS_PROJECT__ID` (its project). The HTTP port of
`chat-agent` and `chat-agent-indexer` is `BOOST_FACTORY_ECHO_PORT` (default `8080`).

### Token stores

| Variable | Default | Meaning |
|---|---|---|
| `DATASTORE_CREDENTIAL_VAULT_ADDRESS` | — | `vault`: address of the Vault server. Required by that store |
| `DATASTORE_CREDENTIAL_VAULT_TOKEN__FILE` | — | `vault`: file with the Vault token, read on every call (the Vault Agent keeps it fresh). Required by that store |
| `DATASTORE_CREDENTIAL_VAULT_MOUNT` | `secret` | `vault`: mount of the KV v2 engine |
| `DATASTORE_CREDENTIAL_VAULT_NAMESPACE` | — | `vault`: Vault namespace (Vault Enterprise / HCP) |
| `DATASTORE_CREDENTIAL_VAULT_CA__FILE` | system CAs | `vault`: CA bundle that signs the Vault certificate |
| `DATASTORE_CREDENTIAL_VAULT_TIMEOUT` | `30s` | `vault`: how long one call may take |
| `DATASTORE_CREDENTIAL_KUBERNETES_NAMESPACE` | the pod's namespace | `kubernetes`: namespace of the token Secrets |
| `DATASTORE_CREDENTIAL_KUBERNETES_ACCOUNT` | `/var/run/secrets/kubernetes.io/serviceaccount` | `kubernetes`: folder of the pod's account |
| `DATASTORE_CREDENTIAL_KUBERNETES_TIMEOUT` | `30s` | `kubernetes`: how long one call may take |

### Docs search and learning queue

| Variable | Default | Meaning |
|---|---|---|
| `CLIENT_DOCS_REMOTE_URL` | — | Chat instances: base URL of the docs indexer (e.g. `http://chat-agent-indexer:8080`); empty: no `search_docs` |
| `CLIENT_DOCS_REMOTE_TIMEOUT` | `30s` | Chat instances: how long a search may take |
| `DOMAIN_SERVICE_DOCS_INDEXER_DIRECTORY` | `/var/lib/chat-agent/docs` | Indexer: folder of the vectors |
| `DOMAIN_SERVICE_DOCS_INDEXER_CHECK__EVERY` | `1m` | Indexer: how often it looks for a new marketplace commit |
| `CLIENT_DOCS_EMBEDDER_NAME` | `onnx` | Indexer: the embedding model, `onnx`, `voyage` or `vertex` |
| `CLIENT_DOCS_EMBEDDER_MODEL__DIRECTORY` | `/var/lib/chat-agent/model` | Indexer, `onnx`: folder of the model files |
| `CLIENT_DOCS_EMBEDDER_LIBRARY` | `/usr/lib/libonnxruntime.so` | Indexer, `onnx`: the onnxruntime library (in the image) |
| `CLIENT_DOCS_EMBEDDER_THREADS` | `1` | Indexer, `onnx`: CPU threads of the model |
| `CLIENT_DOCS_EMBEDDER_MODEL__HUB` | `https://huggingface.co` | Indexer, `onnx`: where the model files are downloaded from |
| `CLIENT_DOCS_EMBEDDER_MODEL` | — | Indexer: the model name for `voyage` (e.g. `voyage-3.5`) or `vertex` (e.g. `text-embedding-005`) |
| `CLIENT_DOCS_EMBEDDER_VOYAGE__KEY` | — | Indexer, `voyage`: the Voyage AI API key |
| `CLIENT_DOCS_EMBEDDER_VERTEX__PROJECT` | — | Indexer, `vertex`: the Google Cloud project |
| `CLIENT_DOCS_EMBEDDER_VERTEX__LOCATION` | `us-central1` | Indexer, `vertex`: its region, or `global` |
| `CLIENT_DOCS_EMBEDDER_TIMEOUT` | `2m` | Indexer, `voyage` and `vertex`: how long one embeddings call may take |
| `CLIENT_LEARNING_GITLAB_TOKEN` | — | GitLab token that opens learning items; empty: the agent cannot learn |
| `CLIENT_LEARNING_GITLAB_URL` | `https://gitlab.com` | GitLab host of the learning queue |
| `DOMAIN_SERVICE_LEARNING_NOTIFY` | — | Comma-separated emails told in Chat about each new learning item |
| `DOMAIN_SERVICE_LEARNING_CHECK__EVERY` | `5m` | How often the bot looks for learning items closed since the last look |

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
    "dependency_marketplaces": {"claude-plugins-official": "anthropics/claude-plugins-official"},
    "whole_marketplaces": [],
    "issues_project": "acme/learning",
    "docs_path": "docs",
    "messages": {"synced": "Marketplace at {commit}."},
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
| `dependency_marketplaces` | no | Marketplace name → what `claude plugin marketplace add` takes (`owner/repo` on GitHub) |
| `whole_marketplaces` | no | Of those, the ones whose every plugin is installed |
| `issues_project` | no | GitLab project (`group/project`) of the learning queue |
| `docs_path` | no | Marketplace folder indexed by `search_docs` |
| `tokens` | no | The user tokens of this company, below |
| `messages` | no | Message id → text that replaces a default text of the chat ([messages](#messages)) |

Exactly one tenant per file, and only the fields above: the bot refuses to start otherwise.

### User tokens

Each entry `<name>` of `tokens` adds the chat command `/token <name> <value>`. The value never
reaches the agent: it gets a stand-in in the environment variable `env`, and the bot's egress
proxy swaps it for the value only on requests to the token's `hosts`.

| Token field | Meaning |
|---|---|
| `env` | Required. Environment variable the agent gets the token's stand-in in |
| `hosts` | Hosts the token is sent to (`api.example.com`; `.example.com` for every subdomain). None: the token is never sent and the agent does not get it. An `oauth` token goes to its MCP server, a git host's to that host |
| `email_env` | Also pass the person's email in this variable (APIs whose basic auth is email + token) |
| `title` | Shown to the person (default `Token <name>`) |
| `steps` | Numbered steps shown to the person to make the token |
| `sample` | Start of a valid token, shown in the example `/token` line |
| `use` | Tells the agent what the token allows |
| `oauth` | The token is a per-user OAuth login to a remote MCP server, below. `env` is then optional (default `CHAT_AGENT_OAUTH_<NAME>`) |
| `check` | What a pasted value must look like; otherwise the bot does not save it and says why, below |
| `refresh` | The value is a login the bot keeps and renews with its refresh token, below. Not with `oauth` |

`claude`, `gemini` and `gemini_project` are built in: the AI logins and the person's own Google
Cloud project that Gemini answers run on (see [usage](usage.md)).

Variables the agent session gives meaning to:

- `CHAT_AGENT_GCP_CREDENTIALS`: the JSON that `gcloud auth application-default login`
  writes (`authorized_user`). It stays in the bot, which makes short-lived access tokens from
  it for Google's APIs (`*.googleapis.com`); gcloud (own config dir) reads a stand-in of one,
  and kubectl reaches GKE clusters through the bot (see
  [architecture](architecture.md#isolation)).
- `GITLAB_TOKEN` and `BITBUCKET_TOKEN`: they stay in the bot; git reaches
  `https://gitlab.com` and `https://bitbucket.org` through the bot, which adds the token.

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
expiry and the agent gets only a stand-in of the access token in `env`.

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
the browser, the provider sends them back to `<DOMAIN_SERVICE_CREDENTIAL_OAUTH_PUBLIC__URL>/oauth/callback`, and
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

### Messages

Every text a person reads in the chat has an id and an English default. `messages` replaces
any of them, for example to speak the company's language:

```json
"messages": {
  "usage": "Send me your question. /token adds your tokens; /ia and /model switch the AI and the model.",
  "synced": "Marketplace at {commit}."
}
```

`{name}` is a placeholder the bot fills in. A text must have exactly the placeholders of its
default, each as many times as wanted: the bot refuses to start on an unknown id or on a
missing or extra placeholder. Texts the agent reads (the attached files' list, the learning
request) are not messages. A token's own `title`, `steps` and `use` are set in `tokens`.

| Id | Placeholders | Default |
|---|---|---|
| `usage` | — | Send me your question in plain text (in a space, mention me with @). /token explains how to add your tokens; /ia switches the AI (claude or gemini); /model switches the model. I remember the subject: in a space, while it is the same thread; in private, until 30 min without a message or until you send /new. |
| `no_commands` | `{usage}` | I have no other commands, only /token, /ia, /model, /new and /sync. {usage} |
| `no_sync` | — | I do not refresh the marketplace here: it is fixed in this install. |
| `syncing` | — | Refreshing the marketplace... |
| `synced` | `{commit}` | Marketplace updated: {commit}. |
| `sync_failed` | `{error}` | I could not refresh the marketplace: {error} |
| `closed` | — | Subject closed: the next question starts from scratch. |
| `thread_subject` | — | Here the subject is the thread: to start from scratch, ask outside of it. |
| `close_failed` | `{error}` | I could not close the subject: {error} |
| `working` | — | ... |
| `answer_failed` | `{error}` | I could not answer: {error} |
| `credentials_failed` | `{error}` | I could not read your credentials: {error} |
| `welcome` | `{guides}` | Hi! I answer with your own account, never with a shared one. Before I answer, you still need to add:<br><br>{guides} |
| `welcome_in_space` | `{kinds}` `{private_only}` | Hi! I answer with your own account, never with a shared one. Before I answer, you still need to add: {kinds}. {private_only} |
| `private_only` | — | I only set up tokens in private, never in a space with other people: message me directly and I will show you the steps there. |
| `leaked` | `{private_only}` | The token you sent is visible in the space: revoke it and make a new one. {private_only} |
| `not_pasted` | `{guide}` `{kind}` | {kind} is not pasted: authorize it through the link.<br><br>{guide} |
| `no_oauth` | `{kind}` | I cannot connect {kind} in this install. |
| `paste_code` | — | Click the button, sign in and authorize. The page shows a code: copy it and paste it here, in a private message to me. |
| `token_rejected` | `{guide}` `{kind}` `{problem}` | I did not save your {kind} token: {problem}<br><br>{guide} |
| `token_saving` | `{kind}` | Saving your {kind} token... |
| `token_save_failed` | `{error}` `{kind}` | I could not save your {kind} token: {error} |
| `token_saved` | `{kind}` `{usage}` | Your {kind} token is saved. {usage} |
| `token_title` | `{kind}` | Token {kind} |
| `token_last_step` | `{kind}` `{sample}` | Here, in a private message to me, send /token {kind} followed by the token, like this: `/token {kind} {sample}...` |
| `oauth_last_step` | `{link}` | Open this link (only yours, valid for 1 hour) and authorize: {link} |
| `login_guide` | `{account}` `{button}` | *{button}*: sign in with {account}. |
| `not_a_file` | — | this is not the content of the file (it must start with { and end with }). |
| `incomplete_file` | — | the file came incomplete: copy all of it. |
| `wrong_file` | — | this is not the file the steps make. |
| `wrong_token` | — | this does not look like the token the steps make. |
| `not_a_login` | `{kind}` | this is not a {kind} login: paste what the steps copy. |
| `ia_help` | `{default}` `{ia}` `{names}` | Your AI: {ia}{default}. To switch, send /ia and the name: {names}. |
| `model_help` | `{default}` `{model}` `{names}` | Your model: {model}{default}. To switch, send /model and the name: {names}. |
| `default_mark` | — |  (default) |
| `list_or` | `{items}` `{last}` | {items} or {last} |
| `ia_needs_token` | `{guides}` `{ia}` | To use {ia}, first add:<br><br>{guides} |
| `ia_needs_token_in_space` | `{ia}` `{kind}` `{private_only}` | To use {ia}, first add the {kind} token. {private_only} |
| `ia_saving` | `{ia}` | Saving the AI {ia}... |
| `ia_save_failed` | `{error}` | I could not save the AI: {error} |
| `ia_saved` | `{ia}` | Done: I answer you with {ia}. |
| `model_of_other_ia` | `{ia}` `{model}` | {model} belongs to {ia}: send /ia {ia} first. |
| `model_saving` | `{model}` | Saving the model {model}... |
| `model_save_failed` | `{error}` | I could not save the model: {error} |
| `model_saved` | `{model}` | Done: I answer you with {model}. |
| `signing_in` | `{ia}` | Signing in to {ia}... |
| `sign_in_refused` | `{error}` `{guides}` `{ia}` | I did not sign in to {ia}: {error}.<br><br>{guides} |
| `sign_in_failed` | `{error}` `{ia}` | I could not sign in to {ia}: {error} |
| `signed_in` | `{ia}` | Done: {ia} is connected. Send your question. |
| `drive_unsupported` | `{names}` | I did not read {names}: I cannot open Google Drive files yet. Upload the file to the conversation instead. |
| `download_failed` | `{error}` `{name}` | I could not download the attachment {name}: {error} |
| `no_media` | — | this mode does not download attachments |
| `file_failed` | `{name}` | I could not deliver the file {name}. |
| `attachment_name` | — | the attachment |
| `files_header` | — | Files (links last 7 days) |
| `image_alt` | `{number}` | Image {number} of the answer |
| `gemini_no_model` | `{model}` | the model {model} is not available in Gemini. Switch it with /model (e.g. /model flash). |
| `claude_title` | — | Claude token (answers use your own Claude subscription) |
| `claude_step_1` | — | Install Claude Code on your computer (Windows, Mac or Linux): https://claude.com/claude-code |
| `claude_step_2` | — | Open the terminal (on Windows, PowerShell; on Mac, the Terminal app) and run: `claude setup-token` |
| `claude_step_3` | — | The browser opens: sign in with your Claude account and authorize. |
| `claude_step_4` | — | Back in the terminal, copy the token it shows (it starts with sk-ant-oat and lasts 1 year). |
| `claude_button` | — | Use Claude |
| `claude_account` | — | your Claude account (it needs a Claude subscription) |
| `gemini_title` | — | Gemini login (answers use your own Google account) |
| `gemini_step_1` | — | Install Node.js on your computer: https://nodejs.org |
| `gemini_step_2` | `{project}` | Open the terminal and run the command below. On Mac and Linux: `GOOGLE_CLOUD_PROJECT={project} npx -y @google/gemini-cli`<br>On Windows (PowerShell): `$env:GOOGLE_CLOUD_PROJECT="{project}"; npx -y @google/gemini-cli` |
| `gemini_step_2_no_project` | `{project}` | Open the terminal and run the command below, with your project ID (/token gemini_project) in place of {project}. On Mac and Linux: `GOOGLE_CLOUD_PROJECT={project} npx -y @google/gemini-cli`<br>On Windows (PowerShell): `$env:GOOGLE_CLOUD_PROJECT="{project}"; npx -y @google/gemini-cli` |
| `gemini_step_3` | — | Choose Sign in with Google, sign in with your company Google account and, when it shows Plan: Gemini Code Assist, leave with /quit. |
| `gemini_step_4` | — | Copy the whole content of the login file. On Mac and Linux: `cat ~/.gemini/oauth_creds.json`<br>On Windows (PowerShell): `Get-Content $env:USERPROFILE\.gemini\oauth_creds.json` |
| `gemini_button` | — | Use Gemini |
| `gemini_account` | — | your company Google account |
| `gemini_project_title` | — | Your Google Cloud project for Gemini (answers run on your own project) |
| `gemini_project_step_1` | — | Open https://console.cloud.google.com and, in the project picker at the top, choose the Google Cloud project where you use Gemini Code Assist. |
| `gemini_project_step_2` | — | Copy its project ID (the ID column, like my-project-123; not the project name). |
| `gemini_project_step_3` | — | You need the role Gemini for Google Cloud User (roles/cloudaicompanion.user) on that project; if Gemini answers permission denied, ask your Google Cloud admin for it. |
| `gemini_project_invalid` | — | this is not a Google Cloud project ID (like my-project-123: lowercase letters, digits and hyphens). |
| `webhook_help` | — | /webhook &lt;system&gt; (in private) makes the token a system uses to send messages through me; /webhook revoke &lt;system&gt; turns it off. Inside a group, /webhook alone shows the group id. |
| `webhook_space_id` | `{space}` | This group's id for the webhook: {space}. The system sends {"to": "{space}", "text": "..."}. |
| `webhook_private_only` | `{system}` | I only show webhook tokens in private: message me directly and send /webhook {system}. |
| `webhook_issued` | `{system}` `{token}` `{url}` | Token of the system {system} (keep it now, I do not show it again; making another one revokes this one):<br>{token}<br><br>POST {url}<br>Authorization: Bearer &lt;token&gt;<br>{"to": "the person's email" or "spaces/...", "text": "..."}<br><br>The person must have talked to me in private before; for a group, I must be in it. |
| `webhook_revoked` | `{system}` | Webhook of the system {system} revoked: the old token no longer works. |
| `webhook_bad_system` | — | Invalid system name: use lowercase letters, digits and hyphens (up to 40), for example monitoring-alerts. |
| `webhook_store_failed` | `{error}` | I could not store the token: {error} |
| `oauth_done` | `{kind}` | {kind} is connected. Go back to the chat and ask again. |
| `oauth_failed` | `{reason}` | I could not connect: {reason}. Ask for a new link in the chat. |
| `oauth_off` | — | OAuth is off |
| `oauth_incomplete` | — | incomplete authorization |
| `learning_opened` | `{link}` `{title}` | New request in the learning queue: &lt;{link}\|{title}&gt; |


## The marketplace

A git repository of Claude Code plugins, on any git host. The bot follows one branch
(`..._MARKETPLACE_LOADER_REF`) with `git ls-remote` every
`..._MARKETPLACE_LOADER_REFRESH__EVERY` and clones each new commit (`--depth 1`) into its own
folder under `..._MARKETPLACE_LOADER_DIRECTORY`, keeping only the current and the previous commit: a
question already running keeps reading its folder. `/sync` in the chat refreshes at once.

A private repository takes `..._MARKETPLACE_LOADER_TOKEN`. It goes to git as the header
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
shipped with the bot (`internal/pkg/domain/service/agent/session/instructions.md`).

### Browser

With `..._QUESTION_ANSWERER_CHAIN_BROWSER` set, each question gets a headless Chromium (in-memory
profile, nothing kept between questions). It may only open `allowed_sites` plus the origin
of every URL written in the marketplace plugins' text files.

## Docs search (`search_docs`)

The docs search is optional: without an indexer (no `CLIENT_DOCS_REMOTE_URL`) there is no
`search_docs` and nothing is loaded.

The index runs in its own process, the **indexer**, shared by every chat instance of the
company: the same image running `chat-agent-indexer`. Chat instances never load
the model nor keep vectors.

- **Indexer**: `chat-agent-indexer`, `..._DOCS_INDEXER_DIRECTORY`, the same marketplace
  variables and tenant file as the chat instances, and the tenant's `docs_path`. It keeps
  its own copy of the marketplace (no plugin is installed: no agent runs there), indexes
  every markdown file under `docs_path`, one vector per section (title to next title), with
  the model `CLIENT_DOCS_EMBEDDER_NAME` names. It serves only `GET /healthz` and
  `GET /docs/search?question=...&limit=...` (503 until the first index is built).
- **Chat instances**: `CLIENT_DOCS_REMOTE_URL` set to the indexer's base URL, and the same
  `docs_path`. They give the agent `search_docs` (to both Claude and Gemini) and send each
  search to the indexer; each hit is pointed at the file in the instance's own marketplace
  copy, so the agent can `Read` it.
- No `docs_path` or no `CLIENT_DOCS_REMOTE_URL`: no `search_docs`.

The embedding models (`CLIENT_DOCS_EMBEDDER_NAME`, settings under `CLIENT_DOCS_EMBEDDER_`):

| Name | Model | Settings | The docs' text |
|---|---|---|---|
| `onnx` (default) | voyage-4-nano (ONNX, int8) on the indexer's CPU | `THREADS`, `MODEL__DIRECTORY` | stays in the deployment |
| `voyage` | the Voyage AI API | `VOYAGE__KEY`, `MODEL` | is sent to Voyage AI |
| `vertex` | Vertex AI text embeddings, with the indexer's own Google identity | `VERTEX__PROJECT`, `VERTEX__LOCATION`, `MODEL` | is sent to Vertex AI |

A missing setting stops the indexer at startup. Another model is one package under
`internal/pkg/client/docs/embedder/` and one case in `embedder.go`.

- `onnx` downloads the model files once from Hugging Face (`onnx-community/voyage-4-nano-ONNX`,
  a pinned revision) into `MODEL__DIRECTORY`; the onnxruntime library is in the image; a `.ready` file marks the download done.
- The vectors are kept in `..._DOCS_INDEXER_DIRECTORY`, one file per model, by model and by the hash of each
  section: a restart or a new commit only embeds what is new, and another model embeds
  everything again.
- The indexer looks for a new marketplace commit to index every `..._DOCS_INDEXER_CHECK__EVERY` (1 minute); until the first
  index is built, `search_docs` tells the agent to grep the docs folder instead. An
  unreachable indexer makes `search_docs` return an error; the rest of the bot keeps
  working.
- The agent calls `search_docs` with a question and gets each matching file's path,
  section titles and a snippet, one hit per file.

## Learning queue

Set `CLIENT_LEARNING_GITLAB_TOKEN` (a GitLab token that may open and comment issues) and the
tenant's `issues_project`. The agent then gets two tools: `search` (looks for an open or
closed item that already covers a request) and `record` (opens an item, or adds to one).

- Each new item is told in Chat to the people in `DOMAIN_SERVICE_LEARNING_NOTIFY`.
- Every `DOMAIN_SERVICE_LEARNING_CHECK__EVERY` (5 minutes) the bot looks for items closed since the last look and tells, in Chat,
  the person who asked for each one.

The GitLab host is `CLIENT_LEARNING_GITLAB_URL`.

## Web chat

`chat-agent-web` serves the agent as a chat page of its own, for a company without Google
Chat or as a second door next to it (`CHAT_AGENT_CHANNEL=web` is this program; the Helm chart
runs it with `chat.mode=web`). It shares the receiver, the answerers, the token store, the
marketplace and the MCP door with the Chat doors; only the door, the replies and the
attachments are its own.

Set these with it:

| Variable | Value |
|---|---|
| `CHAT__AGENT__WEB_SERVER_WEB_PORT` | Port of the page, the API and the MCP door (default 8080; full name, no `INTERNAL_PKG_` prefix) |
| `INTERNAL_PKG_DOMAIN_SERVICE_MESSAGE_REPLIER_IMPLEMENTATION` | `web` |
| `INTERNAL_PKG_DOMAIN_SERVICE_ATTACHMENT_DOWNLOADER_IMPLEMENTATION` | `web` |
| `INTERNAL_PKG_DOMAIN_REPOSITORY_WEB_IMPLEMENTATION` | `gcs` (the bucket of `CLIENT_GOOGLE_BUCKET`) or `memory` |
| `INTERNAL_PKG_DOMAIN_SERVICE_AGENT_MCP_SERVERS_URL` | `http://127.0.0.1:<that port>/mcp` |
| `INTERNAL_PKG_DOMAIN_SERVICE_AGENT_PROXY_URL` | `http://127.0.0.1:<that port>/credentials` |

### Login

Every route but the page itself, `/healthz`, `/bot.png`, `/oauth/callback`, `/webhook` and
`/mcp/<server>` needs a login; neither do the agent's `/credentials/...` routes, which check
the question's own token. The logins are boost's echo login methods, each off until its
`enabled` is `true`; turn on one or more (in the chart, `chat.env` and `chat.secretEnv`). The
person is the login's email (its subject when it has none), lower-cased: the same person as
in Google Chat, with the same tokens.

| Method | Variables (`BOOST_FACTORY_ECHO_PLUGINS_` prefix left out) | For |
|---|---|---|
| OpenID Connect | `OIDC_ENABLED`, `OIDC_ISSUER`, `OIDC_CLIENT__ID`, `OIDC_CLIENT__SECRET`, `OIDC_REDIRECT__URL` (`<public url>/auth/oidc/callback`), `OIDC_ALLOWED__DOMAINS` | A "Sign in with ..." button (Google, Microsoft Entra, Okta, Keycloak, ...) |
| SAML 2.0 | `SAML_ENABLED`, `SAML_IDP__METADATA__URL`, `SAML_ENTITY__ID`, `SAML_ROOT__URL`, `SAML_CERTIFICATE`, `SAML_KEY`, `SAML_EMAIL__ATTRIBUTE`, `SAML_ALLOWED__DOMAINS` | A company IdP that speaks SAML |
| Password | `PASSWORD_ENABLED`, `PASSWORD_USERS` or `PASSWORD_FILE` (`<email>:<hash>` lines) | A sign-in form with local users |
| Trusted header | `HEADER_ENABLED`, `HEADER_HEADER` (default `X-Forwarded-Email`) and `HEADER_SECRET` or `HEADER_JWT__HEADER` | A login proxy in front of the bot (IAP, oauth2-proxy) |
| JWT | `JWT_ENABLED`, `JWT_JWKS__URL`, `JWT_ISSUER`, `JWT_AUDIENCE` | Clients that send `Authorization: Bearer <jwt>` |
| API key | `APIKEY_ENABLED`, `APIKEY_KEYS` (`<name>:<sha256 hex>`), `APIKEY_ACT__AS__HEADER` | Other systems calling the API for a person |

The browser logins (OpenID Connect, SAML, password form) keep a signed session cookie:
`BOOST_FACTORY_ECHO_PLUGINS_SESSION_KEY` (32 bytes or more, from a secret) is then required,
and `BOOST_FACTORY_ECHO_PLUGINS_SESSION_SECURE=false` only for local tests over http. With no
method on, every request but the public ones is refused.

### What it keeps

With `gcs`, under `<bucket>/<tenant>/web/`:

- `conversations/<id>.json`: one conversation, its owner and its messages.
- `users/<sha256(email)>/conversations.json`: the list of a person's conversations.
- `uploads/<id>`: a file sent with a message, read when the question runs.

Conversations stay until the person deletes them, so a bucket lifecycle rule that deletes
old objects must leave `<tenant>/web/conversations/` and `<tenant>/web/users/` out
(`matchesPrefix` on the other prefixes); `<tenant>/web/uploads/` may expire. Two replicas
writing the same person's list at once may lose one change: run one replica, or accept it.

### API

The page is plain HTML and JavaScript; other clients use the same routes. Requests and
answers are JSON.

| Route | What |
|---|---|
| `GET /api/me` | `{"user": "<email>"}` |
| `GET /api/conversations` | The person's conversations, newest first |
| `POST /api/conversations` | `{"title"}` → a new conversation (201) |
| `GET /api/conversations/:id/messages` | Its messages; another person's is 404 |
| `DELETE /api/conversations/:id` | Deletes it (204) |
| `POST /api/conversations/:id/messages`, `POST /api/messages` | `{"text", "attachments": [upload ids]}`, answers the person's message (201); without a conversation it starts one titled after the text |
| `POST /api/uploads` | Multipart field `file`, up to 20 MiB (413 over it) → `{"id", "name", "content_type"}` |
| `GET /api/events` | WebSocket: `{"type": "message" \| "conversation", ...}` out for each change of the person's conversations, `{"type": "send", "conversation", "text", "attachments"}` in; closed with 4401 without a login |
| `GET /auth/methods`, `GET /auth/me`, `GET /auth/logout` | boost's browser session |

The agent's answer comes as a `message` event; an answer still running carries
`"pending": true` and is replaced by the same message id when it ends. A webhook message to
a person's email posts into that person's newest web conversation (a person who never wrote
on the web gets the webhook's not found).

## Token stores

The user tokens (`/token`, the AI logins, the AI and model choices, webhook tokens) live in
one store, picked by `DOMAIN_REPOSITORY_CREDENTIAL_IMPLEMENTATION`. Each store reads its own settings; a missing
one refuses the start with its name. Permissions per store: [install](install.md#3-token-store).

| Store | Where | One user token is |
|---|---|---|
| `secretmanager` | GCP Secret Manager of `CLIENT_GOOGLE_TOKEN__PROJECT` | secret `chat-agent-<tenant>-user-<kind>-<sha256(email)[:32]>` |
| `vault` | HashiCorp Vault KV v2 at `DATASTORE_CREDENTIAL_VAULT_ADDRESS` | entry `<mount>/chat-agent/<tenant>/user/<kind>/<sha256(email)[:32]>`, key `token` |
| `kubernetes` | Kubernetes Secrets of the cluster the pod runs in, with the pod's account | Secret `chat-agent-<sha256(tenant/kind/email)[:40]>`, key `token` |

Another store (AWS Secrets Manager, Azure Key Vault, ...) is one package under
`internal/pkg/datastore/credential/` that implements `credential.Repository`, and one choice
of the implementation; nothing else changes.
