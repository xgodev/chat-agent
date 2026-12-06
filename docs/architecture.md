# Architecture

How chat-agent answers a question, from the Chat event to the posted answer.

## Pieces

| Piece | Where | What it does |
|---|---|---|
| Door | `http.py`, `pubsub.py` | Receives the Google Chat event (`POST /` or a Pub/Sub pull) and turns it into a `ChatRequest` |
| `WebhookService` | `domain/webhook_service.py` | Handles `/webhook`, hands everything else to `BotService` |
| `BotService` | `domain/service.py` | Commands, credentials, subjects, attachments; acknowledges at once and answers later |
| Agent chain | `domain/limited_agent.py`, `timed_agent.py`, `routed_agent.py` | Caps questions at once (`CHAT_AGENT_MAX_CONCURRENT`), caps each one's time (`CHAT_AGENT_QUESTION_TIMEOUT`), routes to the person's AI |
| `SdkAgent` | `adapters/agent_sdk.py` | Runs Claude through the Claude Agent SDK |
| `GeminiAgent` | `adapters/gemini_cli.py` | Runs the Gemini CLI |
| `agent_session` | `agent_session.py` | Runs as the `agent` user: sets up one question's folder and environment, runs the CLI, deletes it all |
| Ports | `domain/ports.py` | Interfaces the domain uses: `Credentials`, `Conversations`, `Images`, `Outbox`, `Replier`, `Media`, `Plugins`, `Login`, `Agent` |
| Adapters | `adapters/` | Port implementations: token stores (Secret Manager, Vault, Kubernetes Secrets, picked in `adapters/token_stores.py`), GCS, Chat API, git marketplace, GitLab, docs index and its HTTP client (`adapters/remote_docs.py`), and in-memory ones for local mode (`adapters/local.py`) |

The domain imports no cloud library: a new store (a Vault in the cluster instead of Secret
Manager, for example) is a new adapter of the same port, wired in `main.py`.

## One question

1. Chat sends the event. The HTTP door checks its Google Chat ID token
   (`CHAT_AGENT_AUDIENCE`); the Pub/Sub door trusts the subscription.
2. `BotService` reads the person's AI (`/ia`), model (`/model`) and saved tokens.
   - A required credential (`credentials` of the tenant, plus the AI login) missing: in
     private it answers with the steps and login buttons; in a space it asks to be
     called in private. No agent runs.
   - Otherwise it answers `...` at once (Chat waits about 30 seconds) and the rest
     runs in the background.
3. In the background:
   1. Files attached to the message are downloaded (Google Drive files are not, and
      the answer says so).
   2. The subject's saved session is loaded (see [subjects](#subjects)).
   3. What the bot posted in that chat outside an answer (`send_message`, webhook)
      since the last question is added to the agent's context.
   4. The agent runs as a CLI process with the person's tokens as environment
      variables (see [agent process](#agent-process)).
   5. The `...` message is replaced with the answer, its images (up to 4 PNGs, 5 MB
      each) and links to its files (up to 20 MB each, signed for 7 days).
   6. The new session is saved under the subject.

A question waiting for a free slot does not count against its time limit. When the
limit passes, the CLI process is stopped and the person is told to narrow the
question.

## Subjects

A subject is one conversation the agent continues, per person:

- In a space: the Chat thread. Two people in the same thread have separate subjects.
- In private: `direct`, which closes after 30 minutes without an answer or with `/new`.

The session (the CLI's transcript) is stored at
`<tenant>/<sha256(email)>/<subject>.jsonl` in the history bucket. A session made by one
AI is never resumed by the other: switching AI starts a new session.

## Agent process

Every question, on either AI, runs the agent CLI given by `CHAT_AGENT_AGENT_CLI`. In
the image that is `/usr/local/bin/claude-agent`, which switches to the `agent` user and
runs `chat-agent-session`.

`chat-agent-session`:

1. Removes the bot's own `CHAT_AGENT_*` settings (the marketplace token among them)
   from the environment.
2. Creates an empty folder for the question and copies there:
   - the instructions file (`CLAUDE.md` or `GEMINI.md`, see
     [configuration](configuration.md#instructions));
   - the attached files, under `attachments/`.
3. Sets up the person's tokens: `CHAT_AGENT_GCP_CREDENTIALS` becomes a gcloud, kubectl
   and application default credentials setup of the question's own; `GITLAB_TOKEN` and
   `BITBUCKET_TOKEN` become git credential helpers.
4. Puts the saved transcript where the CLI resumes from.
5. Runs the CLI, then hands the new transcript back to the bot and deletes the folder.

### Claude

`SdkAgent` calls the Claude Agent SDK with the tenant's `tools`, `max_turns`,
`system_prompt` and the person's model, loading every plugin of the marketplace and of
the installed dependency marketplaces. The bot's own tools (`send_message`,
`search_docs`, the learning queue) are in-process MCP servers; `search_docs` sends each
search to the [indexer](#docs-indexer).

### Gemini

`GeminiAgent` runs the Gemini CLI (version pinned in the image) with
`--approval-mode=yolo`:

- The person's `oauth_creds.json` goes into a `HOME` of the question's own.
- `GEMINI.md` gets the bot's instructions plus the tenant's `system_prompt` and the
  question's context.
- Every skill of every plugin is linked in `.gemini/skills/` as `<plugin>-<skill>`.
- The bot's tools reach the CLI as MCP servers over HTTP on `127.0.0.1`
  (`/learn/mcp`, `/docs/mcp`, `/chat/mcp`), each call carrying a token of that
  question.
- With the tenant's `gemini_project`, `GOOGLE_CLOUD_PROJECT` is set to it (Gemini Code
  Assist plans answer only through their project).
- `/model pro` runs `gemini-2.5-pro`: the CLI's own `pro` alias picks a 3.x preview
  model that a Gemini Code Assist project answered with 404.
- The question goes to the CLI's stdin, never on its command line.

## Isolation

- Two users: `bot` (uid 1000) holds the pod's cloud identity and the marketplace
  token; `agent` (uid 1001) runs every question. Only the `bot` group may run the
  `setpriv` that switches users, and it drops every capability, so the agent never
  becomes `bot`.
- The pod's iptables refuses the metadata server to uid 1001, so the agent cannot get
  the pod's token.
- Each question has its own folder and, for Gemini, its own `HOME`; both are deleted at
  the end. The browser profile lives in memory.
- Every secret and object name starts with the tenant name.

## Docs indexer

`search_docs` is answered by the indexer, a separate process (its own pod) shared by every
chat instance of the company: the same image with `CHAT_AGENT_MODE=indexer`
(`build_indexer` in `main.py`).

```mermaid
flowchart LR
    subgraph chat["chat instances (any number)"]
        agent["agent: search_docs"]
        remote["RemoteDocs"]
    end
    subgraph indexer["indexer pod"]
        api["GET /docs/search"]
        index["DocsIndex"]
        embedder["Embedder<br/>onnx | voyage | vertex"]
        vol[("volume<br/>model + vectors.db")]
    end
    mkt[("Marketplace<br/>git repo")]
    agent --> remote -->|CHAT_AGENT_DOCS_URL| api --> index --> vol
    index --> embedder
    indexer -->|clone every N min| mkt
    chat -->|clone every N min| mkt
```

- The indexer keeps its own marketplace copy (git only, no plugin installed), embeds the
  tenant's `docs_path` every new commit (checked every 60 s) and answers
  `GET /docs/search` with each hit's file relative to `docs_path`. It also serves
  `GET /healthz`, nothing else.
- The model is an `Embedder` (`name` and `embed(texts, task)`), chosen by
  `CHAT_AGENT_DOCS_EMBEDDER` from the registry in `adapters/embedders.py`: the local ONNX
  model, the Voyage AI API or Vertex AI. The vectors are kept by model name and section
  hash, so another model embeds everything again.
- A chat instance never loads the model. `RemoteDocs` asks the indexer and points each
  hit at the file in the instance's own marketplace copy, since the indexer's folders do
  not exist in the chat pod. Claude gets it as an in-process MCP server, Gemini through
  `/docs/mcp` on `127.0.0.1`, as the other bot tools.

## Background tasks

| Task | Every | Started when |
|---|---|---|
| Marketplace refresh (`git ls-remote`, clone new commit, install dependencies) | `CHAT_AGENT_PLUGIN_REFRESH_MINUTES` | `CHAT_AGENT_MARKETPLACE_URL` set |
| Docs index of a new commit (indexer only) | 60 s | `CHAT_AGENT_MODE=indexer` |
| Closed learning items told to who asked | 5 min | `CHAT_AGENT_ISSUE_TOKEN` and `issues_project` set |
