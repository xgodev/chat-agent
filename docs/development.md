# Development

Requires Python 3.12+ and [uv](https://docs.astral.sh/uv/).

```bash
uv sync
```

## Run locally

Local mode needs no Google Cloud: replies go to the log, Chat auth is off, and tokens and
subjects stay in memory.

```bash
CHAT_AGENT_LOCAL=1 \
CHAT_AGENT_MARKETPLACE_ROOT=/path/to/marketplace \
CHAT_AGENT_TENANT_FILE=/path/to/tenant.json \
uv run chat-agent
```

The server listens on `PORT` (default 8080). Post a Google Chat event to `POST /`:

```bash
curl -X POST localhost:8080/ -H "Content-Type: application/json" -d '{
  "type": "MESSAGE",
  "space": {"name": "spaces/local", "spaceType": "DIRECT_MESSAGE"},
  "user": {"email": "dev@acme.example"},
  "message": {"name": "spaces/local/messages/1", "argumentText": "hi",
              "thread": {"name": "spaces/local/threads/1"}}
}'
```

Outside the image, the agent CLI is `chat-agent-session` from the same virtualenv, run as
your own user; the agent still needs a Claude (or Gemini) login, saved with
`/token claude ...` in a direct message.

## Checks

```bash
uv run ruff check && uv run ruff format --check && uv run mypy src tests && uv run pytest
```

pytest enforces 100% coverage; mypy runs in strict mode.

The Helm chart is checked by Go tests that render it with `helm` (on the PATH):

```bash
cd charts/test && go test -count=1 ./...
```

## Layout

| Path | What |
|---|---|
| `src/chat_agent/domain/` | The rules: commands, credentials, subjects, webhook, ports |
| `src/chat_agent/adapters/` | Google Chat, token stores (Secret Manager, Vault, Kubernetes Secrets), GCS, Pub/Sub, git, GitLab, the agent CLIs, docs index |
| `src/chat_agent/main.py` | Wiring from the settings |
| `src/chat_agent/config.py` | Environment variables |
| `src/chat_agent/agent_session.py` | What runs as the agent user for each question |
| `src/chat_agent/agent_claude.md` | Default agent instructions |
| `docker/` | The agent CLI and browser wrappers of the image |
| `charts/chat-agent/` | The Helm chart; its tests are in `charts/test/` |
