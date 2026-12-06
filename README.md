# chat-agent

An AI agent (Claude or Gemini) that answers people inside a company, in the company's chat,
loaded with that company's skill marketplace. Each person answers with their own AI account;
the tokens they save with `/token` reach the agent as environment variables.

## Docs

- [Install](docs/install.md): the image, Google Cloud resources, the Google Chat app, the pod.
- [Configuration](docs/configuration.md): environment variables, `tenant.json`, user tokens,
  the marketplace, docs search, learning queue.
- [Usage](docs/usage.md): asking, AI login, chat commands, the webhook API.
- [Architecture](docs/architecture.md): how a question runs, Claude and Gemini, isolation.
- [Development](docs/development.md): run locally, checks, code layout.

Design: `docs/superpowers/specs/2026-12-05-chat-agent-design.md`.

## Quick start (local)

```bash
uv sync
CHAT_AGENT_LOCAL=1 CHAT_AGENT_MARKETPLACE_ROOT=/path/to/marketplace \
CHAT_AGENT_TENANT_FILE=/path/to/tenant.json uv run chat-agent
```
