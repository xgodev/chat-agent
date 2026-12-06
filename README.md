# chat-agent

An AI agent (Claude or Gemini) that answers people inside a company, in the company's chat,
loaded with that company's skill marketplace. Each person answers with their own AI account;
the tokens they save with `/token` reach the agent as environment variables.

Design: `docs/superpowers/specs/2026-12-05-chat-agent-design.md`.

## Run locally

```bash
uv sync
CHAT_AGENT_LOCAL=1 CHAT_AGENT_MARKETPLACE_ROOT=/path/to/marketplace \
CHAT_AGENT_TENANT_FILE=/path/to/tenant.json uv run chat-agent
```

Checks: `uv run ruff check && uv run ruff format --check && uv run mypy src tests && uv run pytest`.

## The marketplace

A git repository with Claude Code plugins (`.claude-plugin/marketplace.json`). The bot clones it
with `git clone --depth 1` and pulls new commits every few minutes, on any git host (GitHub,
GitLab, Bitbucket, self-hosted). A private repository takes a read token, sent as an HTTP
header through git's environment and never written into the URL, a command line or the logs.

## Environment

| Variable | Meaning |
|---|---|
| `CHAT_AGENT_MARKETPLACE_URL` | Git URL of the marketplace (required unless `CHAT_AGENT_MARKETPLACE_ROOT`) |
| `CHAT_AGENT_MARKETPLACE_REF` | Branch to follow (default `main`) |
| `CHAT_AGENT_PLUGIN_TOKEN` | Read token of a private marketplace (optional) |
| `CHAT_AGENT_PLUGIN_DIR` | Where the clones live (default `/tmp/marketplace`) |
| `CHAT_AGENT_PLUGIN_REFRESH_MINUTES` | How often to look for a new commit (default 5) |
| `CHAT_AGENT_MARKETPLACE_ROOT` | A fixed local checkout instead of a clone |
| `CHAT_AGENT_TENANT_FILE` | The tenant config (default `tenant.json`) |
| `CHAT_AGENT_LOCAL` | `1`: replies go to the log and tokens stay in memory |
| `CHAT_AGENT_MODE` | `http` (default) or `pubsub` |
| `CHAT_AGENT_AUDIENCE` | URL the chat calls, checked in its token (HTTP mode) |
| `CHAT_AGENT_SUBSCRIPTION` | Pub/Sub subscription of the chat events (Pub/Sub mode) |
| `CHAT_AGENT_PUBLIC_URL` | Public base URL of the bot (default: the audience) |
| `CHAT_AGENT_CHAT_SERVICE_ACCOUNT` | Account that posts in the chat |
| `CHAT_AGENT_CHAT_TIMEOUT` | Timeout in seconds of each call to the chat and cloud APIs (default 10) |
| `CHAT_AGENT_TOKEN_PROJECT` | Cloud project of the vault that keeps the user tokens |
| `CHAT_AGENT_HISTORY_BUCKET` | Bucket of each person's conversation history (optional) |
| `CHAT_AGENT_IMAGE_SIGNER` | Account that signs the links of images and files (optional) |
| `CHAT_AGENT_MAX_CONCURRENT` | Questions answered at once (default 4) |
| `CHAT_AGENT_QUESTION_TIMEOUT` | Seconds a question may run (default 120) |
| `CHAT_AGENT_AGENT_CLI` | Command that runs the agent CLI of each question |
| `CHAT_AGENT_BROWSER_MCP` | Command of the headless browser MCP (optional) |
| `CHAT_AGENT_DOCS_MODEL_DIR` | Folder of the embedding model of `search_docs` (optional) |
| `CHAT_AGENT_DOCS_THREADS` | CPU threads of that model (default 1) |
| `CHAT_AGENT_ISSUE_TOKEN` | Token that opens the items of the learning queue (optional) |
| `CHAT_AGENT_GITLAB_URL` | Host of the learning queue (default `https://gitlab.com`) |
| `CHAT_AGENT_LEARNING_NOTIFY` | Comma-separated emails told about each new learning item |
| `PORT` | HTTP port (default 8080) |

## tenant.json

One company's setup. Every customer-specific value lives here, never in the code.

```json
{
  "docs": {
    "models": {"claude": "sonnet", "gemini": "flash"},
    "tools": ["Skill", "Read", "Bash"],
    "max_turns": 40,
    "system_prompt": "You answer the people of Acme.",
    "credentials": ["claude"],
    "optional_credentials": ["tracker"],
    "instructions": ".chat-agent/instructions.md",
    "allowed_sites": ["*.acme.example"],
    "docs_path": "docs",
    "issues_project": "acme/learning",
    "dependency_marketplaces": {"claude-plugins-official": "anthropics/claude-plugins-official"},
    "tokens": {
      "tracker": {
        "env": "TRACKER_TOKEN",
        "title": "Tracker token",
        "steps": ["Open the tracker, Settings > Tokens, and create a read token."],
        "sample": "trk_",
        "use": "Read the person's tickets in the tracker."
      }
    }
  }
}
```

- The top key (`docs` above) is the tenant name: 1-40 of `a-z`, `0-9` and inner `-`. It
  prefixes every stored name (`chat-agent-<tenant>-user-...` secrets, `<tenant>/...` objects),
  so tenants sharing a project or a bucket never meet.
- `credentials`: what a person must save before any answer (`claude` or `gemini`, the AI logins).
- `optional_credentials`: used when saved; the agent asks for one only when a question needs it.
- `tokens`: the user tokens this company needs. Each entry `<name>` gives the chat command
  `/token <name>` and reaches the agent in the variable `env`. Only `env` is required; `title`,
  `steps` and `sample` are shown to the person, `use` tells the agent what it allows, and
  `email_env` also passes the person's email (APIs whose basic auth is email + token).
- `docs_path`: the marketplace folder `search_docs` indexes (RAG over the company's docs).
- `instructions`: the agent's instructions file, relative to the marketplace root.
