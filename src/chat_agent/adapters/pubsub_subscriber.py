"""Streaming pull of the Chat events from a Pub/Sub subscription."""

import asyncio
from collections.abc import Callable, Coroutine
from typing import Any, Protocol

from chat_agent.pubsub import Message

Deliver = Callable[[Message], Coroutine[Any, Any, None]]


class PullFuture(Protocol):
    def cancel(self) -> None: ...


class SubscriberClient(Protocol):
    def subscribe(
        self,
        subscription: str,
        callback: Callable[[Any], None],  # reason: google-cloud-pubsub Message
    ) -> PullFuture: ...


class PubSubSubscriber:
    """Pulls from `subscription`; each message is delivered on the caller's event loop.

    The client calls back from its own threads; each thread waits until the delivery
    on the loop finishes, so the client keeps extending the lease meanwhile.
    """

    def __init__(self, subscription: str, client: SubscriberClient) -> None:
        self._subscription = subscription
        self._client = client
        self._future: PullFuture | None = None

    def start(self, deliver: Deliver) -> None:
        """Start pulling; call from the running event loop that `deliver` belongs to."""
        loop = asyncio.get_running_loop()

        def callback(message: Message) -> None:
            asyncio.run_coroutine_threadsafe(deliver(message), loop).result()

        self._future = self._client.subscribe(self._subscription, callback=callback)

    def stop(self) -> None:
        """Stop pulling; messages not acked yet are redelivered later."""
        if self._future is not None:
            self._future.cancel()


def default_subscriber_client() -> (
    SubscriberClient
):  # pragma: no cover  # reason: needs real Google credentials
    """Client with the runtime's default credentials (Workload Identity)."""
    from google.cloud import pubsub_v1  # type: ignore[import-untyped]  # reason: google-cloud-pubsub ships no py.typed

    client: SubscriberClient = pubsub_v1.SubscriberClient()
    return client
