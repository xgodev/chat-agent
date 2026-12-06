"""Per-user OAuth 2.1 login to the remote MCP servers the tenant declares (`oauth`).

Each server must allow dynamic client registration with no secret
(`token_endpoint_auth_method: none`), PKCE S256 and the `authorization_code` and
`refresh_token` grants. The login goes through the bot's own callback
(`CALLBACK_PATH`), so the person never pastes anything.
"""

import asyncio
import base64
import hashlib
import hmac
import json
import secrets
import time
from collections.abc import Callable, Mapping
from typing import Any, Protocol
from urllib.parse import urlencode

from chat_agent.domain.credential import CredentialKind, OAuthServer
from chat_agent.domain.ports import CredentialError, Credentials

CALLBACK_PATH = "/oauth/callback"
LINK_SECONDS = 3600
REFRESH_MARGIN = 300
"""Refresh this many seconds before the access token expires."""
DEFAULT_EXPIRY = 3600
"""Seconds an access token lasts when the token endpoint does not say."""
BOT_USER = "chat-agent-bot"
STATE_KEY_KIND = "oauth-state-key"
CLIENT_NAME = "chat-agent"
ERROR = 400
SERVER_ERROR = 500


class InvalidState(Exception):
    """The callback does not come from a link this bot made, or the link expired."""


class Response(Protocol):
    status_code: int

    def json(self) -> Any: ...  # reason: JSON body of any shape


class Session(Protocol):
    def post(self, url: str, **kwargs: Any) -> Response: ...  # reason: requests kwargs


class McpOAuth:
    """Links, callback and token refresh of every `oauth` kind, without pod state.

    The `state` of a link is the user, the kind, a nonce and an expiry, signed with a
    key kept in `store` (made on first use), so any replica can take the callback. The
    PKCE verifier is derived from the key and the nonce, so it never shows in a URL.
    The client id of each server comes from a registration made once per process; it
    goes with the tokens, since a refresh must use the client that got them.
    """

    def __init__(
        self,
        session: Session,
        store: Credentials,
        servers: Mapping[str, OAuthServer],
        callback_url: str,
        timeout: float,
        clock: Callable[[], float] = time.time,
    ) -> None:
        self._session = session
        self._store = store
        self._servers = dict(servers)
        self._callback = callback_url
        self._timeout = timeout
        self._clock = clock
        self._clients: dict[str, str] = {}
        self._key: bytes | None = None

    def kinds(self) -> frozenset[str]:
        """The credential kinds granted through this login."""
        return frozenset(self._servers)

    async def link(self, user: str, kind: str) -> str:
        """Authorization link of `kind` that only `user` completes, valid for
        `LINK_SECONDS`."""
        server = self._servers[kind]
        key = await self._state_key()
        nonce = secrets.token_urlsafe(16)
        payload = _b64(
            json.dumps(
                {
                    "u": user,
                    "k": kind,
                    "n": nonce,
                    "e": int(self._clock()) + LINK_SECONDS,
                }
            ).encode()
        )
        state = f"{payload}.{_sign(key, payload)}"
        challenge = _b64(hashlib.sha256(_verifier(key, nonce).encode()).digest())
        query = {
            **server.params,
            "response_type": "code",
            "client_id": await self._registered(kind),
            "redirect_uri": self._callback,
            "state": state,
            "code_challenge": challenge,
            "code_challenge_method": "S256",
        }
        query.update(_optional(server))
        return f"{server.authorize}?{urlencode(query)}"

    async def complete(self, code: str, state: str) -> tuple[str, str]:
        """Trade the callback's code for tokens and save them; return `(user, kind)`.

        Raise `InvalidState` for a forged or expired state, `CredentialError` when the
        token endpoint or the store fails.
        """
        key = await self._state_key()
        user, kind, nonce = self._check_state(key, state)
        server = self._servers[kind]
        client_id = await self._registered(kind)
        data = await self._token(
            kind,
            {
                "grant_type": "authorization_code",
                "code": code,
                "redirect_uri": self._callback,
                "client_id": client_id,
                "code_verifier": _verifier(key, nonce),
                **_resource(server),
            },
        )
        if data is None:
            raise CredentialError(f"{kind} refused the authorization")
        await self._save(user, kind, client_id, data, None)
        return user, kind

    async def access_token(self, user: str, kind: str) -> str | None:
        """A valid access token of `user` for `kind`, refreshed when about to expire.

        `None` when the user never authorized or the refresh is refused (expired or
        revoked): the user must authorize again.
        """
        raw = await self._store.get(user, kind)
        if raw is None:
            return None
        saved = json.loads(raw)
        if saved["expires_at"] - REFRESH_MARGIN > self._clock():
            token: str = saved["access_token"]
            return token
        if not saved["refresh_token"]:
            return None
        data = await self._token(
            kind,
            {
                "grant_type": "refresh_token",
                "refresh_token": saved["refresh_token"],
                "client_id": saved["client_id"],
                **_resource(self._servers[kind]),
            },
        )
        if data is None:
            return None
        return await self._save(
            user, kind, saved["client_id"], data, saved["refresh_token"]
        )

    def _check_state(self, key: bytes, state: str) -> tuple[str, str, str]:
        payload, _, signature = state.partition(".")
        if not hmac.compare_digest(signature, _sign(key, payload)):
            raise InvalidState("invalid signature")
        try:
            data = json.loads(_unb64(payload))
        except ValueError as error:
            raise InvalidState("unreadable state") from error
        if data["e"] < self._clock():
            raise InvalidState("the link expired")
        if data["k"] not in self._servers:
            raise InvalidState("unknown credential")
        return data["u"], data["k"], data["n"]

    async def _save(
        self,
        user: str,
        kind: str,
        client_id: str,
        data: dict[str, Any],
        old_refresh: str | None,
    ) -> str:
        """Store the token response (a refresh may not rotate the refresh token)."""
        access: str = data["access_token"]
        saved = {
            "access_token": access,
            "refresh_token": data.get("refresh_token") or old_refresh,
            "expires_at": int(self._clock())
            + int(data.get("expires_in", DEFAULT_EXPIRY)),
            "client_id": client_id,
        }
        await self._store.save(user, kind, json.dumps(saved))
        return access

    async def _token(self, kind: str, form: dict[str, str]) -> dict[str, Any] | None:
        """Token endpoint answer; `None` when it refuses the grant (4xx)."""
        response = await asyncio.to_thread(
            self._session.post,
            self._servers[kind].token,
            data=form,
            timeout=self._timeout,
        )
        if response.status_code >= SERVER_ERROR:
            raise CredentialError(f"{kind} token endpoint: HTTP {response.status_code}")
        if response.status_code >= ERROR:
            return None
        body: dict[str, Any] = response.json()
        return body

    async def _registered(self, kind: str) -> str:
        if kind not in self._clients:
            server = self._servers[kind]
            registration: dict[str, Any] = {
                "client_name": CLIENT_NAME,
                "redirect_uris": [self._callback],
                "grant_types": ["authorization_code", "refresh_token"],
                "response_types": ["code"],
                "token_endpoint_auth_method": "none",
            }
            if server.scope:
                registration["scope"] = server.scope
            response = await asyncio.to_thread(
                self._session.post,
                server.register,
                json=registration,
                timeout=self._timeout,
            )
            if response.status_code >= ERROR:
                raise CredentialError(
                    f"{kind} client registration: HTTP {response.status_code}"
                )
            self._clients[kind] = str(response.json()["client_id"])
        return self._clients[kind]

    async def _state_key(self) -> bytes:
        """Key that signs the states, shared by the replicas through `store`.

        Made on first use; read again after saving, so two replicas racing to make it
        end up with the same latest version.
        """
        if self._key is None:
            key = await self._store.get(BOT_USER, STATE_KEY_KIND)
            if key is None:
                await self._store.save(
                    BOT_USER, STATE_KEY_KIND, secrets.token_urlsafe(32)
                )
                key = await self._store.get(BOT_USER, STATE_KEY_KIND)
            if key is None:
                raise CredentialError("the state key was not saved")
            self._key = key.encode()
        return self._key


class OAuthCredentials:
    """`Credentials` that hand a fresh access token for the `oauth` kinds.

    The store keeps the whole token response; the agent only ever gets the access
    token, refreshed here when it is about to expire.
    """

    def __init__(self, inner: Credentials, oauth: McpOAuth) -> None:
        self._inner = inner
        self._oauth = oauth

    async def get(self, user: str, kind: str) -> str | None:
        """The access token of an `oauth` kind; any other kind straight from the store."""
        if kind in self._oauth.kinds():
            return await self._oauth.access_token(user, kind)
        return await self._inner.get(user, kind)

    async def save(self, user: str, kind: str, token: str) -> None:
        """Store `token` as is."""
        await self._inner.save(user, kind, token)


def _optional(server: OAuthServer) -> dict[str, str]:
    """`scope` and `resource` of the authorize query, when the server has them."""
    query = _resource(server)
    if server.scope:
        query["scope"] = server.scope
    return query


def _resource(server: OAuthServer) -> dict[str, str]:
    return {"resource": server.resource} if server.resource else {}


def _b64(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode()


def _unb64(text: str) -> bytes:
    return base64.urlsafe_b64decode(text + "=" * (-len(text) % 4))


def _sign(key: bytes, payload: str) -> str:
    return _b64(hmac.new(key, payload.encode(), hashlib.sha256).digest())


def _verifier(key: bytes, nonce: str) -> str:
    return _b64(hmac.new(key, f"pkce:{nonce}".encode(), hashlib.sha256).digest())


def oauth_tokens(
    kinds: Mapping[str, CredentialKind], env: dict[str, str]
) -> dict[str, tuple[str, str]]:
    """`(mcp_url, access_token)` of each `oauth` kind the user has, by kind name.

    The tokens are taken out of `env`, so they reach the agent's MCP client and never
    its shell.
    """
    servers: dict[str, tuple[str, str]] = {}
    for name, kind in kinds.items():
        if kind.oauth is None:
            continue
        token = env.pop(kind.env, None)
        if token is not None:
            servers[name] = (kind.oauth.mcp_url, token)
    return servers
