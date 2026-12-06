import asyncio
import json
import logging
from collections.abc import Sequence
from dataclasses import dataclass, field

import pytest

from chat_agent.domain.event import ChatRequest
from chat_agent.domain.service import Reply
from chat_agent.pubsub import PubSubDoor
from tests.conftest import plain_event


@dataclass
class FakeMessage:
    data: bytes
    acks: int = 0
    nacks: int = 0

    def ack(self) -> None:
        self.acks += 1

    def nack(self) -> None:
        self.nacks += 1


def message(event: object) -> FakeMessage:
    return FakeMessage(json.dumps(event).encode())


@dataclass
class FakeReplier:
    fail: bool = False
    posts: list[tuple[str, str | None, str]] = field(default_factory=list)
    buttons: list[list[tuple[str, str]]] = field(default_factory=list)

    async def post(
        self,
        space: str,
        thread: str | None,
        text: str,
        buttons: Sequence[tuple[str, str]] = (),
    ) -> str:
        self.buttons.append(list(buttons))
        if self.fail:
            raise RuntimeError("chat fora")
        self.posts.append((space, thread, text))
        return "spaces/AAA/messages/B1"

    async def update(
        self,
        message: str,
        text: str,
        images: Sequence[str] = (),
        files: Sequence[tuple[str, str]] = (),
        buttons: Sequence[tuple[str, str]] = (),
    ) -> None:
        raise AssertionError("the door never updates")


@dataclass
class FakeService:
    followup_error: Exception | None = None
    received: list[ChatRequest] = field(default_factory=list)
    done: asyncio.Event = field(default_factory=asyncio.Event)
    with_followup: bool = True
    placeholders: list[str] = field(default_factory=list)

    async def receive(self, request: ChatRequest) -> Reply:
        self.received.append(request)

        async def followup(message: str) -> None:
            self.placeholders.append(message)
            self.done.set()
            if self.followup_error is not None:
                raise self.followup_error

        return Reply("...", followup if self.with_followup else None)


async def test_message_event_posts_the_reply_acks_and_runs_the_followup() -> None:
    service, replier = FakeService(), FakeReplier()
    msg = message(plain_event("what is billing?"))
    await PubSubDoor(service, replier).deliver(msg)
    assert replier.posts == [("spaces/AAA", "spaces/AAA/threads/T2", "...")]
    assert service.received[0].question == "what is billing?"
    assert (msg.acks, msg.nacks) == (1, 0)
    await asyncio.wait_for(service.done.wait(), timeout=5)
    assert service.placeholders == ["spaces/AAA/messages/B1"]


async def test_reply_without_followup_only_posts() -> None:
    service, replier = FakeService(with_followup=False), FakeReplier()
    msg = message(plain_event())
    await PubSubDoor(service, replier).deliver(msg)
    assert len(replier.posts) == 1
    assert msg.acks == 1


async def test_other_event_types_are_acked_and_ignored() -> None:
    service, replier = FakeService(), FakeReplier()
    msg = message({"type": "ADDED_TO_SPACE"})
    await PubSubDoor(service, replier).deliver(msg)
    assert (service.received, replier.posts, msg.acks) == ([], [], 1)


@pytest.mark.parametrize(
    "data",
    [b"not json", b"\xff", b"[1]", json.dumps({"type": "MESSAGE"}).encode()],
)
async def test_invalid_message_is_dropped_with_ack(
    data: bytes, caplog: pytest.LogCaptureFixture
) -> None:
    service, msg = FakeService(), FakeMessage(data)
    await PubSubDoor(service, FakeReplier()).deliver(msg)
    assert (service.received, msg.acks, msg.nacks) == ([], 1, 0)
    assert "invalid Pub/Sub message" in caplog.text


async def test_reply_that_chat_refuses_is_nacked_for_redelivery() -> None:
    service = FakeService()
    msg = message(plain_event())
    await PubSubDoor(service, FakeReplier(fail=True)).deliver(msg)
    assert (msg.acks, msg.nacks) == (0, 1)
    assert not service.done.is_set()


async def test_failed_followup_is_logged(caplog: pytest.LogCaptureFixture) -> None:
    service = FakeService(followup_error=RuntimeError("agente crashed"))
    door = PubSubDoor(service, FakeReplier())
    with caplog.at_level(logging.ERROR):
        await door.deliver(message(plain_event()))
        await door.drain()
    assert "followup failed" in caplog.text
    assert "agente crashed" in caplog.text


async def test_drain_cancels_followups_still_running() -> None:
    blocked = asyncio.Event()

    @dataclass
    class SlowService(FakeService):
        async def receive(self, request: ChatRequest) -> Reply:
            async def followup(message: str) -> None:
                await blocked.wait()

            return Reply("...", followup)

    door = PubSubDoor(SlowService(), FakeReplier())
    await door.deliver(message(plain_event()))
    await door.drain(timeout=0.01)
    assert door.pending() == 0
