# Usage

## Asking

- In private, write the question.
- In a space, mention the app with `@` and write the question.

The bot acknowledges at once and replaces that message with the answer when the agent
finishes. Files uploaded with the message reach the agent; Google Drive files cannot be
read yet, and the answer says so.

An answer may carry up to 4 images (charts, diagrams, 5 MB each) and files up to 20 MB (Excel, Word,
and others), shown as links that last 7 days. They need the history bucket (see
[install](install.md)).

### The subject

The bot remembers the conversation of a subject, per person:

- In a space, the subject is the thread. To start from scratch, ask outside it.
- In private, the subject lasts until 30 minutes without a message or until `/new`.

This needs the `gcs` conversations (or local mode, until a restart).

## First use: the AI login

Every answer runs on the person's own AI account; there is no shared account. Until the
person has the kinds the tenant lists in `credentials`, the bot teaches how to get one,
in private only (in a space it asks to be called in private).

Two ways:

- **Button.** "Use Claude" or "Use Gemini" opens the provider's sign-in. After
  authorizing, the page shows a code: paste it in the private chat.
- **Token.**
  - Claude: run `claude setup-token` on a computer with Claude Code and send
    `/token claude sk-ant-oat...`.
  - Gemini: sign in with the Gemini CLI, then send `/token gemini` followed by the
    whole content of `~/.gemini/oauth_creds.json`.

Gemini also needs the person's own Google Cloud project, the one where they use Gemini Code
Assist: `/token gemini_project my-project-123`. Gemini answers run on that project
(`GOOGLE_CLOUD_PROJECT`); until it is saved, the bot asks for it instead of answering. The
Gemini CLI login steps run in that project too (`GOOGLE_CLOUD_PROJECT=<project> npx -y
@google/gemini-cli` on Mac and Linux, `$env:GOOGLE_CLOUD_PROJECT="<project>"; ...` on Windows).

## Commands

| Command | Where | What it does |
|---|---|---|
| `/token` | private | Lists the tokens this company uses and how to make each one |
| `/token <name>` | private | The steps to make that token |
| `/token <name> <value>` | private | Saves the token (a token pasted in a space is refused, with a warning to revoke it) |
| `/ia` | anywhere | Shows the current AI |
| `/ia claude` or `/ia gemini` | anywhere | Switches the AI. In private, "use claude" or "use gemini" also works |
| `/model` | anywhere | Shows the current model |
| `/model <name>` | anywhere | Switches the model: Claude `opus`, `sonnet`, `haiku`; Gemini `pro`, `flash`, `flash-lite` |
| `/new` | private | Closes the subject: the next question starts from scratch |
| `/sync` | anywhere | Refreshes the marketplace now (with a fixed `..._MARKETPLACE_LOADER_ROOT` it says so) |
| `/webhook <system>` | private | Issues the token a system uses to send messages through the bot |
| `/webhook revoke <system>` | anywhere | Turns that system's token off |
| `/webhook` | space | Shows the space id, to use as `to` |

The `<name>` of `/token` is `claude`, `gemini` or a key of the tenant's `tokens`. Each saved
token reaches the agent in its environment variable (see
[configuration](configuration.md#user-tokens)). Optional tokens are asked for only when a
question needs them.

## Webhook: other systems sending messages

1. In private, send `/webhook monitoring-alerts` (lowercase letters, digits and hyphens,
   up to 40). The bot shows the token once; issuing again replaces it.
2. The system posts:

```bash
curl -X POST https://chat-agent.acme.example/webhook \
  -H "Authorization: Bearer $WEBHOOK_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"to": "person@acme.example", "text": "Deploy finished."}'
```

`to` is a person's email or a space (`spaces/...`, from `/webhook` in that space). A
person must have written to the bot in private before; for a space, the bot must be in it.

| Status | Meaning |
|---|---|
| 200 | `{"message": "<message name>"}` |
| 400 | Body is not JSON, `to`/`text` missing, empty text, or bad `to` |
| 401 | Invalid token |
| 404 | Unknown person (never wrote to the bot in private) |
| 502 | Chat refused the message |
| 503 | The token store failed |

The webhook is served in HTTP mode only (Pub/Sub mode has no public endpoint).

## HTTP endpoints

| Route | What |
|---|---|
| `POST /` | Google Chat events (HTTP mode) |
| `POST /webhook` | Messages from other systems (HTTP mode) |
| `GET /bot.png` | The app avatar |
| `GET /healthz` | `{"status": "ok"}` |

The [web chat](configuration.md#web-chat) (`chat-agent-web`) serves the page on `GET /`, its API
under `/api` and the same `/webhook`, `/bot.png`, `/healthz` and MCP routes.

`/learn/mcp`, `/docs/mcp` and `/chat/mcp` are the bot's MCP servers for the Gemini CLI,
called on `127.0.0.1` from inside the pod.

## What the agent can do

Besides the tenant's `tools` and the marketplace skills, the bot gives each question:

- `send_message`: posts a message to a person or space for the asker, signed
  "Message from <asker>".
- `search_docs`, when the docs search is on.
- `search` and `record` of the learning queue, when it is on.
- A headless browser, when the browser is set ([configuration](configuration.md#the-bot)), limited to the allowed sites.
