# Import and tenant config Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Bring the original bot's code into chat-agent, turn every customer-specific piece into
tenant configuration read from the company's marketplace, and switch the first customer to it.

**Architecture:** The code is copied as is (package `chat_agent`), then customer constants move to a
`tenant.json` and a `credentials.json` inside the tenant's marketplace. Customer-specific
credential logic (paste checks, cookie parsing, token refresh) becomes commands shipped by the
marketplace and run as the `agent` user. Nothing is committed until the tree has no customer
name; from then on, normal commit + push per task.

**Tech Stack:** Python 3.12, uv, pytest (100% coverage, as today), Claude Agent SDK, Gemini CLI,
Google Chat API, GCP Secret Manager + GCS.

**Spec:** `docs/superpowers/specs/2026-12-05-chat-agent-design.md`

## Global Constraints

- No customer reference in the repo (code, tests, docs, commit messages): check every diff with
  `git diff --cached | grep -inwf .customer-names` → no output (the file is local and untracked).
- Package `chat_agent`, scripts `chat_agent` and `chat-agent-session`, env prefix `CHAT_AGENT_` (was `CLAUDE_BOT_`).
- Code and docs in English; text the user reads stays as it is today (the tenant's language).
- Coverage stays at 100% (`--cov=chat_agent --cov-fail-under=100`).
- Tasks 1–4 run in the working tree with **no commit** (the copied code still names the
  customer); Task 5 is the first commit. Each task ends with the whole suite green.

## Review Focus

- A marketplace without `tenant.json` → the bot refuses to start with a message naming the file
  (Task 2 test `test_missing_tenant_file`).
- A credential command (check/transform/refresh) that hangs or exits non-zero → the user gets the
  tenant's guide again, the stored value is untouched, the bot keeps answering (Task 3 tests
  `test_handler_timeout`, `test_handler_failure_keeps_value`).
- A credential name in `credentials.json` that collides with a built-in (`claude`, `gemini`) →
  start refused (Task 3 `test_builtin_name_collision`).
- Marketplace refresh to a commit whose `tenant.json` is invalid → keep serving the previous
  commit, log the error (Task 4 `test_bad_tenant_keeps_previous`).
- A leftover customer name in a string the user never sees (log, docstring) → caught by the grep
  gate in Task 5, not by tests.

---

### Task 1: Copy and rename

**Files:**
- Create (copied from the original repo's tracked files): `src/chat_agent/**`, `tests/**`,
  `pyproject.toml`, `uv.lock`, `Dockerfile`, `docker/**`, `.dockerignore`.
- Not copied: `docs/`, `CLAUDE.md`, CI files, catalog files, `commands.json`, logo assets.

- [ ] **Step 1:** `git archive HEAD src tests pyproject.toml uv.lock Dockerfile docker .dockerignore | tar -x -C <chat-agent>` from the original repo (no history comes along).
- [ ] **Step 2:** Rename the package folder to `src/chat_agent`, every `import`/`from` of the old
  package, `[project]` name, scripts (`chat-agent = "chat_agent.main:run"`,
  `chat-agent-session = "chat_agent.agent_session:main"`), `--cov=chat_agent`, hatch `packages`, and every
  `CLAUDE_BOT_` → `CHAT_AGENT_` (code, tests, Dockerfile, `docker/*`). Static image renamed to
  `src/chat_agent/static/bot.png`.
- [ ] **Step 3:** Run `uv sync && uv run pytest -q` → all pass, coverage 100%.

### Task 2: Tenant config replaces `commands.json` and the hard-coded constants

**Files:**
- Create: `src/chat_agent/domain/tenant.py`, `tests/test_tenant.py`
- Modify: `src/chat_agent/domain/command.py` (catalog built from the tenant), `src/chat_agent/config.py`
  (drop `commands_file`; `PluginSource.project` has no default), `src/chat_agent/main.py`,
  `src/chat_agent/adapters/agent_sdk.py`, `src/chat_agent/adapters/gemini_cli.py`,
  `src/chat_agent/agent_session.py`, `src/chat_agent/adapters/gitlab_issues.py`,
  `src/chat_agent/adapters/docs_index.py`, `src/chat_agent/adapters/chat_tools.py`,
  `src/chat_agent/domain/webhook_service.py`, `src/chat_agent/adapters/gemini_failure.py`

**Interfaces:**
- Produces:
  ```python
  @dataclass(frozen=True)
  class Tenant:
      name: str                      # tenant id, used in storage keys (Task 6)
      bot_name: str
      command: Command               # models, tools, max_turns, system_prompt, credentials
      instructions: Path             # agent CLAUDE.md, relative to the marketplace root
      allowed_sites: tuple[str, ...] # always open in the browser MCP
      recipient_hint: str            # e.g. "email (name@company.com) or spaces/..."
      gemini_project: str | None
      dependency_marketplaces: dict[str, str]  # name -> git source
      whole_marketplaces: tuple[str, ...]
      issues_project: str | None     # learning queue; None = agent cannot learn
      docs_path: str | None          # docs indexed by buscar_docs; None = no index
      model_unavailable: str         # message when a Gemini model is not in the plan

  class TenantError(Exception): ...
  def load_tenant(marketplace_root: Path) -> Tenant  # reads <root>/.chat-agent/tenant.json
  ```
- Consumes: `Command` from `domain/command.py` (unchanged fields).

- [ ] **Step 1: Write the failing tests** in `tests/test_tenant.py`:
  `test_loads_all_fields` (fixture JSON with every field → equal `Tenant`),
  `test_missing_tenant_file` (`TenantError`, message contains `.chat-agent/tenant.json`),
  `test_optional_fields_default` (no `issues_project`/`docs_path`/`gemini_project` → `None`),
  `test_unknown_field_rejected` (`TenantError` naming the field).
- [ ] **Step 2:** `uv run pytest tests/test_tenant.py -q` → FAIL (module missing).
- [ ] **Step 3:** Implement `load_tenant`; `command` is the former single `commands.json` entry
  nested under `"command"`.
- [ ] **Step 4:** Replace each constant with the tenant field: allowed-sites list (agent_sdk,
  gemini_cli), Gemini project (agent_session, credential), issues project (gitlab_issues,
  config), docs folder (docs_index), dependency/whole marketplaces (main), recipient hint
  (chat_tools, webhook_service), model-unavailable text (gemini_failure). Fallback instructions
  file `src/chat_agent/agent_claude.md` rewritten with no customer content (what the bot is, where it
  runs, how it answers).
- [ ] **Step 5:** Update the existing tests that asserted the old constants to read them from a
  test tenant fixture in `tests/conftest.py`; run the full suite → pass, 100%.

### Task 3: Credentials declared by the tenant

**Files:**
- Create: `src/chat_agent/domain/credential_catalog.py`, `src/chat_agent/adapters/credential_handler.py`,
  `src/chat_agent/adapters/oauth.py` (from `grafana_oauth.py`), `tests/test_credential_catalog.py`,
  `tests/test_credential_handler.py`, `tests/test_oauth.py`
- Modify: `src/chat_agent/domain/credential.py` (keeps only the built-ins `claude` and `gemini`),
  `src/chat_agent/main.py`
- Delete: `src/chat_agent/adapters/senior_token.py`, `src/chat_agent/adapters/grafana_oauth.py` and their
  tests (behavior moves to handlers / generic OAuth)

**Interfaces:**
- `<root>/.chat-agent/credentials.json` entries:
  ```json
  {"name": "erp", "env": "ERP_TOKEN", "title": "...", "steps": ["..."], "sample": "eyJ",
   "use": "...", "email_env": "", "required": false,
   "check": "handlers/erp.py check", "transform": "handlers/erp.py parse",
   "refresh": "handlers/erp.py refresh",
   "oauth": {"authorize_url": "...", "token_url": "...", "client_id": "...",
             "scopes": ["..."], "mcp_url": "..."}}
  ```
  `check`/`transform`/`refresh`/`oauth` are optional. Commands are relative to the marketplace
  root.
- Produces:
  ```python
  def load_credentials(root: Path, builtins: dict[str, CredentialKind]) -> dict[str, CredentialKind]
  class CredentialHandler:
      def __init__(self, root: Path, run_as: str, timeout: float) -> None
      async def check(self, kind: CredentialKind, value: str) -> str | None   # why not usable
      async def transform(self, kind: CredentialKind, value: str) -> str      # value to store
      async def refresh(self, kind: CredentialKind, stored: str) -> str | None  # new stored or None
  class OAuthFlow:  # former GrafanaOAuth, endpoints from kind.oauth
  ```
  Handler protocol: value on stdin; `check` prints the reason (exit 0, empty = usable);
  `transform`/`refresh` print the new value on stdout; non-zero exit or timeout = failure.
  `refresh` runs before each question that uses the credential; the env gets the stored value
  (or, for handlers that print a JSON with `env`, that field).
- Consumes: `CredentialKind` (fields unchanged; `check` becomes the handler call).

- [ ] **Step 1: Write the failing tests:** `test_loads_tenant_kinds_and_builtins`,
  `test_builtin_name_collision` (start refused), `test_handler_check_reason`,
  `test_handler_transform`, `test_handler_refresh_updates_store`,
  `test_handler_timeout` (guide shown again, value untouched),
  `test_handler_failure_keeps_value`, `test_oauth_endpoints_from_kind` (authorize link built
  from `oauth.authorize_url` + PKCE, as the current OAuth tests check).
- [ ] **Step 2:** Run them → FAIL.
- [ ] **Step 3:** Implement; port the current OAuth tests to `OAuthFlow` with endpoints from a
  test kind.
- [ ] **Step 4:** `CommandCatalog` validates `credentials`/`optional_credentials` against the
  loaded catalog (unknown name → start refused). Full suite → pass, 100%.

### Task 4: Marketplace from any git host

**Files:**
- Create: `src/chat_agent/adapters/git_marketplace.py`, `tests/test_git_marketplace.py`
- Modify: `src/chat_agent/config.py` (`PluginSource`: `url`, `ref`, `token`), `src/chat_agent/main.py`
- Delete: `src/chat_agent/adapters/gitlab_plugins.py` + test

**Interfaces:**
- Produces: `class GitMarketplace` with the same methods `main.py` uses from the GitLab
  downloader today (`current_commit() -> str`, `download(commit: str, into: Path) -> None`),
  using `git ls-remote <url> <ref>` and `git clone --depth 1 --branch <ref>`; the token goes in
  an `http.extraHeader`, never in the URL or logs.
- Env: `CHAT_AGENT_MARKETPLACE_URL` (required unless `CHAT_AGENT_MARKETPLACE_ROOT`), `CHAT_AGENT_MARKETPLACE_REF`
  (default `main`), `CHAT_AGENT_PLUGIN_TOKEN`.

- [ ] **Step 1: Write the failing tests** against a local bare repo in `tmp_path`:
  `test_current_commit`, `test_download_commit`, `test_token_not_in_logs`,
  `test_bad_tenant_keeps_previous` (new commit with invalid `tenant.json` → pointer stays on the
  previous folder, error logged).
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Full suite → pass, 100%.

### Task 5: Clean tree, first commit

**Files:** `README.md` (what it is, env vars, `tenant.json`/`credentials.json` reference),
`tests/fixtures/marketplace/.chat-agent/{tenant.json,credentials.json}` (fictional company "Acme").

- [ ] **Step 1:** `git ls-files -co --exclude-standard | xargs grep -inwf .customer-names` → no
  output; fix every hit (docstrings, comments, test data, log text).
- [ ] **Step 2:** `uv run ruff check && uv run ruff format --check && uv run pytest -q` → pass.
- [ ] **Step 3:** Commit `feat: import bot engine with tenant config` and push.

### Task 6: Tenant-scoped storage

**Files:** Modify `src/chat_agent/adapters/secret_manager.py`, `gcs_conversations.py`,
`gcs_images.py`, `gcs_outbox.py`; tests alongside.

- Secret id becomes `chat-agent-<tenant>-user-<type>-<sha256(email)[:32]>`; GCS objects get a
  `<tenant>/` prefix. Self-hosted single tenant uses the same layout.
- [ ] Tests first (`test_secret_id_has_tenant`, `test_history_key_has_tenant`, one per adapter),
  then implement, full suite, commit + push.
- Migration note for the first customer: existing secrets/objects keep the old names; Task 8
  copies them once (script in Task 8).

### Task 7: First customer's tenant files (in the customer's marketplace, not here)

- [ ] Write `.chat-agent/tenant.json`, `.chat-agent/credentials.json` and `handlers/` in the first
  customer's marketplace, moving there every value removed in Tasks 2–3 (sites, projects, guides,
  cookie parsing and refresh of the HR system, OAuth endpoints of the observability system).
- [ ] Port the removed tests of the HR handler into the marketplace's handler tests.
- [ ] Run chat-agent locally with `CHAT_AGENT_MARKETPLACE_ROOT` pointing at that checkout and
  `CHAT_AGENT_LOCAL=1`; ask one question per credential kind → same answers as the original bot.

### Task 8: Switch the first customer

- [ ] Image: GitHub Actions in chat-agent builds and pushes on tag `v*` to a private registry the
  customer's cluster can pull from (pick when doing this task; default: GHCR + pull secret).
- [ ] One-off script (kept out of the repo) copies secrets/history to the Task 6 names.
- [ ] Customer manifest: new image, `CLAUDE_BOT_*` → `CHAT_AGENT_*`, `CHAT_AGENT_MARKETPLACE_URL`.
- [ ] Beta tag, wait for the pod, test in the chat: a question, `/token` of each kind, history,
  image answer, webhook, learning queue.
- [ ] Only after it works in the pod: archive the original repo (ask João first).

## Next plan (not in this one)

Spec items left for the second plan, after the first customer runs on chat-agent: channel
interface (Google Chat behind it), company-scoped credentials (`scope: "company"`,
`by: "profile"`), company API key for the Claude engine (SaaS default), and the SaaS
deployment with more than one tenant.
