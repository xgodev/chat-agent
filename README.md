# chat-agent

An AI agent (Claude or Gemini) inside a company's Google Chat, or in its own web chat page. People ask in plain text; the agent
answers with the company's own skills (a marketplace of Claude Code plugins in git), using the
asker's own AI account and the asker's own tokens. One image serves any company: what makes it one
company's agent is a `tenant.json` and a marketplace, never code.

## Why

A company that wants an AI assistant in its chat runs into four problems:

1. **A shared AI account.** One bot account answering everyone means one bill, one rate limit and
   no idea who asked what. Here each person logs in with their own Claude or Gemini account, once,
   in a private chat.
2. **A shared system access.** A bot with its own token to GitLab, Google Cloud or an internal API
   sees everything, for everyone. Here each person saves their own tokens (`/token gitlab ...`) and
   the agent acts with that person's access only.
3. **Knowledge that rots in the bot.** Prompts and integrations coded into a bot drift from how the
   company works. Here the company keeps its skills, instructions and docs in a git repository it
   owns; the bot follows its branch, and a new commit is live in minutes (or at once with `/sync`).
4. **One bot per company.** The core knows no company: token kinds, models, tools, allowed sites,
   docs and the learning queue are tenant config.

## How it works

```mermaid
flowchart LR
    person["Person<br/>(Google Chat)"]
    system["Other systems<br/>(monitoring, CI)"]

    subgraph pod["chat-agent pod"]
        bot["bot (uid 1000)<br/>server, commands,<br/>credentials, subjects"]
        agent["agent (uid 1001)<br/>one Claude or Gemini<br/>CLI per question"]
        browser["headless Chromium<br/>(per question)"]
        docs["search_docs<br/>(asks the indexer)"]
    end

    subgraph gcp["Google Cloud"]
        chat["Chat API"]
        sm[("Secret Manager<br/>user tokens")]
        gcs[("GCS bucket<br/>sessions, images,<br/>files, outbox")]
        ps[("Pub/Sub<br/>(optional)")]
    end

    mkt[("Marketplace<br/>git repo")]
    gitlab[("GitLab<br/>learning queue")]
    ai["Claude / Gemini<br/>(person's account)"]

    person -- "message" --> chat
    chat -- "HTTP POST / or Pub/Sub" --> bot
    chat -.-> ps -.-> bot
    system -- "POST /webhook" --> bot
    bot -- "post / update answer" --> chat
    bot <--> sm
    bot <--> gcs
    bot -- "git ls-remote + clone" --> mkt
    bot -- "issues" --> gitlab
    bot -- "spawn with the person's<br/>tokens as env vars" --> agent
    agent --> ai
    agent --> browser
    agent -- "MCP" --> docs
```

### Components

| Component | What it does |
|---|---|
| Doors (`chat-agent`, `chat-agent-pubsub`) | Receive the Google Chat event: `POST /` checked against Chat's ID token, or pulled from a Pub/Sub subscription (no public endpoint). |
| Receiver (`domain/service/message/receiver`) | Commands, the person's AI/model/tokens, subjects and attachments. Answers `...` at once (Chat waits ~30 s) and the real answer later. |
| Answerer chain (`domain/service/question/answerer`) | Caps questions at once (`..._CHAIN_MAX__CONCURRENT`), caps each one's time (`..._CHAIN_QUESTION__TIMEOUT`), routes to Claude or Gemini. |
| Claude / Gemini (`client/question/answerer`) | Run the Claude CLI or the Gemini CLI with every marketplace skill and the bot's tools (an MCP door on the pod's own port). |
| `agent-session` (`domain/service/agent/session`) | Runs as the `agent` user: an empty folder per question, the person's tokens, gcloud/kubectl/git set up, the saved session; deletes it all at the end. |
| Marketplace (`domain/service/marketplace`, `datastore/marketplace/git`) | Follows the marketplace branch, clones each new commit, installs the plugins it depends on. |
| Repositories (`domain/repository`) | Credentials, conversations, outbox. Secret Manager, Vault, Kubernetes Secrets and GCS are implementations chosen by config; another store is another implementation. |

The `agent` user never gets the pod's cloud identity: the pod's iptables refuses it the metadata
server, the switch to it drops every capability, and the bot strips its own settings
(`INTERNAL_PKG_*`, `BOOST_*`, `CHAT_AGENT_*`; the marketplace token among them) from the agent's environment.

### A question, end to end

```mermaid
sequenceDiagram
    actor P as Person
    participant C as Google Chat
    participant B as bot
    participant S as Secret Manager
    participant G as GCS
    participant A as agent CLI

    P->>C: "how many orders failed yesterday?"
    C->>B: event
    B->>S: person's AI, model, tokens
    B-->>C: "..."
    B->>C: download attachments
    B->>G: load the subject's session + outbox
    B->>A: question, session, tokens as env vars
    A->>A: skills, Bash, browser, search_docs
    A-->>B: text, PNGs, files, new session
    B->>G: save session, images, files
    B->>C: replace "..." with answer + images + file links
```

- **Subject.** In a space, the thread; in private, until 30 min without an answer or `/new`. Each
  person has their own subjects, even in a shared thread. Switching AI starts a new session.
- **Answer.** Up to 4 images (5 MB each) and files up to 20 MB, as links signed for 7 days.
- **Time out.** A question past its limit is stopped and the person is asked to narrow it. Time
  waiting for a free slot does not count.

### First contact

```mermaid
sequenceDiagram
    actor P as Person
    participant B as bot
    participant L as Claude / Google sign-in
    participant S as Secret Manager

    P->>B: any question (private)
    B-->>P: steps + "Use Claude" / "Use Gemini" buttons
    P->>L: sign in, authorize
    L-->>P: code
    P->>B: paste code
    B->>L: exchange code for a token
    B->>S: save the person's login
    B-->>P: ready
```

In a space the bot never teaches or takes a token: it asks to be called in private. A token pasted
in a space is refused with a warning to revoke it. The login can also be sent as
`/token claude <token>` (from `claude setup-token`) or `/token gemini <oauth_creds.json>`; Gemini
also needs the person's own Google Cloud project, `/token gemini_project <project ID>`.

### The marketplace

```mermaid
sequenceDiagram
    participant M as Marketplace repo
    participant B as bot
    participant H as agent HOME
    participant I as indexer pod

    loop every MARKETPLACE_LOADER_REFRESH__EVERY (or /sync)
        B->>M: git ls-remote <ref>
        alt new commit
            B->>M: clone --depth 1 into its own folder
            B->>H: install / update dependency plugins
        end
    end
    loop every minute
        I->>I: embed new sections of docs_path (its own marketplace copy)
    end
```

The bot keeps the current and the previous commit, so a running question keeps its folder. A
private repository takes `INTERNAL_PKG_DOMAIN_SERVICE_MARKETPLACE_LOADER_TOKEN`, sent as a git header through the environment,
never in a URL, command line or log.

```
.claude-plugin/marketplace.json      the plugins
plugins/<plugin>/skills/<skill>/SKILL.md
.chat-agent/instructions.md          the agent's instructions (CLAUDE.md / GEMINI.md)
docs/                                the company docs, for search_docs
```

### Messages from other systems

```mermaid
sequenceDiagram
    participant X as System
    participant B as bot
    participant C as Google Chat
    participant G as GCS outbox

    Note over X,B: once: /webhook monitoring-alerts (private) → token
    X->>B: POST /webhook {to, text} + Bearer token
    B->>C: post to the person or space
    B->>G: keep it for the next question in that chat
    B-->>X: 200 {message}
```

The agent sends messages the same way with its `send_message` tool, signed "Message from
&lt;asker&gt;".

### The learning queue

When a person asks for something the agent cannot do, it checks the GitLab project for an item that
covers it (`search`) and opens or adds to one (`record`). Configured people are told in Chat about
each new item; every 5 minutes the bot tells the asker of each item closed since.

## Agent tools

Besides the tenant's `tools` (`Skill`, `Read`, `Bash`, ...) and every marketplace skill:

| Tool | When | What it does |
|---|---|---|
| `send_message` | always | Posts to a person or space for the asker. |
| `search_docs` | `INTERNAL_PKG_CLIENT_DOCS_REMOTE_URL` + `docs_path` | Finds sections of the company's markdown docs (local voyage-4-nano ONNX by default, or Voyage AI / Vertex AI, in the indexer pod shared by all chat instances). |
| `search`, `record` | `INTERNAL_PKG_CLIENT_LEARNING_GITLAB_TOKEN` + `issues_project` | The learning queue in GitLab. |
| Browser (Playwright MCP) | `INTERNAL_PKG_DOMAIN_SERVICE_QUESTION_ANSWERER_CHAIN_BROWSER` (set in the image) | Headless Chromium, in-memory profile, only `allowed_sites` plus the sites the marketplace mentions. |

## Chat commands

| Command | Where | What it does |
|---|---|---|
| `/token` | private | Lists the company's tokens and how to make each one |
| `/token <name> <value>` | private | Saves a token; it reaches the agent in its env var |
| `/ia [claude\|gemini]` | anywhere | Shows or switches the AI |
| `/model [<name>]` | anywhere | Shows or switches the model: `opus`, `sonnet`, `haiku`; `pro`, `flash`, `flash-lite` |
| `/new` | private | Starts a new subject |
| `/sync` | anywhere | Refreshes the marketplace now |
| `/webhook <system>` | private | Issues a webhook token (`/webhook revoke <system>` turns it off; `/webhook` in a space shows its id) |

## The tenant: `tenant.json`

```json
{
  "acme": {
    "models": {"claude": "sonnet", "gemini": "flash"},
    "tools": ["Skill", "Read", "Grep", "Glob", "Bash", "WebFetch"],
    "max_turns": 40,
    "system_prompt": "You answer the people of Acme.",
    "credentials": ["claude"],
    "optional_credentials": ["gitlab"],
    "allowed_sites": ["*.acme.example"],
    "issues_project": "acme/learning",
    "docs_path": "docs",
    "tokens": {
      "gitlab": {"env": "GITLAB_TOKEN", "title": "GitLab token", "sample": "glpat-",
                 "steps": ["Open GitLab, Preferences > Access tokens, create one with read_api."]}
    }
  }
}
```

One tenant per file. Each `tokens` entry is one `/token <name>` and one env var: a new token kind is
one line of config. Unknown fields or token names refuse the start. Every field:
[configuration](docs/configuration.md).

## Run it

```bash
docker build -t chat-agent .
```

The image carries the bot (Go) plus what skills run: Claude CLI, Gemini CLI, Playwright MCP on
Chromium, git, Node, Java/Maven, Go, helm, kubectl, gcloud, ripgrep, jq, Graphviz, matplotlib,
openpyxl, python-docx. Helm chart, Google Cloud permissions and the Chat app setup:
[install](docs/install.md).

| Config | Default |
|---|---|
Every name below starts with `INTERNAL_PKG_` ([configuration](docs/configuration.md)).

| Config | Default |
|---|---|
| Marketplace | `DOMAIN_SERVICE_MARKETPLACE_LOADER_URL` (+ `_REF` = `main`, `_TOKEN`) |
| Tenant file | `DOMAIN_SERVICE_TENANT_LOADER_FILE` = `/etc/chat-agent/tenant.json` in the image |
| Events | `chat-agent` (HTTP, + `CLIENT_GOOGLE_AUDIENCE`); `chat-agent-pubsub` (+ boost's subscription settings); `chat-agent-web` (the [web chat](docs/configuration.md#web-chat), + a login) |
| User tokens | `DOMAIN_REPOSITORY_CREDENTIAL_IMPLEMENTATION` = `secretmanager` (+ `CLIENT_GOOGLE_TOKEN__PROJECT`); `vault` (+ `DATASTORE_CREDENTIAL_VAULT_ADDRESS`, `_TOKEN__FILE`); `kubernetes` ([token stores](docs/configuration.md#token-stores)) |
| History, images, files | `CLIENT_GOOGLE_BUCKET` with the `gcs` [adapters](docs/configuration.md#adapters) |
| Questions at once / time | `DOMAIN_SERVICE_QUESTION_ANSWERER_CHAIN_MAX__CONCURRENT` = `4`, `_QUESTION__TIMEOUT` = `2m` |

### Without Google Cloud (local)

```bash
INTERNAL_PKG_DOMAIN_SERVICE_MARKETPLACE_LOADER_ROOT=/path/to/marketplace \
INTERNAL_PKG_DOMAIN_SERVICE_TENANT_LOADER_FILE=/path/to/tenant.json go run ./cmd/chat-agent
```

The web chat runs the same way on http://localhost:8080 (`go run ./cmd/chat-agent-web`
with the same two variables, `INTERNAL_PKG_DOMAIN_SERVICE_MESSAGE_REPLIER_IMPLEMENTATION=web`,
`INTERNAL_PKG_DOMAIN_SERVICE_ATTACHMENT_DOWNLOADER_IMPLEMENTATION=web` and a login from
[web chat](docs/configuration.md#login)).

The default adapters are local: replies go to the log, tokens and subjects stay in memory, and
without an agent program the bot echoes the question. Send an event:

```bash
curl -X POST localhost:8080/ -H "Content-Type: application/json" -d '{
  "type": "MESSAGE",
  "space": {"name": "spaces/local", "spaceType": "DIRECT_MESSAGE"},
  "user": {"email": "dev@acme.example"},
  "message": {"name": "spaces/local/messages/1", "argumentText": "hi",
              "thread": {"name": "spaces/local/threads/1"}}
}'
```

## HTTP endpoints

| Route | What |
|---|---|
| `POST /` | Google Chat events (HTTP mode) |
| `POST /webhook` | Messages from other systems (HTTP mode): 200, 400, 401, 404, 502, 503 |
| `GET /bot.png` | The Chat app avatar |
| `GET /oauth/callback` | Where the OAuth logins of the `oauth` tokens come back (HTTP mode) |
| `GET /healthz` | `{"status": "ok"}` (also in Pub/Sub mode) |
| `POST /mcp/:server` | The bot's MCP servers (`chat`, `docs`, `learn`) for the agent's CLI, each call with a token of its question (also in Pub/Sub mode) |
| `GET /`, `/api/...`, `GET /api/events` | The web chat page, its API and its WebSocket (`chat-agent-web` only, behind a login: [web chat](docs/configuration.md#web-chat)) |

## Develop

```bash
go generate ./...
gofmt -l . && go vet ./...
go test -race -coverpkg=./internal/... ./...
```

Go on [boost](https://github.com/xgodev/boost), 100% test coverage ([development](docs/development.md)).

Layout: `internal/pkg/domain` (rules and repositories, no cloud library), `internal/pkg/datastore`
and `internal/pkg/client` (Chat, Secret Manager, Vault, Kubernetes, GCS, git, GitLab, the agent
CLIs, the docs embedders), `internal/app` (the handlers of each program), `gen/` and `cmd/`
(generated wiring and mains), `docker/` (the user switch and browser wrappers).

Everything in the repo is in English; the agent answers in the language the person writes in. No
company is named anywhere in the repo: companies exist only as tenant config.

## Docs

| Doc | What |
|---|---|
| [Install](docs/install.md) | Image, Google Cloud resources, Google Chat app, Helm chart |
| [Configuration](docs/configuration.md) | Every env var, `tenant.json` field, user tokens, marketplace, docs search, learning queue |
| [Usage](docs/usage.md) | Asking, AI login, commands, webhook API |
| [Architecture](docs/architecture.md) | A question in detail, Claude vs Gemini, isolation, background tasks |
| [Development](docs/development.md) | Local run, checks, layout |
| [Design](docs/superpowers/specs/2026-12-05-chat-agent-design.md) | Why it is built this way |
