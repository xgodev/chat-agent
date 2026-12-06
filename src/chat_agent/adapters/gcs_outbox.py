"""`Outbox` on a GCS bucket: one JSON list per chat space, read and deleted by the next
question there. The bucket's lifecycle deletes what no question took in 7 days."""

import asyncio
import json
from urllib.parse import quote

from chat_agent.adapters.gcs_conversations import (
    API,
    ERROR,
    NOT_FOUND,
    HttpSession,
    Response,
)
from chat_agent.domain.ports import ConversationError

PREFIX = "outbox"


class GcsOutbox:
    """Object `<tenant>/outbox/<space>.json` in `bucket` (XML API) holds the texts, oldest
    first."""

    def __init__(
        self, session: HttpSession, bucket: str, tenant: str, timeout: float
    ) -> None:
        self._session = session
        self._base = f"{API}/{bucket}/{tenant}/{PREFIX}"
        self._timeout = timeout

    async def add(self, space: str, text: str) -> None:
        """Append `text` to what `space` already has."""
        sent = await self._read(space)
        response = await asyncio.to_thread(
            self._session.put,
            self._url(space),
            data=json.dumps([*sent, text]).encode(),
            headers={"Content-Type": "application/json"},
            timeout=self._timeout,
        )
        _check(response)

    async def take(self, space: str) -> list[str]:
        """What `space` has, deleting it; nothing kept means no delete."""
        sent = await self._read(space)
        if sent:
            response = await asyncio.to_thread(
                self._session.delete, self._url(space), timeout=self._timeout
            )
            if response.status_code != NOT_FOUND:
                _check(response)
        return sent

    async def _read(self, space: str) -> list[str]:
        response = await asyncio.to_thread(
            self._session.get, self._url(space), timeout=self._timeout
        )
        if response.status_code == NOT_FOUND:
            return []
        _check(response)
        return [str(text) for text in json.loads(response.content)]

    def _url(self, space: str) -> str:
        return f"{self._base}/{quote(space)}.json"


def _check(response: Response) -> None:
    if response.status_code >= ERROR:
        raise ConversationError(f"GCS: HTTP {response.status_code}")
