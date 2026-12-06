# Web channel and chat front Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** chat-agent answers through its own chat API (REST + WebSocket) and a web chat page,
with the login chosen per install among OIDC/JWT, SAML, trusted proxy header, API key and local
password.

**Architecture:** A transport-neutral `ChatAPI` service (domain) turns web calls into the same
`ChatRequest` the Google Chat door builds and hands it to the Go bot service (#8); a
`WebReplier` keeps the bot's messages in a `WebMessages` store and pushes each change to an
in-process `Hub` the WebSocket listens to. `internal/web/http.go` maps REST/WebSocket to `ChatAPI` and
nothing else, so a gRPC door later maps to the same calls. Authentication is an `Authenticator`
port fed a plain mapping of lower-case header names (HTTP headers today, gRPC metadata later);
adapters are picked by `CHAT_AGENT_AUTH`, like the token stores by `CHAT_AGENT_TOKEN_STORE`.

**Tech Stack:** Go on `github.com/xgodev/boost` (docs/go/README.md, issue #8), `net/http` +
`github.com/coder/websocket`, `github.com/golang-jwt/jwt/v5` + `github.com/MicahParks/keyfunc/v3`
(JWKS), `golang.org/x/oauth2` + `github.com/coreos/go-oidc/v3` (browser OIDC),
`github.com/crewjam/saml` (SAML), `golang.org/x/crypto/scrypt`, stdlib `crypto/hmac`; the page is
plain HTML/JS/CSS embedded with `embed` (no build step); `go test -race`, `go vet`,
`golangci-lint`.

**Logins and WebSocket come from boost** (xgodev/boost#319, João 2026-12-06: the feature goes in boost): Tasks 1-5 below are built there as echo plugins; here they become config of those plugins plus reading the identity from the context.

**Depends on:** the Go core of #8 (`ChatRequest`, the bot service, the `Replier`/`Media` ports,
config). Tasks 1-5 (logins) and 8 (page) need none of it and may start first; 6, 7 and 9 start
once the core is on `main`. Package paths below follow `internal/<area>`; adapt them to the
layout #8 lands with, keeping one package per area.

**Spec:** `docs/superpowers/specs/2026-12-06-web-channel-design.md`

**Split:** token-by-token streaming of the answer from the Claude SDK / Gemini CLI is a second
plan. Here the WebSocket pushes each message change (the `...` placeholder, then the answer),
which is the same event the streaming plan will send more often.

## Global Constraints

- Everything in English: code, docs, tests, errors, the page's text.
- No customer reference anywhere (grep the diff against `.customer-names` before each commit).
- The core stays generic: a new login form is one adapter module with `open_authenticator` and
  one line in `AUTHENTICATORS`, never a change in the domain or the doors.
- The domain imports no web, cloud or auth library (`net/http`, JWT, SAML only in adapters and
  doors).
- User id = the email the login gives, same key as Google Chat (tokens, history).
- `CHAT_AGENT_CHANNEL`: `google-chat` (default, today's behaviour unchanged) or `web`.
- Every package has tests; `go test -race ./...`, `go vet ./...` and `golangci-lint run` clean.
- No gRPC code now; nothing in `ChatAPI` or `Authenticator` may take an `*http.Request` or any
  `net/http` type.
- Python is not used for any of this (CLAUDE.md).

## Review Focus

- A person opening another person's conversation id (guessing or copying the URL) gets 404, never
  the messages: `ChatAPI` checks the owner on every call.
- A WebSocket opened without a valid login is closed with code 4401 before any event is sent.
- A JWT signed by an unknown key, expired, or with another audience is refused, and a JWKS key
  rotation (new `kid`) is accepted after one re-fetch.
- The trusted-header method is refused at start when no proxy secret/JWT check is configured and
  the request did not come from an allowed proxy address.
- Two tabs of the same person on the same conversation both receive the answer.

---

### Task 1: `Authenticator` port and registry

**Files:**
- Create: `internal/auth/auth.go`
- Create: `internal/auth/registry.go`
- Test: `internal/auth/auth_test.go`

**Interfaces:**
- Produces:
  - `var ErrUnauthenticated = errors.New("unauthenticated")`; adapters wrap it (`fmt.Errorf("...: %w", ErrUnauthenticated)`), message safe to show.
  - `type Identity struct{ User string }` (email, lower-cased) and `func NewIdentity(email string) Identity`.
  - `type Authenticator interface { Authenticate(ctx context.Context, headers map[string]string) (Identity, error) }` — `headers` keys are lower-case.
  - `type Chain []Authenticator` implementing `Authenticator`: first identity wins; all refuse → error `no valid login` wrapping `ErrUnauthenticated`.
  - `internal/auth/registry.go`: `type Opener func(env map[string]string, tenant string, timeout time.Duration) (Authenticator, error)` and `var Authenticators = map[string]Opener{}`, filled by later tasks.

- [ ] **Step 1: Write the failing tests** — `TestChainReturnsFirstIdentity`, `TestChainRefusesWhenAllRefuse` (`errors.Is(err, ErrUnauthenticated)` and message `no valid login`), `TestNewIdentityLowercases` (`NewIdentity(" Ana@X.COM").User == "ana@x.com"`).
- [ ] **Step 2:** `go test -race ./internal/...` → FAIL (package missing).
- [ ] **Step 3:** Implement (`NewIdentity` trims and lower-cases).
- [ ] **Step 4:** `go test -race ./internal/auth/...` → PASS.
- [ ] **Step 5:** Commit `feat: Authenticator port for the web channel`.

### Task 2: JWT / OIDC authenticator

**Files:**
- Create: `internal/auth/jwt/jwt.go`
- Test: `internal/auth/jwt/jwt_test.go`
- Modify: `go.mod`, `internal/auth/registry.go`

**Interfaces:**
- Consumes: Task 1.
- Produces: `const Name = "jwt"`; `func New(keys jwt.Keyfunc, issuer, audience, emailClaim string) *Authenticator`; reads `authorization: Bearer <jwt>`; keys from a JWKS that is re-fetched once on an unknown `kid`.
  `func Open(env map[string]string, tenant string, timeout time.Duration) (auth.Authenticator, error)` reads `CHAT_AGENT_AUTH_JWT_ISSUER` (required), `CHAT_AGENT_AUTH_JWT_AUDIENCE` (required), `CHAT_AGENT_AUTH_JWT_JWKS_URL` (default: `jwks_uri` of `<issuer>/.well-known/openid-configuration`), `CHAT_AGENT_AUTH_JWT_EMAIL_CLAIM` (default `email`); missing required → error.
  This one method covers OIDC providers (Google, Entra, Okta, Keycloak, Auth0) and any gateway that signs JWTs.

- [ ] **Step 1: Failing tests** with an RSA key made in the test: valid token → `Identity("ana@x.com")`; expired → `ErrUnauthenticated`; wrong `aud` → `ErrUnauthenticated`; wrong `iss` → `ErrUnauthenticated`; unknown `kid` → JWKS fetched again and accepted when the new set has it (fetch count 2); no `authorization` header → `ErrUnauthenticated`; token without the email claim → `ErrUnauthenticated`; `Open` without issuer → error; discovery used when no JWKS URL (`httptest` server returns `{"jwks_uri": ...}`).
- [ ] **Step 2:** run → FAIL.
- [ ] **Step 3:** Implement with `jwt.Parse(token, keys, jwt.WithValidMethods([]string{"RS256","ES256"}), jwt.WithAudience(...), jwt.WithIssuer(...))`; register `Name` in `auth.Authenticators`.
- [ ] **Step 4:** run → PASS.
- [ ] **Step 5:** Commit `feat: JWT/OIDC login for the web channel`.

### Task 3: API key, trusted header and local password authenticators

**Files:**
- Create: `internal/auth/apikey/`, `internal/auth/header/`, `internal/auth/password/`
- Test: `_test.go` next to each
- Modify: `internal/auth/registry.go`

**Interfaces:**
- `auth_api_key`: `Name = "api-key"`. Reads `CHAT_AGENT_AUTH_API_KEYS_FILE`: JSON `{"<system>": {"sha256": "<hex of key>"}}`. Request sends `x-api-key: <key>` and `x-chat-user: <email>` (the person the system acts for). Unknown key → `ErrUnauthenticated`; missing `x-chat-user` → error `x-chat-user is required with an API key`. Compare with `subtle.ConstantTimeCompare`.
- `auth_header`: `Name = "header"`. `CHAT_AGENT_AUTH_HEADER_NAME` (default `x-forwarded-email`) and `CHAT_AGENT_AUTH_HEADER_SECRET` (required; the proxy sends it in `x-proxy-secret`). Missing secret at start → error from `Open`. Wrong/missing secret → `ErrUnauthenticated`.
- `auth_password`: `Name = "password"`. `CHAT_AGENT_AUTH_USERS_FILE`: JSON `{"<email>": "scrypt$<salt hex>$<hash hex>"}`; request sends `authorization: Basic <b64 email:password>`. Plus `func Hash(password string) (string, error)` and a `chat-agent password` subcommand (prints the hash of a password read from stdin).

- [ ] **Step 1: Failing tests**: each method's accept case, wrong secret/key/password, missing header, missing config → error, `Hash` round-trip, password compare uses the stored salt.
- [ ] **Step 2:** run → FAIL.
- [ ] **Step 3:** Implement; register the three names.
- [ ] **Step 4:** run → PASS.
- [ ] **Step 5:** Commit `feat: API key, proxy header and password logins`.

### Task 4: Browser session (cookie) and interactive login routes

**Files:**
- Create: `internal/auth/session/session.go`, `internal/web/login.go`
- Test: `internal/auth/session/session_test.go`, `internal/web/login_test.go`

**Interfaces:**
- `session`: `type Cookie struct` implementing `auth.Authenticator`; `func New(key []byte, maxAge time.Duration, now func() time.Time) *Cookie` (max age 12 h); `func (c *Cookie) Issue(id auth.Identity) string` (value `b64(email|expiry)|hmac-sha256`); `Authenticate` reads cookie `chat_agent_session` from the `cookie` header. Key from `CHAT_AGENT_SESSION_KEY` (required when `CHAT_AGENT_CHANNEL=web`).
- `login.go`: `func LoginRoutes(mux *http.ServeMux, cookie *session.Cookie, oidc *OIDCLogin, password auth.Authenticator, saml *saml.Login)` (nil = method off):
  - `GET /auth/oidc` → redirect to the issuer's authorization endpoint (code + PKCE, `state` in a short-lived signed cookie); `GET /auth/oidc/callback` → exchanges the code, checks the ID token with the Task 2 JWT authenticator, sets the session cookie, redirects to `/`. `OIDCLogin` reads `CHAT_AGENT_AUTH_OIDC_CLIENT_ID` / `_CLIENT_SECRET` plus the Task 2 issuer.
  - `POST /auth/password` (form `email`, `password`) → session cookie or 401.
  - `POST /auth/logout` → clears the cookie.
  - `GET /auth/methods` → `{"methods": ["oidc", "password", "saml"]}` (only the enabled interactive ones; the page draws its buttons from it).
- Cookie flags: `HttpOnly`, `Secure` (unless local mode), `SameSite=Lax`, `Path=/`.

- [ ] **Step 1: Failing tests**: issued cookie authenticates; tampered or expired cookie → `ErrUnauthenticated`; OIDC callback with wrong `state` → 400; OIDC full round-trip with a fake token endpoint; password login sets cookie; logout clears it; `/auth/methods` lists only enabled ones.
- [ ] **Step 2:** run → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** run → PASS.
- [ ] **Step 5:** Commit `feat: browser session and interactive logins`.

### Task 5: SAML 2.0 login

**Files:**
- Create: `internal/auth/saml/saml.go`
- Test: `internal/auth/saml/saml_test.go`
- Modify: `go.mod`, `internal/web/login.go` (`GET /auth/saml`, `POST /auth/saml/acs`, `GET /auth/saml/metadata`)

**Interfaces:**
- `type Login struct` wrapping `samlsp`; `func Open(env map[string]string, publicURL string) (*Login, error)`; `func (l *Login) RedirectURL(relay string) (string, error)`; `func (l *Login) Identity(r SAMLResponse) (auth.Identity, error)` (wraps `ErrUnauthenticated` on an invalid/unsigned response). Settings from `CHAT_AGENT_AUTH_SAML_IDP_METADATA_URL` (required), `CHAT_AGENT_AUTH_SAML_SP_ENTITY_ID` (default `<public url>/auth/saml/metadata`), email from NameID or attribute `CHAT_AGENT_AUTH_SAML_EMAIL_ATTRIBUTE`.

- [ ] **Step 1: Failing tests** with an IdP made in the test (`crewjam/saml` `IdentityProvider` + `httptest`): valid response → session cookie; errors from the library → 401; metadata route returns XML.
- [ ] **Step 2:** run → FAIL. **Step 3:** implement. **Step 4:** run → PASS .
- [ ] **Step 5:** Commit `feat: SAML login`.

### Task 6: `ChatAPI` service and `WebMessages` store

**Files:**
- Create: `internal/web/chatapi.go`, `internal/web/gcsmessages.go`
- Modify: `internal/web/memory.go` (`MemoryWebMessages`, `MemoryUploads`)
- Test: `internal/web/chatapi_test.go`, `internal/web/gcsmessages_test.go`

**Interfaces:**
- Consumes: the Go bot service's receive (request → reply with optional followup), `Replier`, `Media` (#8).
- Produces (plain structs, no `net/http` types):
  - `Message{ID, Conversation string; Author string /* "user"|"agent" */; Text string; Images []string; Files, Buttons []Link; Created time.Time; Pending bool}`, `Link{Label, URL string}`.
  - `Conversation{ID, Title string; Updated time.Time}`.
  - `type Messages interface { Conversations(ctx, user) ([]Conversation, error) /* newest first */; Create(ctx, user, title) (Conversation, error); Owner(ctx, conversation) (string, error); List(ctx, conversation) ([]Message, error); Add(ctx, Message) error; Replace(ctx, Message) error; Delete(ctx, user, conversation) error }`. Adapters: memory and GCS (`<tenant>/web/<sha256(user)>/<conversation>.json` + an index file per user), same bucket as history.
  - `type Uploads interface { Put(ctx, user, name, contentType string, content []byte) (string, error) }`, also implementing the core's `Media`.
  - `type Hub struct`: `Subscribe(user string) (<-chan Event, func())` (second value unsubscribes), `Publish(user string, e Event)` (never blocks: a full subscriber channel drops it and the client reloads); `Event{Kind string /* "message"|"conversation" */; Message *Message; Conversation *Conversation}`.
  - `type Replier struct` implementing the core's `Replier`: `post` adds an agent `WebMessage` (`pending=True`) and publishes; `update` replaces it (`pending=False`, images/files/buttons) and publishes. `space` = `web/<conversation>`; the message name is `web/<conversation>/<id>`.
  - `type ChatAPI struct`: `List(ctx, user)`, `Create(ctx, user, title)`, `History(ctx, user, conversation)`, `Delete(ctx, user, conversation)`, `Send(ctx, user, conversation, text string, uploads []string) (Message, error)`, `Events(user) (<-chan Event, func())`. `Send` stores the user's message, hands the core a request with space `web/<c>`, thread `<c>`, `direct=true`, the user, the attachments, and the slash command parsed from text starting with `/` (as the Google Chat door does), then: no followup → agent message with the reply text and buttons; followup → `WebReplier.post(...)` and the followup run in its own goroutine, bound to the server's context so shutdown waits for it.
  - Every call on a conversation whose owner is not `user` returns `ErrNotFound`.
- Title of a new conversation: first 60 characters of its first message (Claude's call).

- [ ] **Step 1: Failing tests** (fake bot service returning fixed replies): send without followup stores user + agent messages; send with followup posts `...` then the update replaces it, and both events reach a subscriber; another user's conversation → `ErrNotFound` on history/send/delete; `/token claude x` reaches the service with command `token`; two subscribers of the same user both get the event; uploads reach the service as attachments with that resource id; GCS store round-trip against the fake storage #8 uses for conversations.
- [ ] **Step 2:** run → FAIL. **Step 3:** implement. **Step 4:** run → PASS.
- [ ] **Step 5:** Commit `feat: ChatApi service for the web channel`.

### Task 7: REST and WebSocket doors

**Files:**
- Create: `internal/web/http.go`
- Test: `internal/web/http_test.go`

**Interfaces:**
- Consumes: `ChatAPI`, `auth.Authenticator` (chain of the enabled methods + `session.Cookie`).
- Produces `func Routes(mux *http.ServeMux, api *ChatAPI, a auth.Authenticator, uploads Uploads, maxUpload int64)` (`maxUpload` 20 MiB):
  - `GET /api/conversations` → `[]Conversation`
  - `POST /api/conversations` `{title?}` → `Conversation`
  - `GET /api/conversations/{id}/messages` → `[]Message`
  - `DELETE /api/conversations/{id}` → 204
  - `POST /api/conversations/{id}/messages` `{text, attachments: [upload ids]}` → `Message`
  - `POST /api/uploads` (multipart, one file) → `{id, name, content_type}`; over `max_upload` → 413
  - `GET /api/me` → `{user}`
  - `WS /api/events`: login checked from the handshake headers (cookie or `authorization`); refused → close 4401. Server → client: `{"type": "message"|"conversation", ...}`. Client → server: `{"type": "send", "conversation", "text", "attachments"}` (same as the POST).
  - `ErrUnauthenticated` → 401, `ErrNotFound` → 404. Headers handed to the authenticator with lower-case keys.

- [ ] **Step 1: Failing tests** with `httptest.Server` and a `coder/websocket` client: each route's happy path; 401 without login; 404 on another user's conversation; WS refused → 4401; WS send → receives the `...` event then the answer event; upload over the limit → 413.
- [ ] **Step 2:** run → FAIL. **Step 3:** implement. **Step 4:** run → PASS.
- [ ] **Step 5:** Commit `feat: REST and WebSocket API of the web channel`.

### Task 8: The chat page

**Files:**
- Create: `internal/web/static/index.html`, `app.js`, `style.css`
- Modify: `internal/web/http.go` (`GET /` serves `index.html` when the channel is `web`; `/static/web/*`)
- Test: `internal/web/http_test.go` (page served, has no external script hosts, has `Content-Security-Policy: default-src 'self'`)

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
- Modify: `the Go config of #8` (channel, auth methods from comma-separated `CHAT_AGENT_AUTH`, session key), `the Go main of #8`, `docs/configuration.md`, `docs/architecture.md`, `docs/usage.md`, `README.md`
- Test: `its config tests`, `its wiring tests`

**Interfaces:**
- `CHAT_AGENT_CHANNEL=web`: no Chat API session, no `POST /`; replier = `web.Replier`, media = `Uploads`, messages = GCS store with a history bucket, memory otherwise (local mode); webhook `send` to an email posts into that person's newest web conversation (creating one titled "Messages"). Routes: Task 4 + Task 7 + Task 8 + `/healthz`.
- `CHAT_AGENT_AUTH` names unknown to `auth.Authenticators` (or `oidc`/`saml` interactive names) → config error listing the known ones. Web channel without `CHAT_AGENT_AUTH` → config error (outside local mode, where `password` with a users file or a fixed local user `local@localhost` is used).
- Docs: env table rows for every new variable; architecture gets the web door and the gRPC note (one more door over `ChatAPI`).

- [ ] **Step 1: Failing tests**: settings parse; unknown method → config error; the app with the web channel serves `/api/me` and not `POST /`; google-chat default unchanged (existing tests pass untouched).
- [ ] **Step 2:** run → FAIL. **Step 3:** implement and write the docs. **Step 4:** `go test -race ./...`, `go vet ./...`, `golangci-lint run` → all clean.
- [ ] **Step 5:** Commit `feat: web channel wired by CHAT_AGENT_CHANNEL`.
