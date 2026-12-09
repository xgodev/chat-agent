# Architecture

How chat-agent answers a question, from the Chat event to the posted answer.

## Pieces

Paths are under `internal/`.

| Piece | Where | What it does |
|---|---|---|
| Doors | `app/chat-agent/rest/handler/event`, `app/chat-agent-pubsub/function/door` | Receive the Google Chat event (`POST /` or a Pub/Sub pull) and turn it into a request |
| Web door | `app/chat-agent-web/rest/handler/{api,page}`, `pkg/domain/service/web/{chat,hub}` | The web chat: REST and WebSocket API over one service, the page, and the hub that pushes each change to the person's open pages. The replier and the attachment downloader of this door are `pkg/client/{message/replier,attachment/downloader}/web`; the conversations live in `pkg/datastore/web` |
| Webhook | `pkg/domain/service/webhook` | Handles `/webhook`; everything else goes to the receiver |
| Receiver | `pkg/domain/service/message/receiver` | Commands, credentials, subjects, attachments; acknowledges at once and answers later |
| Answerer chain | `pkg/domain/service/question/answerer/{limited,timed,routed,chain}` | Caps questions at once (`..._CHAIN_MAX__CONCURRENT`), caps each one's time (`..._CHAIN_QUESTION__TIMEOUT`), routes to the person's AI |
| Claude, Gemini | `pkg/client/question/answerer/{claude,gemini}` | Run the Claude CLI or the Gemini CLI through the agent program |
| Agent session | `pkg/domain/service/agent/session` (`agent-session`) | Runs as the `agent` user: sets up one question's folder and environment, runs the CLI, deletes it all |
| MCP door | `pkg/domain/service/agent/mcp` | The bot's own tools (chat, docs, learning) as MCP servers on `/mcp/:server`, each call carrying a token of that question |
| Repositories | `pkg/domain/repository` | Interfaces the domain uses: credentials, conversations, outbox |
| Implementations | `pkg/datastore`, `pkg/client` | Token stores (Secret Manager, Vault, Kubernetes Secrets, memory), GCS, Chat API, git marketplace, GitLab, the docs embedders and the remote docs index, and the local ones (memory, log, anyone) |

Each door turns what arrives into the same `entity.ChatRequest` for the receiver. A gRPC door
would be one more handler over the web chat service (`pkg/domain/service/web/chat`), next to
the REST and WebSocket ones; the login chain and the service stay as they are.

The domain imports no cloud library: a new store (AWS Secrets Manager, for example) is a new
implementation of the same interface, chosen by config ([adapters](configuration.md#adapters)).

## One question

1. Chat sends the event. The HTTP door checks its Google Chat ID token
   (`CLIENT_GOOGLE_AUDIENCE`); the Pub/Sub door trusts the subscription.
2. The receiver reads the person's AI (`/ia`), model (`/model`) and saved tokens.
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
   4. The agent runs as a CLI process; the person's git and Google Cloud logins stay in
      the bot, which adds them to the agent's calls (see [agent process](#agent-process)).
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

Every question, on either AI, runs the agent program given by
`CLIENT_QUESTION_ANSWERER_AGENT_PROGRAM`. In the image that is `/usr/local/bin/claude-agent`,
which switches to the `agent` user and runs `agent-session`.

`agent-session`:

1. Removes the bot's own settings (`INTERNAL_PKG_*`, `BOOST_*`, `CHAT_AGENT_*`; the
   marketplace token among them) from the environment.
2. Creates an empty folder for the question and copies there:
   - the instructions file (`CLAUDE.md` or `GEMINI.md`, see
     [configuration](configuration.md#instructions));
   - the attached files, under `attachments/`.
3. Sets up the person's credentials so that none reaches the agent user. The bot takes every
   credential of the question out of its environment and keeps it in its own memory while
   the question runs; the agent gets, in the same variable, a random stand-in (the token's
   `sample` prefix + `chatagent` + random). Its HTTPS goes through the bot's egress proxy
   (`HTTPS_PROXY`, `DOMAIN_SERVICE_AGENT_PROXY_EGRESS`), whose certificate authority lives
   only in the bot's memory and which the session trusts (Node, Python, curl, gcloud). For a
   host some credential of a running question is for, the proxy opens the connection and
   swaps the stand-in for the value in the URL, the headers and the body (up to 32 MB), and
   the value back for the stand-in in the answer; every other host is tunneled as it is.
   Google logins (`CHAT_AGENT_GCP_CREDENTIALS`, Gemini's) are made into short-lived access
   tokens in the bot: the refresh token never leaves it. Git reaches `https://gitlab.com`
   and `https://bitbucket.org` through the bot's `/credentials/git/` paths
   (`DOMAIN_SERVICE_AGENT_PROXY_URL`), which add the person's token. gcloud, with a config
   dir of the question's own, reads the stand-in of an access token; after each gcloud run
   the session points the GKE clusters of the question's kubeconfig at the bot's
   `/credentials/gke/<project>/<location>/<cluster>/` paths, which add the person's access
   token. Both kinds of paths answer only the question's own token, for its own person.
4. Puts the saved transcript where the CLI resumes from.
5. Runs the CLI, then hands the new transcript back to the bot and deletes the folder.

### Claude

The Claude answerer runs the Claude CLI (`-p`, stream-json) with the tenant's `tools`,
`max_turns`, `system_prompt` and the person's model, loading every plugin of the marketplace
(`--plugin-dir`) and the user settings where the dependency plugins are installed. The bot's
own tools (`send_message`, `search_docs`, the learning queue) reach it as MCP servers over
HTTP on the pod's own port (`DOMAIN_SERVICE_AGENT_MCP_SERVERS_URL`); `search_docs` sends
each search to the [indexer](#docs-indexer).

### Gemini

The Gemini answerer runs the Gemini CLI (version pinned in the image) with
`--approval-mode=yolo`:

- An `oauth_creds.json` with the stand-in of an access token (no refresh token) goes into a
  `HOME` of the question's own; the bot makes the access token from the person's login.
- `GEMINI.md` gets the bot's instructions plus the tenant's `system_prompt` and the
  question's context.
- Every skill of every plugin is linked in `.gemini/skills/` as `<plugin>-<skill>`.
- The bot's tools reach the CLI through the same MCP door as Claude's.
- `GOOGLE_CLOUD_PROJECT` is the asking person's own project (their `gemini_project`
  credential): Gemini Code Assist answers a company account only through a project where that
  person may use it.
- `/model pro` runs `gemini-2.5-pro`: the CLI's own `pro` alias picks a 3.x preview
  model that a Gemini Code Assist project answered with 404.
- The question goes to the CLI's stdin, never on its command line.

## Isolation

- Users: `bot` (uid 1000) holds the pod's cloud identity and the marketplace token;
  `agent` (uid 1001) installs the plugins; each running question runs as a user of its own,
  `agent1`..`agent32` (uids 1002-1033), taken from a pool and given back when it ends. Only
  the `bot` group may run the `setpriv` that switches users, and it drops every capability,
  so the agent never becomes `bot`.
- The pod's iptables refuses the metadata server to uids 1001-1033, so the agent cannot get
  the pod's token.
- Each question has its own folder, `HOME` and `TMPDIR`, deleted at the end; the plugins and
  user settings of `agent` are linked into its `HOME`, to be read. The bot makes the
  question's output, attachments and session folders in `/var/lib/chat-agent/questions/<uid>`
  (`bot:<uid>`, `0710`): only that question's user enters it. The browser profile lives in
  memory.
- Nothing secret goes on a command line, which every user of the pod reads in
  `/proc/<pid>/cmdline`: the question goes to the CLI's stdin, the MCP config (with its
  tokens) to a file of the question, the kubeconfig token to the env of `agent-session`.
- The question's proxy token and stand-ins are bound to its user: the bot finds the uid of
  each connection to it in `/proc/net/tcp` and `/proc/net/tcp6`, swaps only that user's
  stand-ins in the egress proxy and refuses (401) a token sent from another uid at
  `/credentials/git`, `/credentials/gke` and the MCP door. So another question's token, even
  if leaked, works for nothing.
- To check in the pod, with two questions running at once, as the first one's user:
  `cat /proc/<pid of the second>/environ` and `ls /var/lib/chat-agent/questions/<second uid>`
  must both answer `Permission denied`. The tests cover the token side
  (`TestEgressSwapsOnlyTheSendersStandIns`, `TestQuestionsApart` and the 401 of each handler).
- No credential of the person reaches the `agent` user: `env`, `/proc/*/environ` and the
  question's files hold only stand-ins and the question's proxy token, which work only for
  that question's person and hosts and stop working when it ends. Every answer posted to the
  chat (text, files and their names) is masked: each credential the bot holds for the person
  and any key-shaped string (private keys, OAuth and API tokens) become `[masked]`, even when
  the person asks to see their own key; nothing turns this off.
- Every secret and object name starts with the tenant name.

## Docs indexer

`search_docs` is answered by the indexer, a separate process (its own pod) shared by every
chat instance of the company: the same image running `chat-agent-indexer`.

```mermaid
flowchart LR
    subgraph chat["chat instances (any number)"]
        agent["agent: search_docs"]
        remote["remote docs client"]
    end
    subgraph indexer["indexer pod"]
        api["GET /docs/search"]
        index["docs index"]
        embedder["Embedder<br/>onnx | voyage | vertex"]
        vol[("volume<br/>model + vectors")]
    end
    mkt[("Marketplace<br/>git repo")]
    agent --> remote -->|CLIENT_DOCS_REMOTE_URL| api --> index --> vol
    index --> embedder
    indexer -->|clone every N min| mkt
    chat -->|clone every N min| mkt
```

- The indexer keeps its own marketplace copy (git only, no plugin installed), embeds the
  tenant's `docs_path` every new commit (checked every minute) and answers
  `GET /docs/search` with each hit's file relative to `docs_path`. It also serves
  `GET /healthz`, nothing else.
- The model is an embedder (`Name` and `Embed(texts, task)`), chosen by
  `CLIENT_DOCS_EMBEDDER_NAME` in `pkg/client/docs/embedder`: the local ONNX model, the Voyage AI API or Vertex AI. The vectors are kept by model name and section
  hash, so another model embeds everything again.
- A chat instance never loads the model. The remote docs client asks the indexer and points each
  hit at the file in the instance's own marketplace copy, since the indexer's folders do
  not exist in the chat pod. Both AIs get it through the MCP door, as the other bot tools.

## Background tasks

| Task | Every | Started when |
|---|---|---|
| Marketplace refresh (`git ls-remote`, clone new commit, install dependencies) | `DOMAIN_SERVICE_MARKETPLACE_LOADER_REFRESH__EVERY` | `DOMAIN_SERVICE_MARKETPLACE_LOADER_URL` set |
| Docs index of a new commit (indexer only) | `DOMAIN_SERVICE_DOCS_INDEXER_CHECK__EVERY` (1 min) | `chat-agent-indexer` |
| Closed learning items told to who asked | `DOMAIN_SERVICE_LEARNING_CHECK__EVERY` (5 min) | `CLIENT_LEARNING_GITLAB_TOKEN` and `issues_project` set |
