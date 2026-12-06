# Web channel and chat front — design

Status: approved by João (2026-12-06): REST + WebSocket now, no gRPC for now, authentication in any form.

## Intent

Today chat-agent is reached only through Google Chat. A company without Google Chat (the second
customer in the main design) needs its own way in. The chat becomes an API of chat-agent, and the
web front is just one client of that API: any other system of the company can use the same API.

## Goals

- A chat API served by chat-agent:
  - **REST**: send a message, list the person's conversations, open one, start a new one,
    `/token` and the other commands, download output files.
  - **WebSocket**: the answer arrives while it is written (streamed), plus the agent's progress,
    instead of a `...` placeholder edited at the end. First step: each message change (`...`,
    then the answer) is pushed; token-by-token streaming from the AI is its own next plan.
- A web chat page served by chat-agent itself (no separate server): conversation list, messages
  with markdown, images and files, attachments, the `/token` guide and the AI login buttons.
- **Authentication in any form**, chosen per tenant in its config, behind one interface
  (`Authenticator`: request → user id + email, or refused). Adapters:
  - OIDC (Google, Microsoft Entra, Okta, Keycloak, Auth0, any issuer with discovery);
  - SAML 2.0;
  - signed JWT checked against a JWKS URL (the company's own gateway issues it);
  - trusted header from a proxy in front (IAP, oauth2-proxy, Cloudflare Access), with the
    proxy's signature checked when it has one;
  - API key per system (system-to-system use of the API, acting for a named user);
  - local users with password (self-hosted without any identity provider).
  A new form is a new adapter plus one line in the registry, never a change in the core. A tenant
  may enable more than one (e.g. OIDC for people and API keys for systems).
- **Ready for gRPC one day** (João, 2026-12-06: "prepara para um dia ter"): every operation lives
  in one transport-neutral service (`ChatApi`) with plain request/response types; REST and
  WebSocket are thin doors that only map HTTP to those calls, and so will be a gRPC door. Every
  call is unary (request → response) or a server stream of events (the answer), both shapes gRPC
  has. Authentication sits before the doors (`Authenticator` reads a credential, never an HTTP
  object), so the same login works for a gRPC call's metadata.
- The core keeps not knowing the channel: the web channel produces the same normalized event
  (tenant, user id, conversation id, text, attachments) and implements the same replier port.

## Non-goals (now)

- gRPC. Browsers cannot call it without a proxy; it comes later as one more door over the same
  core when a company system needs it.
- An admin panel (tenants stay configured by file/env).
- Telegram and WhatsApp (separate channels).

## Anti-goals

- One person or tenant ever seeing another's conversations, files or tokens.
- A login form that keeps a company password when the company has its own identity provider.
- Anything in the page or the API naming a customer.

## Approaches considered

1. **REST + WebSocket in chat-agent, page served by it (picked).** One deployment, the browser
   talks to it directly, streaming comes for free on the socket.
2. REST only with polling. Simpler, but no streaming and a poll per open chat.
3. gRPC (+ grpc-web proxy). Typed contract, but needs a proxy for the browser; left for later.

## Calls made by Claude (João to check)

- The user id is the email from the login, as in Google Chat, so tokens and history are the same
  key in every channel.
- Conversations in the web channel are like private chat subjects: one per conversation the
  person opens, kept until deleted (no 30-minute close).
- The page is plain HTML/JS/CSS shipped in the image (no build step), in English; the agent
  answers in the language the user writes in.
- Same session cookie for the page and the WebSocket after login; API clients send a bearer token
  or API key.

## Left to the builder

- Exact routes and message shapes of the REST and WebSocket API (documented in `docs/`).
- How streaming is taken from the Claude Agent SDK and the Gemini CLI.
- Page layout and styling.
