# Go rewrite — implementation plan

**Goal:** the bot runs in Go (`github.com/xgodev/boost`) with the same behavior as the Python
one, then the Python bot is removed (`docs/go/README.md`).

**Approach:** the Go bot grows beside the Python one in the same repo (`cmd/`, `internal/`,
`gen/`, `go.mod`), phase by phase, each phase with its tests at 100% coverage. The image
switches to the Go binary only in the last phase, which also deletes `src/`, `tests/`,
`pyproject.toml` and `uv.lock`. The tenant file keeps its exact JSON shape.

**Layout:** a builder app (`go generate ./...`), golang-standards layout, `<entity>/<agent>`
use cases, contracts alone, `@Default` switches for every store (memory by default).

| Python | Go |
|---|---|
| `config.py` (`CHAT_AGENT_*`) | `@Config Options` in the package that owns each knob (boost keys and env vars) |
| `domain/command.py`, `credential.py`, `ia.py`, `model.py` | `internal/pkg/domain/model/entity/` (tenant, credential kinds, AIs, models) and `internal/pkg/domain/service/tenant/loader` |
| `domain/event.py` | `internal/pkg/server/rest/model/event.go` (Chat event JSON to `entity.ChatRequest`) |
| `domain/ports.py` | `internal/pkg/domain/repository/<entity>/` and `internal/pkg/domain/service/<entity>/<agent>/` contracts |
| `domain/service.py` | `internal/pkg/domain/service/message/receiver` |
| `domain/webhook.py`, `webhook_service.py` | `internal/pkg/domain/service/webhook/*` |
| `domain/limited_agent.py`, `timed_agent.py`, `routed_agent.py` | decorators of `question/answerer`: `limited`, `timed`, `routed` |
| `http.py` | `internal/app/chat-agent/rest/handler/*` (`POST /`, `POST /webhook`, `GET /bot.png`, OAuth callback; health from boost) |
| `pubsub.py`, `adapters/pubsub_subscriber.py` | `@Function(adapter=pubsub)` app `chat-agent-pubsub` |
| `agent_session.py` | app `agent-session` (`@Job`): one question's folder, env and CLI run |
| `adapters/agent_sdk.py` | `internal/pkg/client/question/answerer/claude`: runs the `claude` CLI with stream-json |
| `adapters/gemini_cli.py`, `gemini_failure.py` | `internal/pkg/client/question/answerer/gemini` |
| `adapters/chat_tools.py`, `docs_index.py` (tool), `gitlab_issues.py` (tool) | `@MCP` handlers on the bot's MCP server, reached by both CLIs over HTTP |
| `adapters/chat_api.py`, `google_token.py` | `internal/pkg/client/...` on the Chat API, ID token check |
| `adapters/gcs_*.py` | `internal/pkg/datastore/{conversation,outbox,image}/gcs` |
| `adapters/secret_manager.py`, `vault.py`, `kubernetes_secrets.py`, `token_stores.py` | `internal/pkg/datastore/credential/{secretmanager,vault,kubernetes,memory}` (`@Default` memory) |
| `adapters/token_refresh.py`, `mcp_oauth.py`, `ia_login.py` | `internal/pkg/domain/service/credential/*` and their clients |
| `adapters/git_marketplace.py`, `marketplace.py`, `cli_plugins.py` | `internal/pkg/datastore/marketplace/git`, plugin install |
| `adapters/learning_*.py`, `learned_notice.py` | learning queue services and `@Job`/ticker |
| `adapters/docs_index.py`, `embedders.py`, `*_embedder.py`, `remote_docs.py` | app `chat-agent-indexer` and the docs search client |

## Phases

Each phase: all its tests first (RED), then the code (GREEN), one commit, push.

1. **Core and local mode.** go.mod, builder, entities, tenant loading, the receiver with all
   commands, webhook, the agent chain, memory stores, the REST door. Local run answers through
   a fake agent.
2. **Agents.** `agent-session`, the Claude and Gemini adapters, the bot's MCP tools.
3. **Google Cloud.** Chat API (post, update, media), ID token check, GCS stores, Secret
   Manager, the Pub/Sub door.
4. **Credentials and marketplace.** Vault, Kubernetes Secrets, token refresh, MCP OAuth, AI
   logins, git marketplace and plugin install, learning queue and notices.
5. **Docs indexer.** Embedders (ONNX, Voyage, Vertex), the index, the indexer app, the search
   client.
6. **Switch.** Dockerfile runs the Go binaries, docs describe the Go bot, the Python bot is
   deleted.
