# Web channel and chat front Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** chat-agent answers through its own chat API (REST + WebSocket) and a web chat page,
with the login chosen per install among OIDC/JWT, SAML, trusted proxy header, API key and local
password.

**Architecture:** A transport-neutral `ChatApi` service (domain) turns web calls into the same
`ChatRequest` the Google Chat door builds and hands it to the existing `BotService`; a
`WebReplier` keeps the bot's messages in a `WebMessages` store and pushes each change to an
in-process `Hub` the WebSocket listens to. `web_http.py` maps REST/WebSocket to `ChatApi` and
nothing else, so a gRPC door later maps to the same calls. Authentication is an `Authenticator`
port fed a plain mapping of lower-case header names (HTTP headers today, gRPC metadata later);
adapters are picked by `CHAT_AGENT_AUTH`, like the token stores by `CHAT_AGENT_TOKEN_STORE`.

**Tech Stack:** Python 3.12, FastAPI (REST + WebSocket), PyJWT[crypto] (already in the lock),
python3-saml (SAML only), stdlib `hashlib.scrypt`/`hmac` (passwords, session cookie), plain
HTML/JS/CSS page (no build step), pytest + 100 % coverage, mypy strict, ruff.

**Spec:** `docs/superpowers/specs/2026-12-06-web-channel-design.md`

**Split:** token-by-token streaming of the answer from the Claude SDK / Gemini CLI is a second
plan. Here the WebSocket pushes each message change (the `...` placeholder, then the answer),
which is the same event the streaming plan will send more often.

## Global Constraints

- Everything in English: code, docs, tests, errors, the page's text.
- No customer reference anywhere (grep the diff against `.customer-names` before each commit).
- The core stays generic: a new login form is one adapter module with `open_authenticator` and
  one line in `AUTHENTICATORS`, never a change in the domain or the doors.
- The domain imports no web, cloud or auth library (`fastapi`, `jwt`, `onelogin` only in
  adapters and doors).
- User id = the email the login gives, same key as Google Chat (tokens, history).
- `CHAT_AGENT_CHANNEL`: `google-chat` (default, today's behaviour unchanged) or `web`.
- Coverage stays at 100 % (`--cov-fail-under=100`), `mypy --strict` and `ruff` clean.
- No gRPC code now; nothing in `ChatApi` or `Authenticator` may take a FastAPI/Starlette type.

## Review Focus

- A person opening another person's conversation id (guessing or copying the URL) gets 404, never
  the messages: `ChatApi` checks the owner on every call.
- A WebSocket opened without a valid login is closed with code 4401 before any event is sent.
- A JWT signed by an unknown key, expired, or with another audience is refused, and a JWKS key
  rotation (new `kid`) is accepted after one re-fetch.
- The trusted-header method is refused at start when no proxy secret/JWT check is configured and
  the request did not come from an allowed proxy address.
- Two tabs of the same person on the same conversation both receive the answer.

---

### Task 1: `Authenticator` port and registry

**Files:**
- Create: `src/chat_agent/domain/auth.py`
- Create: `src/chat_agent/adapters/authenticators.py`
- Test: `tests/test_auth.py`

**Interfaces:**
- Produces:
  - `class Unauthenticated(Exception)` — message safe to show.
  - `@dataclass(frozen=True) class Identity: user: str` (email, lower-cased).
  - `class Authenticator(Protocol): async def authenticate(self, headers: Mapping[str, str]) -> Identity` — raises `Unauthenticated`; `headers` keys are lower-case.
  - `class ChainAuthenticator(Authenticator)`: `__init__(self, methods: Sequence[Authenticator])`; returns the first identity, raises `Unauthenticated("no valid login")` when all refuse.
  - `adapters/authenticators.py`: `OpenAuthenticator = Callable[[Mapping[str, str], str, float], Authenticator]` (env, tenant, timeout) and `AUTHENTICATORS: Mapping[str, OpenAuthenticator]`, filled by later tasks.

- [ ] **Step 1: Write the failing tests** — `test_chain_returns_first_identity`, `test_chain_refuses_when_all_refuse` (asserts `str(error) == "no valid login"`), `test_identity_lowercases_user` (`Identity.of("Ana@X.COM").user == "ana@x.com"`).
- [ ] **Step 2:** `uv run pytest tests/test_auth.py -v` → FAIL (module missing).
- [ ] **Step 3:** Implement (`Identity.of(email: str) -> Identity` classmethod strips and lower-cases).
- [ ] **Step 4:** `uv run pytest tests/test_auth.py -v` → PASS.
- [ ] **Step 5:** Commit `feat: Authenticator port for the web channel`.

### Task 2: JWT / OIDC authenticator

**Files:**
- Create: `src/chat_agent/adapters/auth_jwt.py`
- Test: `tests/test_auth_jwt.py`
- Modify: `pyproject.toml` (add `pyjwt[crypto]` to `dependencies`), `src/chat_agent/adapters/authenticators.py`

**Interfaces:**
- Consumes: Task 1.
- Produces: `NAME = "jwt"`; `class JwtAuthenticator`: `__init__(self, jwks: JwksSource, issuer: str, audience: str, email_claim: str = "email")`; reads `authorization: Bearer <jwt>`; `JwksSource` is `Callable[[str], Mapping]` (kid → JWK, re-fetched once on an unknown `kid`).
  `open_authenticator(env, tenant, timeout)` reads `CHAT_AGENT_AUTH_JWT_ISSUER` (required), `CHAT_AGENT_AUTH_JWT_AUDIENCE` (required), `CHAT_AGENT_AUTH_JWT_JWKS_URL` (default: `jwks_uri` of `<issuer>/.well-known/openid-configuration`), `CHAT_AGENT_AUTH_JWT_EMAIL_CLAIM` (default `email`); missing required → `ConfigError`.
  This one method covers OIDC providers (Google, Entra, Okta, Keycloak, Auth0) and any gateway that signs JWTs.

- [ ] **Step 1: Failing tests** with an RSA key made in the test: valid token → `Identity("ana@x.com")`; expired → `Unauthenticated`; wrong `aud` → `Unauthenticated`; wrong `iss` → `Unauthenticated`; unknown `kid` → JWKS fetched again and accepted when the new set has it (fetch count 2); no `authorization` header → `Unauthenticated`; token without the email claim → `Unauthenticated`; `open_authenticator` without issuer → `ConfigError`; discovery used when no JWKS URL (fake session returns `{"jwks_uri": ...}`).
- [ ] **Step 2:** run → FAIL.
- [ ] **Step 3:** Implement with `jwt.decode(token, key, algorithms=["RS256","ES256"], audience=..., issuer=...)`; register `NAME` in `AUTHENTICATORS`.
- [ ] **Step 4:** run → PASS.
- [ ] **Step 5:** Commit `feat: JWT/OIDC login for the web channel`.

### Task 3: API key, trusted header and local password authenticators

**Files:**
- Create: `src/chat_agent/adapters/auth_api_key.py`, `auth_header.py`, `auth_password.py`
- Test: `tests/test_auth_api_key.py`, `tests/test_auth_header.py`, `tests/test_auth_password.py`
- Modify: `src/chat_agent/adapters/authenticators.py`

**Interfaces:**
- `auth_api_key`: `NAME = "api-key"`. Reads `CHAT_AGENT_AUTH_API_KEYS_FILE`: JSON `{"<system>": {"sha256": "<hex of key>"}}`. Request sends `x-api-key: <key>` and `x-chat-user: <email>` (the person the system acts for). Unknown key → `Unauthenticated`; missing `x-chat-user` → `Unauthenticated("x-chat-user is required with an API key")`. Compare with `hmac.compare_digest`.
- `auth_header`: `NAME = "header"`. `CHAT_AGENT_AUTH_HEADER_NAME` (default `x-forwarded-email`) and `CHAT_AGENT_AUTH_HEADER_SECRET` (required; the proxy sends it in `x-proxy-secret`). Missing secret at start → `ConfigError`. Wrong/missing secret → `Unauthenticated`.
- `auth_password`: `NAME = "password"`. `CHAT_AGENT_AUTH_USERS_FILE`: JSON `{"<email>": "scrypt$<salt hex>$<hash hex>"}`; request sends `authorization: Basic <b64 email:password>`. Plus `def hash_password(password: str) -> str` and a console script `chat-agent-password` (prints the hash of a password read from stdin) in `pyproject.toml`.

- [ ] **Step 1: Failing tests**: each method's accept case, wrong secret/key/password, missing header, missing config → `ConfigError`, `hash_password` round-trip, password compare uses the stored salt.
- [ ] **Step 2:** run → FAIL.
- [ ] **Step 3:** Implement; register the three names.
- [ ] **Step 4:** run → PASS.
- [ ] **Step 5:** Commit `feat: API key, proxy header and password logins`.

### Task 4: Browser session (cookie) and interactive login routes

**Files:**
- Create: `src/chat_agent/adapters/web_session.py`, `src/chat_agent/web_login.py`
- Test: `tests/test_web_session.py`, `tests/test_web_login.py`

**Interfaces:**
- `web_session`: `class SessionCookie(Authenticator)`: `__init__(self, key: bytes, max_age: timedelta = timedelta(hours=12), now=utc_now)`; `issue(identity: Identity) -> str` (value `b64(email|expiry)|hmac-sha256`); `authenticate` reads cookie `chat_agent_session` from the `cookie` header. Key from `CHAT_AGENT_SESSION_KEY` (required when `CHAT_AGENT_CHANNEL=web`).
- `web_login`: `def login_routes(app: FastAPI, cookie: SessionCookie, oidc: OidcLogin | None, password: Authenticator | None, saml: SamlLogin | None) -> None`:
  - `GET /auth/oidc` → redirect to the issuer's authorization endpoint (code + PKCE, `state` in a short-lived signed cookie); `GET /auth/oidc/callback` → exchanges the code, checks the ID token with the Task 2 `JwtAuthenticator`, sets the session cookie, redirects to `/`. `OidcLogin` reads `CHAT_AGENT_AUTH_OIDC_CLIENT_ID` / `_CLIENT_SECRET` plus the Task 2 issuer.
  - `POST /auth/password` (form `email`, `password`) → session cookie or 401.
  - `POST /auth/logout` → clears the cookie.
  - `GET /auth/methods` → `{"methods": ["oidc", "password", "saml"]}` (only the enabled interactive ones; the page draws its buttons from it).
- Cookie flags: `HttpOnly`, `Secure` (unless local mode), `SameSite=Lax`, `Path=/`.

- [ ] **Step 1: Failing tests**: issued cookie authenticates; tampered or expired cookie → `Unauthenticated`; OIDC callback with wrong `state` → 400; OIDC full round-trip with a fake token endpoint; password login sets cookie; logout clears it; `/auth/methods` lists only enabled ones.
- [ ] **Step 2:** run → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** run → PASS.
- [ ] **Step 5:** Commit `feat: browser session and interactive logins`.

### Task 5: SAML 2.0 login

**Files:**
- Create: `src/chat_agent/adapters/auth_saml.py`
- Test: `tests/test_auth_saml.py`
- Modify: `pyproject.toml` (`python3-saml`), `Dockerfile` (`libxmlsec1` runtime packages), `src/chat_agent/web_login.py` (`GET /auth/saml`, `POST /auth/saml/acs`, `GET /auth/saml/metadata`)

**Interfaces:**
- `class SamlLogin`: `__init__(self, settings: Mapping[str, object])`; `redirect_url(relay: str) -> str`; `identity(form: Mapping[str, str]) -> Identity` (raises `Unauthenticated` on an invalid/unsigned response). Settings from `CHAT_AGENT_AUTH_SAML_IDP_METADATA_URL` (required), `CHAT_AGENT_AUTH_SAML_SP_ENTITY_ID` (default `<public url>/auth/saml/metadata`), email from NameID or attribute `CHAT_AGENT_AUTH_SAML_EMAIL_ATTRIBUTE`.

- [ ] **Step 1: Failing tests** with a fake `OneLogin_Saml2_Auth` (inject the factory): valid response → session cookie; errors from the library → 401; metadata route returns XML.
- [ ] **Step 2:** run → FAIL. **Step 3:** implement. **Step 4:** run → PASS (and `tests/test_dockerfile.py` updated for the new packages).
- [ ] **Step 5:** Commit `feat: SAML login`.

### Task 6: `ChatApi` service and `WebMessages` store

**Files:**
- Create: `src/chat_agent/domain/web.py`, `src/chat_agent/adapters/gcs_web_messages.py`
- Modify: `src/chat_agent/adapters/local.py` (`MemoryWebMessages`, `MemoryUploads`)
- Test: `tests/test_web.py`, `tests/test_gcs_web_messages.py`

**Interfaces:**
- Consumes: `BotService.receive(ChatRequest) -> Reply`, `Replier`, `Media`.
- Produces (all plain dataclasses, no web types):
  - `WebMessage(id: str, conversation: str, author: Literal["user","agent"], text: str, images: tuple[str,...], files: tuple[tuple[str,str],...], buttons: tuple[tuple[str,str],...], created: datetime, pending: bool)`.
  - `Conversation(id: str, title: str, updated: datetime)`.
  - `class WebMessages(Protocol)`: `conversations(user) -> list[Conversation]` (newest first), `create(user, title) -> Conversation`, `owner(conversation) -> str | None`, `messages(conversation) -> list[WebMessage]`, `add(message) -> None`, `replace(message) -> None`, `delete(user, conversation) -> None`. Adapters: memory and GCS (`<tenant>/web/<sha256(user)>/<conversation>.json` + an index file per user), same bucket as history.
  - `class Uploads(Protocol)`: `put(user, name, content_type, content) -> str` (resource id), and it is also a `Media` (`download(resource)`).
  - `class Hub`: `subscribe(user) -> AsyncIterator[ChatEvent]`, `publish(user, event)`; `ChatEvent(kind: Literal["message","conversation"], message: WebMessage | None, conversation: Conversation | None)`.
  - `class WebReplier(Replier)`: `post` adds an agent `WebMessage` (`pending=True`) and publishes; `update` replaces it (`pending=False`, images/files/buttons) and publishes. `space` = `web/<conversation>`; the message name is `web/<conversation>/<id>`.
  - `class ChatApi`: `list(user)`, `create(user, title)`, `history(user, conversation)`, `delete(user, conversation)`, `send(user, conversation, text, attachments: Sequence[tuple[str,str,str]]) -> WebMessage` (name, content type, upload id), `events(user) -> AsyncIterator[ChatEvent]`. `send` stores the user's message, calls `BotService.receive(ChatRequest(space=f"web/{c}", thread=c, command=..., question=..., user=user, direct=True, attachments=...))` (command parsed like `_command_and_question` for text starting with `/`), then: no followup → agent message with the reply text and buttons; followup → `WebReplier.post(...)` and the followup scheduled with `asyncio.create_task` (kept in a set so it is not collected).
  - Every call on a conversation whose `owner` is not `user` raises `NotFound`.
- Title of a new conversation: first 60 characters of its first message (Claude's call).

- [ ] **Step 1: Failing tests** (fake `BotService` returning fixed `Reply`s): send without followup stores user + agent messages; send with followup posts `...` then the update replaces it, and both events reach a subscriber; another user's conversation → `NotFound` on history/send/delete; `/token claude x` reaches the service as `command="token"`; two subscribers of the same user both get the event; uploads reach the service as `Attachment(resource=<id>)`; GCS store round-trip against the fake storage session used by `test_gcs_conversations.py`.
- [ ] **Step 2:** run → FAIL. **Step 3:** implement. **Step 4:** run → PASS.
- [ ] **Step 5:** Commit `feat: ChatApi service for the web channel`.

### Task 7: REST and WebSocket doors

**Files:**
- Create: `src/chat_agent/web_http.py`
- Test: `tests/test_web_http.py`

**Interfaces:**
- Consumes: `ChatApi`, `Authenticator` (chain of the enabled methods + `SessionCookie`).
- Produces `def web_routes(app: FastAPI, api: ChatApi, auth: Authenticator, uploads: Uploads, max_upload: int = 20 * 1024 * 1024) -> None`:
  - `GET /api/conversations` → `[Conversation]`
  - `POST /api/conversations` `{title?}` → `Conversation`
  - `GET /api/conversations/{id}/messages` → `[WebMessage]`
  - `DELETE /api/conversations/{id}` → 204
  - `POST /api/conversations/{id}/messages` `{text, attachments: [upload ids]}` → `WebMessage`
  - `POST /api/uploads` (multipart, one file) → `{id, name, content_type}`; over `max_upload` → 413
  - `GET /api/me` → `{user}`
  - `WS /api/events`: login checked from the handshake headers (cookie or `authorization`); refused → close 4401. Server → client: `{"type": "message"|"conversation", ...}`. Client → server: `{"type": "send", "conversation", "text", "attachments"}` (same as the POST).
  - `Unauthenticated` → 401, `NotFound` → 404. Headers handed to `auth` as `{k.lower(): v}`.

- [ ] **Step 1: Failing tests** with `TestClient` and its `websocket_connect`: each route's happy path; 401 without login; 404 on another user's conversation; WS refused → 4401; WS send → receives the `...` event then the answer event; upload over the limit → 413.
- [ ] **Step 2:** run → FAIL. **Step 3:** implement. **Step 4:** run → PASS.
- [ ] **Step 5:** Commit `feat: REST and WebSocket API of the web channel`.

### Task 8: The chat page

**Files:**
- Create: `src/chat_agent/static/web/index.html`, `app.js`, `style.css`
- Modify: `src/chat_agent/web_http.py` (`GET /` serves `index.html` when the channel is `web`; `/static/web/*`)
- Test: `tests/test_web_http.py` (page served, has no external script hosts, has `Content-Security-Policy: default-src 'self'`)

**Interfaces:** the page uses only the Task 4 and Task 7 routes.
- Not logged in (`/api/me` 401): buttons from `/auth/methods` (and an email/password form when `password` is on).
- Logged in: left, conversation list + "New conversation"; right, messages (markdown rendered by a small local renderer: paragraphs, code blocks, lists, links, bold/italic; HTML escaped first), images inline, files and login buttons as links, attach button, input with Enter to send / Shift+Enter new line, `...` shown while pending.
- Reconnects the WebSocket with backoff (1 s → 30 s) and reloads the open conversation after reconnecting.
- Light and dark by `prefers-color-scheme`; usable at 380 px wide.

- [ ] **Step 1:** Failing tests for the served page and CSP header.
- [ ] **Step 2:** run → FAIL. **Step 3:** write the page. **Step 4:** run → PASS.
- [ ] **Step 5:** Run locally (`CHAT_AGENT_LOCAL=1 CHAT_AGENT_CHANNEL=web CHAT_AGENT_AUTH=password ...`) and drive it with the browser: log in, ask, see `...` then the answer, open a second tab and see it arrive there too.
- [ ] **Step 6:** Commit `feat: web chat page`.

### Task 9: Wiring, config and docs

**Files:**
- Modify: `src/chat_agent/config.py` (`Channel` enum, `channel`, `auth_methods: tuple[str,...]` from comma-separated `CHAT_AGENT_AUTH`, `session_key`), `src/chat_agent/main.py`, `docs/configuration.md`, `docs/architecture.md`, `docs/usage.md`, `README.md`
- Test: `tests/test_config.py`, `tests/test_main.py`

**Interfaces:**
- `CHAT_AGENT_CHANNEL=web`: no Chat API session, no `POST /`; replier = `WebReplier`, media = `Uploads`, messages = GCS store with a history bucket, memory otherwise (local mode); webhook `send` to an email posts into that person's newest web conversation (creating one titled "Messages"). Routes: Task 4 + Task 7 + Task 8 + `/healthz`.
- `CHAT_AGENT_AUTH` names unknown to `AUTHENTICATORS` (or `oidc`/`saml` interactive names) → `ConfigError` listing the known ones. Web channel without `CHAT_AGENT_AUTH` → `ConfigError` (outside local mode, where `password` with a users file or a fixed local user `local@localhost` is used).
- Docs: env table rows for every new variable; architecture gets the web door and the gRPC note (one more door over `ChatApi`).

- [ ] **Step 1: Failing tests**: settings parse; unknown method → `ConfigError`; `build_app` with the web channel serves `/api/me` and not `POST /`; google-chat default unchanged (existing tests pass untouched).
- [ ] **Step 2:** run → FAIL. **Step 3:** implement and write the docs. **Step 4:** `uv run pytest` (100 % coverage), `uv run mypy`, `uv run ruff check` → all clean.
- [ ] **Step 5:** Commit `feat: web channel wired by CHAT_AGENT_CHANNEL`.
