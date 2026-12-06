"""Pasted logins the bot renews itself: the tenant's tokens with `refresh`.

A refresh token may be single use (renewing hands a new one and the old one is refused
from then on), and the pasted login may be the person's own browser session, which
renews it too. So the login is renewed once right when it is saved (the bot then keeps a
refresh token nobody else has), the new refresh token is stored after every renewal,
and only one renewal per user and kind runs at a time.
"""

import asyncio
import json
import logging
import time
from collections import defaultdict
from collections.abc import Callable, Mapping
from typing import Any, Protocol

from chat_agent.domain.credential import TokenRefresh
from chat_agent.domain.ports import Credentials

REFUSAL_BODY_CHARS = 200
"""How much of a refused answer goes to the log."""
ERROR = 400
SERVER_ERROR = 500

logger = logging.getLogger(__name__)


class Response(Protocol):
    status_code: int
    text: str

    def json(self) -> Any: ...  # reason: JSON body of any shape


class Session(Protocol):
    def post(self, url: str, **kwargs: Any) -> Response: ...  # reason: requests kwargs


class Unanswered(Exception):
    """The renewal endpoint failed or gave no usable answer: the token may still be
    valid."""


class RefreshCredentials:
    """`Credentials` that keep the login of each `refresh` kind and hand only its
    access token, renewed `margin` seconds before it expires.

    A refused renewal of an expired login means no token (the agent then shows how to
    paste one again); while the endpoint does not answer, the saved token is kept, as
    it may still be valid.
    """

    def __init__(
        self,
        inner: Credentials,
        session: Session,
        kinds: Mapping[str, TokenRefresh],
        timeout: float,
        clock: Callable[[], float] = time.time,
    ) -> None:
        self._inner = inner
        self._session = session
        self._kinds = dict(kinds)
        self._timeout = timeout
        self._clock = clock
        self._locks: defaultdict[tuple[str, str], asyncio.Lock] = defaultdict(
            asyncio.Lock
        )

    async def get(self, user: str, kind: str) -> str | None:
        """The access token of a `refresh` kind; any other kind straight from the
        store."""
        if kind not in self._kinds:
            return await self._inner.get(user, kind)
        async with self._locks[(user, kind)]:
            return await self._current(user, kind)

    async def save(self, user: str, kind: str, token: str) -> None:
        """Store the login pasted for a `refresh` kind, renewed once; any other kind
        as is."""
        if kind not in self._kinds:
            await self._inner.save(user, kind, token)
            return
        refresh = self._kinds[kind]
        login = refresh.parse(token) or {"access_token": token.strip()}
        async with self._locks[(user, kind)]:
            if refresh.on_save and login.get("refresh_token"):
                login = {**login, **(await self._renewed_or_none(kind, login) or {})}
            await self._inner.save(user, kind, self._stored(login))

    async def _current(self, user: str, kind: str) -> str | None:
        raw = await self._inner.get(user, kind)
        if raw is None:
            return None
        saved = _login(raw)
        if saved is None:
            return raw
        token: str = saved["access_token"]
        expires_at = saved.get("expires_at")
        if not saved.get("refresh_token") or expires_at is None:
            return token
        if expires_at - self._kinds[kind].margin > self._clock():
            return token
        return await self._renewed_token(user, kind, saved)

    async def _renewed_token(
        self, user: str, kind: str, saved: dict[str, Any]
    ) -> str | None:
        """The access token of `saved` renewed and stored; the saved one while the
        endpoint fails or the token has not expired; None once it is refused and
        expired."""
        token: str = saved["access_token"]
        try:
            login = await self._renew(kind, saved["refresh_token"])
        except Unanswered:
            return token
        if login is None:
            return token if saved["expires_at"] > self._clock() else None
        await self._inner.save(user, kind, self._stored({**saved, **login}))
        renewed: str = login["access_token"]
        return renewed

    async def _renewed_or_none(
        self, kind: str, login: dict[str, Any]
    ) -> dict[str, Any] | None:
        """The pasted login renewed; None when it cannot be (kept as pasted)."""
        try:
            return await self._renew(kind, login["refresh_token"])
        except Unanswered:
            return None

    def _stored(self, login: dict[str, Any]) -> str:
        """`login` as stored: with when it expires, from `expires_in`."""
        data = {key: value for key, value in login.items() if key != "expires_at"}
        if "expires_in" in data:
            data["expires_at"] = int(self._clock()) + int(data["expires_in"])
        return json.dumps(data)

    async def _renew(self, kind: str, refresh_token: str) -> dict[str, Any] | None:
        """The renewed login; None when refused; raise `Unanswered` when the endpoint
        failed. Never logs a token."""
        refresh = self._kinds[kind]
        try:
            response = await asyncio.to_thread(
                self._session.post,
                refresh.url,
                **refresh.request(refresh_token),
                timeout=self._timeout,
            )
        except OSError as error:
            logger.warning("%s refresh failed: %s", kind, type(error).__name__)
            raise Unanswered from error
        if response.status_code >= SERVER_ERROR:
            logger.warning("%s refresh: HTTP %s", kind, response.status_code)
            raise Unanswered
        if response.status_code >= ERROR:
            logger.warning(
                "%s refresh: refused HTTP %s: %s",
                kind,
                response.status_code,
                response.text[:REFUSAL_BODY_CHARS],
            )
            return None
        try:
            login = refresh.renewed(response.json())
        except ValueError:
            login = None
        if login is None:
            logger.warning("%s refresh: answer without a login", kind)
            raise Unanswered
        return login


def _login(raw: str) -> dict[str, Any] | None:
    """The login stored in `raw`; None for a value stored before (kept as is)."""
    try:
        saved: Any = json.loads(raw)  # reason: any JSON
    except ValueError:
        return None
    if not isinstance(saved, dict) or "access_token" not in saved:
        return None
    return saved
