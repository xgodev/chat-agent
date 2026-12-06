import asyncio
from collections.abc import Callable
from dataclasses import dataclass, field
from typing import Any

from chat_agent.adapters.pubsub_subscriber import PubSubSubscriber
from chat_agent.pubsub import Message
from tests.test_pubsub import FakeMessage


@dataclass
class FakeFuture:
    cancelled: bool = False

    def cancel(self) -> None:
        self.cancelled = True


@dataclass
class FakeClient:
    subscriptions: list[str] = field(default_factory=list)
    callback: Callable[[Any], None] | None = None
    future: FakeFuture = field(default_factory=FakeFuture)

    def subscribe(
        self, subscription: str, callback: Callable[[Any], None]
    ) -> FakeFuture:
        self.subscriptions.append(subscription)
        self.callback = callback
        return self.future


async def test_messages_from_the_pull_threads_run_on_the_event_loop() -> None:
    client = FakeClient()
    delivered: list[bytes] = []
    loop = asyncio.get_running_loop()

    async def deliver(message: Message) -> None:
        assert asyncio.get_running_loop() is loop
        delivered.append(message.data)

    subscriber = PubSubSubscriber("projects/p/subscriptions/s", client)
    subscriber.start(deliver)
    assert client.subscriptions == ["projects/p/subscriptions/s"]
    assert client.callback is not None
    await asyncio.to_thread(client.callback, FakeMessage(b"evento"))
    assert delivered == [b"evento"]
    subscriber.stop()
    assert client.future.cancelled


def test_stop_before_start_does_nothing() -> None:
    PubSubSubscriber("projects/p/subscriptions/s", FakeClient()).stop()
