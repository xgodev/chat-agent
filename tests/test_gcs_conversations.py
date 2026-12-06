import hashlib
from dataclasses import dataclass, field
from datetime import UTC, datetime
from typing import Any

import pytest

from chat_agent.adapters.gcs_conversations import GcsConversations
from chat_agent.domain.ports import ConversationError, Saved, Session
from tests.conftest import USER

BUCKET = "https://storage.googleapis.com/chat-agent-history"
TENANT = f"{BUCKET}/acme"
HASH = hashlib.sha256(USER.encode()).hexdigest()
THREAD = "spaces/AAA/threads/T1"


@dataclass
class FakeResponse:
    status_code: int
    content: bytes = b""
    headers: dict[str, str] = field(default_factory=dict)


@dataclass
class FakeSession:
    responses: list[FakeResponse]
    calls: list[tuple[str, str, dict[str, Any]]] = field(default_factory=list)

    def _call(self, method: str, url: str, kwargs: dict[str, Any]) -> FakeResponse:
        self.calls.append((method, url, kwargs))
        return self.responses.pop(0)

    def get(self, url: str, **kwargs: Any) -> FakeResponse:
        return self._call("GET", url, kwargs)

    def put(self, url: str, **kwargs: Any) -> FakeResponse:
        return self._call("PUT", url, kwargs)

    def delete(self, url: str, **kwargs: Any) -> FakeResponse:
        return self._call("DELETE", url, kwargs)


def store(session: FakeSession) -> GcsConversations:
    return GcsConversations(session, "chat-agent-history", "acme", 5.0)


async def test_load_reads_the_subject_of_the_user_with_its_session_and_time() -> None:
    session = FakeSession(
        [
            FakeResponse(
                200,
                b"conversation",
                {
                    "x-goog-meta-session": "s1",
                    "Last-Modified": "Thu, 26 Nov 2026 12:00:00 GMT",
                },
            )
        ]
    )
    saved = await store(session).load(USER.upper(), THREAD)
    assert saved == Saved(
        Session("s1", b"conversation", ia="claude"),
        datetime(2026, 11, 26, 12, 0, tzinfo=UTC),
    )
    assert session.calls == [
        ("GET", f"{TENANT}/{HASH}/{THREAD}.jsonl", {"timeout": 5.0})
    ]


async def test_load_reads_the_ia_of_the_subject() -> None:
    headers = {
        "x-goog-meta-session": "s1",
        "x-goog-meta-ia": "gemini",
        "Last-Modified": "Thu, 26 Nov 2026 12:00:00 GMT",
    }
    session = FakeSession([FakeResponse(200, b"x", headers)])
    saved = await store(session).load(USER, THREAD)
    assert saved is not None
    assert saved.session.ia == "gemini"


async def test_load_of_a_subject_never_saved_is_none() -> None:
    assert await store(FakeSession([FakeResponse(404)])).load(USER, "direct") is None


async def test_load_without_session_id_is_an_error() -> None:
    response = FakeResponse(
        200, b"x", {"Last-Modified": "Thu, 26 Nov 2026 12:00:00 GMT"}
    )
    with pytest.raises(ConversationError, match="without a session id"):
        await store(FakeSession([response])).load(USER, "direct")


async def test_save_writes_the_transcript_with_its_session_id() -> None:
    session = FakeSession([FakeResponse(200)])
    await store(session).save(
        USER, "direct", Session("s1", b"conversation", ia="gemini")
    )
    assert session.calls == [
        (
            "PUT",
            f"{TENANT}/{HASH}/direct.jsonl",
            {
                "data": b"conversation",
                "headers": {
                    "Content-Type": "application/x-ndjson",
                    "x-goog-meta-session": "s1",
                    "x-goog-meta-ia": "gemini",
                },
                "timeout": 5.0,
            },
        )
    ]


async def test_save_without_transcript_is_an_error() -> None:
    with pytest.raises(ConversationError, match="without a transcript"):
        await store(FakeSession([])).save(USER, "direct", Session("s1"))


async def test_drop_deletes_the_subject_and_ignores_one_already_gone() -> None:
    session = FakeSession([FakeResponse(204), FakeResponse(404)])
    await store(session).drop(USER, "direct")
    await store(session).drop(USER, "direct")
    assert [call[:2] for call in session.calls] == [
        ("DELETE", f"{TENANT}/{HASH}/direct.jsonl")
    ] * 2


@pytest.mark.parametrize("method", ["load", "save", "drop"])
async def test_http_errors_become_conversation_errors(method: str) -> None:
    conversations = store(FakeSession([FakeResponse(403)]))
    with pytest.raises(ConversationError, match="GCS: HTTP 403"):
        if method == "load":
            await conversations.load(USER, "direct")
        elif method == "save":
            await conversations.save(USER, "direct", Session("s1", b"x"))
        else:
            await conversations.drop(USER, "direct")
