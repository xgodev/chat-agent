"""`Conversations` on a GCS bucket: one object per user and subject, with the transcript.

Only the bot process (the pod's account) reaches the bucket; the agent user gets the
transcript through `SdkAgent`'s handoff folder. The bucket's lifecycle deletes objects
7 days after the last save.
"""

import asyncio
import hashlib
from email.utils import parsedate_to_datetime
from typing import Any, Protocol
from urllib.parse import quote

from chat_agent.domain.ia import DEFAULT_IA
from chat_agent.domain.ports import ConversationError, Saved, Session

API = "https://storage.googleapis.com"
SESSION_HEADER = "x-goog-meta-session"
IA_HEADER = "x-goog-meta-ia"
"""The AI of the transcript; history saved before `/ia` has none and is Claude's."""
NOT_FOUND = 404
ERROR = 400


class Response(Protocol):
    status_code: int
    content: bytes

    @property
    def headers(self) -> Any: ...  # reason: requests' case-insensitive dict


class HttpSession(Protocol):
    # reason for Any: the kwargs of `requests`
    def get(self, url: str, **kwargs: Any) -> Response: ...

    def put(self, url: str, **kwargs: Any) -> Response: ...

    def delete(self, url: str, **kwargs: Any) -> Response: ...


class GcsConversations:
    """Object `<tenant>/<sha256(email)>/<subject>.jsonl` in `bucket` (XML API) holds the
    transcript.

    The email is lowercased and hashed, so object names reveal nobody and each user
    only reaches their own subjects. The session id goes in the object's metadata and
    `Last-Modified` tells when the subject was last saved.
    """

    def __init__(
        self, session: HttpSession, bucket: str, tenant: str, timeout: float
    ) -> None:
        self._session = session
        self._base = f"{API}/{bucket}/{tenant}"
        self._timeout = timeout

    async def load(self, user: str, subject: str) -> Saved | None:
        """The saved subject; `None` when the object does not exist (or expired)."""
        response = await asyncio.to_thread(
            self._session.get, self._url(user, subject), timeout=self._timeout
        )
        if response.status_code == NOT_FOUND:
            return None
        _check(response)
        session_id = response.headers.get(SESSION_HEADER)
        if not session_id:
            raise ConversationError("GCS: object without a session id")
        updated = parsedate_to_datetime(response.headers["Last-Modified"])
        ia = response.headers.get(IA_HEADER) or DEFAULT_IA
        return Saved(Session(session_id, response.content, ia), updated)

    async def save(self, user: str, subject: str, session: Session) -> None:
        """Write the transcript of `session` over the subject's object."""
        if session.transcript is None:
            raise ConversationError("session without a transcript")
        response = await asyncio.to_thread(
            self._session.put,
            self._url(user, subject),
            data=session.transcript,
            headers={
                "Content-Type": "application/x-ndjson",
                SESSION_HEADER: session.id,
                IA_HEADER: session.ia,
            },
            timeout=self._timeout,
        )
        _check(response)

    async def drop(self, user: str, subject: str) -> None:
        """Delete the subject's object; one already gone is fine."""
        response = await asyncio.to_thread(
            self._session.delete, self._url(user, subject), timeout=self._timeout
        )
        if response.status_code != NOT_FOUND:
            _check(response)

    def _url(self, user: str, subject: str) -> str:
        digest = hashlib.sha256(user.lower().encode()).hexdigest()
        return f"{self._base}/{digest}/{quote(subject)}.jsonl"


def _check(response: Response) -> None:
    if response.status_code >= ERROR:
        raise ConversationError(f"GCS: HTTP {response.status_code}")
