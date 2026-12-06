"""AI logins without a terminal: the user opens a link, logs in and pastes the code.

Same flows the CLIs run when they have no browser to call back to (seen on
2026-11-29):

- Claude (`claude setup-token`, CLI of the Agent SDK): authorize on claude.com with
  `code=true` and the redirect `platform.claude.com/oauth/code/callback`, which shows
  `<code>#<state>`; the token endpoint gets JSON and, with `expires_in` of a year,
  answers the long-lived token (`sk-ant-oat...`, scope `user:inference`).
- Gemini (Gemini CLI 0.71.1, `NO_BROWSER`): Google authorize with the CLI's client,
  `access_type=offline` and the redirect `codeassist.google.com/authcode`, which shows
  the code; the token answer becomes the `oauth_creds.json` the CLI would write.

Both use PKCE, verifier and state of 32 random bytes as the Claude CLI makes them
(with a 16-byte state claude.com answered "Invalid request format", 2026-11-30). The verifier and the state of the user's last link are kept in the
credential store (kind `login-<ia>`) until the code comes back, so any replica takes it.
"""

import asyncio
import base64
import hashlib
import json
import secrets
import time
from collections.abc import Callable
from typing import Any, Protocol
from urllib.parse import urlencode

from chat_agent.domain.ports import CredentialError, Credentials, LoginError

LINK_SECONDS = 3600
REUSE_MARGIN = 600
"""A saved link is handed again while it has this many seconds left, so a second
welcome does not break the link the user may have already opened."""
ERROR = 400
SERVER_ERROR = 500

CLAUDE_AUTHORIZE = "https://claude.com/cai/oauth/authorize"
CLAUDE_TOKEN = "https://platform.claude.com/v1/oauth/token"
CLAUDE_REDIRECT = "https://platform.claude.com/oauth/code/callback"
CLAUDE_CLIENT = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
CLAUDE_SCOPE = "user:inference"
CLAUDE_EXPIRES = 31536000
"""One year, what `claude setup-token` asks for."""

GOOGLE_AUTHORIZE = "https://accounts.google.com/o/oauth2/v2/auth"
GOOGLE_TOKEN = "https://oauth2.googleapis.com/token"
GEMINI_REDIRECT = "https://codeassist.google.com/authcode"
GEMINI_CLIENT = (
    "681255809395-oo8ft2oprdrnp9e3aqf6av3hmdib135j.apps.googleusercontent.com"
)
GEMINI_SECRET = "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"  # reason: public secret of an installed app, shipped inside the Gemini CLI
GEMINI_SCOPES = (
    "https://www.googleapis.com/auth/cloud-platform",
    "https://www.googleapis.com/auth/userinfo.email",
    "https://www.googleapis.com/auth/userinfo.profile",
)
GEMINI_SCOPE = " ".join(GEMINI_SCOPES)


class Response(Protocol):
    status_code: int

    def json(self) -> Any: ...  # reason: JSON body of any shape


class Session(Protocol):
    def post(self, url: str, **kwargs: Any) -> Response: ...  # reason: requests kwargs


class _Login:
    """The pending link of each user and the code exchange; subclasses set the IA."""

    name = ""

    def __init__(
        self,
        session: Session,
        store: Credentials,
        timeout: float,
        clock: Callable[[], float] = time.time,
    ) -> None:
        self._session = session
        self._store = store
        self._timeout = timeout
        self._clock = clock

    async def link(self, user: str) -> str:
        """Login link of `user`: the pending one while it lasts, else a new one."""
        pending = await self._pending(user)
        if pending is None or pending["e"] - REUSE_MARGIN < self._clock():
            pending = {
                "v": _b64(secrets.token_bytes(32)),
                "s": _b64(secrets.token_bytes(32)),
                "e": int(self._clock()) + LINK_SECONDS,
            }
            await self._store.save(user, self._kind, json.dumps(pending))
        challenge = _b64(hashlib.sha256(pending["v"].encode()).digest())
        return self._authorize(challenge, pending["s"])

    async def exchange(self, user: str, code: str) -> str:
        """The credential to save for `user` from the pasted `code`.

        Raise `LoginError` (said to the user) when there is no live link or the
        provider refuses the code; `CredentialError` when the provider or the store
        fails.
        """
        pending = await self._pending(user)
        if pending is None or pending["e"] < self._clock():
            raise LoginError("o link expirou")
        return await self._trade(code.strip(), pending["v"], pending["s"])

    @property
    def _kind(self) -> str:
        return f"login-{self.name}"

    async def _pending(self, user: str) -> dict[str, Any] | None:
        raw = await self._store.get(user, self._kind)
        if raw is None:
            return None
        try:
            data: dict[str, Any] = json.loads(raw)
        except ValueError:
            return None
        return data

    def _authorize(self, challenge: str, state: str) -> str:
        raise NotImplementedError

    async def _trade(self, code: str, verifier: str, state: str) -> str:
        raise NotImplementedError

    async def _post(
        self, url: str, **kwargs: Any
    ) -> dict[str, Any]:  # reason: requests kwargs
        response = await asyncio.to_thread(
            self._session.post, url, timeout=self._timeout, **kwargs
        )
        if response.status_code >= SERVER_ERROR:
            raise CredentialError(f"login {self.name}: HTTP {response.status_code}")
        if response.status_code >= ERROR:
            raise LoginError("the code was not accepted (already used or incomplete)")
        body: dict[str, Any] = response.json()
        return body


class ClaudeLogin(_Login):
    """Login of the Claude subscription; saves the long-lived OAuth token."""

    name = "claude"

    def _authorize(self, challenge: str, state: str) -> str:
        query = urlencode(
            {
                "code": "true",
                "client_id": CLAUDE_CLIENT,
                "response_type": "code",
                "redirect_uri": CLAUDE_REDIRECT,
                "scope": CLAUDE_SCOPE,
                "code_challenge": challenge,
                "code_challenge_method": "S256",
                "state": state,
            }
        )
        return f"{CLAUDE_AUTHORIZE}?{query}"

    async def _trade(self, code: str, verifier: str, state: str) -> str:
        """The page shows `<code>#<state>`: the state must be the one of the link."""
        value, _, pasted_state = code.partition("#")
        if not value or pasted_state != state:
            raise LoginError("this code is not from your latest link")
        body = await self._post(
            CLAUDE_TOKEN,
            json={
                "grant_type": "authorization_code",
                "code": value,
                "redirect_uri": CLAUDE_REDIRECT,
                "client_id": CLAUDE_CLIENT,
                "code_verifier": verifier,
                "state": state,
                "expires_in": CLAUDE_EXPIRES,
            },
        )
        token: str = body["access_token"]
        return token


class GeminiLogin(_Login):
    """Login of the company Google account; saves the Gemini CLI's
    `oauth_creds.json`."""

    name = "gemini"

    def _authorize(self, challenge: str, state: str) -> str:
        query = urlencode(
            {
                "client_id": GEMINI_CLIENT,
                "redirect_uri": GEMINI_REDIRECT,
                "response_type": "code",
                "access_type": "offline",
                "prompt": "consent",
                "scope": GEMINI_SCOPE,
                "code_challenge": challenge,
                "code_challenge_method": "S256",
                "state": state,
            }
        )
        return f"{GOOGLE_AUTHORIZE}?{query}"

    async def _trade(self, code: str, verifier: str, state: str) -> str:
        del state  # the page shows only the code
        body = await self._post(
            GOOGLE_TOKEN,
            data={
                "grant_type": "authorization_code",
                "code": code,
                "redirect_uri": GEMINI_REDIRECT,
                "client_id": GEMINI_CLIENT,
                "client_secret": GEMINI_SECRET,
                "code_verifier": verifier,
            },
        )
        if not body.get("refresh_token"):
            raise LoginError("Google did not return the whole login")
        creds = {
            "access_token": body["access_token"],
            "refresh_token": body["refresh_token"],
            "scope": body.get("scope", GEMINI_SCOPE),
            "token_type": body.get("token_type", "Bearer"),
            "expiry_date": int(
                (self._clock() + int(body.get("expires_in", 3600))) * 1000
            ),
        }
        if body.get("id_token"):
            creds["id_token"] = body["id_token"]
        return json.dumps(creds)


def _b64(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode()
