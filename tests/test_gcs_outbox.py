import json

import pytest

from chat_agent.adapters.gcs_outbox import GcsOutbox
from chat_agent.domain.ports import ConversationError
from tests.test_gcs_conversations import BUCKET, FakeResponse, FakeSession

URL = f"{BUCKET}/acme/outbox/spaces/DM1.json"


def outbox(session: FakeSession) -> GcsOutbox:
    return GcsOutbox(session, "chat-agent-history", "acme", 5.0)


async def test_add_appends_to_what_the_space_already_has() -> None:
    session = FakeSession([FakeResponse(200, b'["um"]'), FakeResponse(200)])
    await outbox(session).add("spaces/DM1", "dois")
    assert session.calls[0][:2] == ("GET", URL)
    method, url, kwargs = session.calls[1]
    assert (method, url) == ("PUT", URL)
    assert json.loads(kwargs["data"]) == ["um", "dois"]


async def test_add_to_an_empty_space_starts_the_list() -> None:
    session = FakeSession([FakeResponse(404), FakeResponse(200)])
    await outbox(session).add("spaces/DM1", "um")
    assert json.loads(session.calls[1][2]["data"]) == ["um"]


async def test_take_reads_and_deletes() -> None:
    session = FakeSession([FakeResponse(200, b'["um"]'), FakeResponse(204)])
    assert await outbox(session).take("spaces/DM1") == ["um"]
    assert [call[:2] for call in session.calls] == [("GET", URL), ("DELETE", URL)]


async def test_take_of_an_empty_space_reads_only() -> None:
    session = FakeSession([FakeResponse(404)])
    assert await outbox(session).take("spaces/DM1") == []
    assert len(session.calls) == 1


async def test_http_errors_become_conversation_errors() -> None:
    with pytest.raises(ConversationError, match="GCS: HTTP 403"):
        await outbox(FakeSession([FakeResponse(403)])).take("spaces/DM1")
