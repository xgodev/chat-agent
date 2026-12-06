# chat-agent — design

Status: draft, awaiting João's approval (2026-12-05).

## Intent

chat-agent is an AI agent (Claude or Gemini) that answers people inside a company, in the
company's chat, loaded with that company's skill marketplace. The agent is the product; what makes
it a given company's agent is only its marketplace and its configuration. It will be sold to companies.

It starts from an existing bot João wrote and runs in production on Google Chat, which already
proves the engine: per-question agent run, all skills of a marketplace, history per thread,
per-user credentials, learning queue, webhook, rich output (images, files).

## First customers

1. The company where the original bot runs today: Google Chat, must keep everything the bot does
   today (parity before switching).
2. A second company: Claude only, its own skills plugin, a relational database where access by
   sector is enforced by the database (one database role per sector, never filtered by the AI).
   Channel to be chosen among Web, Telegram and WhatsApp.

Customer names never appear in this repo (see `CLAUDE.md`).

## Goals

- One codebase, two ways to run:
  - **SaaS**: we host, many companies on the same deployment, billed monthly.
  - **Self-hosted**: the company runs it in its own cloud (e.g. Kubernetes).
  Same image; only configuration changes.
- **Installed with a Helm chart.** The repo ships one chart that deploys everything a company
  runs (chat instances, the optional indexer, service account, RBAC for the `kubernetes` token
  store, tenant config), set only by values. It is published with each version tag, next to
  the image. **Why:** (2026-12-06) João: "tem que ter chart helm".
- **Channels are pluggable.** Google Chat first. The core must not know which channel a
  message came from, so Telegram, WhatsApp, Teams and Slack are new adapters, not core changes.
- **AI engine is pluggable**: Claude (Agent SDK) and Gemini (Gemini CLI).
- **Marketplace per company**: any git repo with `.claude-plugin/marketplace.json`, kept up to
  date without rebuilding the image.

## Non-goals (v1)

- Channels other than Google Chat (only the adapter interface, proven by Google Chat).
- A web admin panel. Tenants are configured by file/env.
- Billing inside the product.

## Anti-goals

- Any customer-specific name, URL, cloud project, cluster, internal system or rule in the repo.
- In SaaS, one company ever seeing another company's data, history, tokens or skills.
- Access control done by the AI (it must sit below it: database role, API scope).

## Approaches considered

1. Rewrite from scratch, using the original bot only as reference. Clean, but slow until parity.
2. **Move the original bot's code (João's) into chat-agent and strip everything customer-specific.
   (Picked by João.)** Fastest path to parity; the first customer becomes a tenant of the same code.

## Shape

```
channels/        google_chat (v1), telegram, whatsapp, teams, slack (later)
  -> normalized event: tenant, user id, conversation id, text, attachments
core/            queue + concurrency, "..." placeholder then edit, history per conversation,
                 commands (/token, /ia, /model, /novo, /sync), learning, webhook
engines/         claude (Agent SDK), gemini (Gemini CLI)
marketplace/     fetch any git repo by commit, refresh, plugin dependencies
storage/         secrets (per user and type), history blobs, output files
                 GCP first (Secret Manager, GCS); interface so other clouds/self-host fit
tenants/         config per company (outside the repo): marketplace repo, agent name,
                 instructions file, engine/model defaults, channel credentials,
                 required user credentials, extra plugin marketplaces, issue tracker
```

A channel adapter has to provide: receive event, post message, edit message, post in
thread, download attachment, send image/file (or link), and a stable user id.

## Credentials (tokens) per company

The core knows no credential type besides the AI logins (`claude`, `gemini`). A user token is
one entry in the tenant config: a name the user types and the environment variable it becomes.
Adding a token (say `xpto`) is one line of config, no code change; the user then sends
`/token xpto <value>` in the chat.

```json
"tokens": {
  "xpto": {"env": "XPTO_TOKEN", "title": "...", "steps": ["..."], "sample": "xp-",
           "use": "...", "email_env": ""}
}
```

- Only `env` is required; `title`, `steps` and `sample` make the `/token xpto` guide (written by
  the company, in its language), `use` tells the agent what the token opens, and `email_env`
  also hands the asking user's email (APIs with email + token).
- The value is stored per tenant + user + token in a vault behind one interface
  (`Credentials`: get/save), picked by `CHAT_AGENT_TOKEN_STORE`: GCP Secret Manager, HashiCorp
  Vault or Kubernetes Secrets. Any other store is another adapter plus one line in the
  registry, never a change in the core.
- At question time the core puts each token's `env` into that question's process only. Skills
  read the variable; a skill whose token is missing tells the user which `/token` to run.
- `credentials` (required before any answer) and `optional_credentials` in the tenant config
  name tokens; an unknown name refuses the start.
- Company-wide secrets (set once by the operator, never typed in the chat) are a later step.

## Docs search (RAG) per company

The company's docs are markdown files in its own marketplace, in the folder named by the tenant
config (`docs_path`). The agent searches them with the `search_docs` tool, which finds the file
that answers a question even when its words differ from the doc's.

- The index is built and served by its own process, the **indexer** (its own pod in
  Kubernetes), never by the chat instances. **Why:** (2026-12-06) João: a company can run many
  chat instances; each one indexing on its own repeats the work and the model in every pod.
- The indexer is the same image started in indexer mode. It keeps the marketplace up to date,
  embeds the docs and answers the searches over HTTP. The chat instances only get the
  indexer's URL in their config and hand the tool to the agent; they hold no model and no vectors.
  Each hit names the file relative to `docs_path` and the chat instance points it at its own
  marketplace copy. **Why:** (2026-12-06) the indexer's folders do not exist in the chat pod,
  so a path from the indexer cannot be read there.
- The RAG is optional: a company without it runs no indexer and its agent has no `search_docs`.
- One vector per section (title to the next title). The embedding model sits behind one
  interface (`Embedder`), chosen in the indexer's config: the open voyage-4-nano (ONNX int8) on
  the indexer's CPU (no cloud API, the docs never leave the deployment), the Voyage API, Vertex
  AI, or any other provider as a new adapter, never a change in the core. **Why:** (2026-12-06)
  João: the RAG must be optional and may use Voyage, Vertex and others.
- The vectors are kept per model: changing the model re-embeds everything.
- The vectors (and a local model, when used) sit on the indexer's volume, by the hash of each
  section, so a restart or a new marketplace commit only embeds what is new.
- A new marketplace commit is indexed on its own (checked every 60 s); until the first index is
  ready, the agent is told to grep the docs folder.
- No `docs_path` or no indexer URL: no `search_docs`. Nothing in the core knows a company's docs.
- In SaaS, the index is per tenant, like every other storage.

## Generalizations needed when moving the code

- Single hard-coded command entry → one tenant config per company.
- Marketplace download tied to one git host's API → any git host (GitLab, GitHub, plain git).
- Fixed path for the agent instructions file → path set in the tenant config.
- Env names, bot name, cloud project and cluster references → generic names / tenant config.
- Learning queue opening issues on one tracker → issue tracker adapter (GitLab, GitHub).
- Docs search index fixed on one plugin → index over the tenant's marketplace docs.
- Fixed dependency marketplaces → tenant config.
- Image with one customer's toolchain → base image + per-tenant extras.
- Google Chat code isolated behind the channel interface.
- SaaS: every storage key, folder and process scoped by tenant.

## Calls made by Claude (João to check)

- **Code is copied without git history**: the history carries the first customer's issue
  numbers, cluster names and internal links.
- **Python**, because the Agent SDK only exists in Python/TypeScript.
- **Claude credentials**: the original bot runs on each person's claude.ai login (accepted risk:
  the Anthropic terms ask approval for third-party products using claude.ai login). For a product
  sold to companies, chat-agent also supports a company API key, and SaaS defaults to it.
- Repo: `github.com/jpfaria/chat-agent`, private. Design docs and code in English; text the user
  reads in the chat stays in the tenant's language.

## Left to the builder

- Module boundaries and naming inside each folder.
- How tenants are isolated in SaaS (process per tenant vs shared process with scoped storage),
  as long as the anti-goal holds.
- Order of extraction, as long as the first customer keeps working at every step.
