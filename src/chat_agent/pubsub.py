"""Pub/Sub door: Google Chat publishes each event to a topic and the bot pulls it.

The message body is the same event JSON the HTTP door receives. There is no synchronous
answer, so the immediate reply is posted in the thread through the `Replier`.
"""

import asyncio
import json
import logging
from collections.abc import Awaitable, Callable
from typing import Protocol

from chat_agent.domain.event import InvalidEvent, parse_event
from chat_agent.domain.ports import Replier
from chat_agent.http import Service

logger = logging.getLogger(__name__)

DRAIN_SECONDS = 20.0


class Message(Protocol):
    """A pulled Pub/Sub message."""

    @property
    def data(self) -> bytes: ...

    def ack(self) -> None: ...

    def nack(self) -> None: ...


class PubSubDoor:
    """Turns each pulled message into a reply in the Chat thread, then the followup."""

    def __init__(self, service: Service, replier: Replier) -> None:
        self._service = service
        self._replier = replier
        self._followups: set[asyncio.Task[None]] = set()

    async def deliver(self, message: Message) -> None:
        """Ack once the immediate reply is posted; nack when Chat refuses it.

        A message that is not a Chat event is acked and logged: redelivering it would
        fail the same way forever. The followup runs in the background, as on HTTP.
        """
        try:
            event = json.loads(message.data)
            if not isinstance(event, dict):
                raise InvalidEvent("event is not a JSON object")
            request = parse_event(event)
        except (ValueError, InvalidEvent):
            logger.exception("dropping invalid Pub/Sub message")
            message.ack()
            return
        if request is None:
            message.ack()
            return
        reply = await self._service.receive(request)
        try:
            posted = await self._replier.post(
                request.space, request.thread, reply.text, reply.buttons
            )
        except Exception:
            logger.exception("could not post the reply; Pub/Sub will redeliver")
            message.nack()
            return
        message.ack()
        if reply.followup is not None:
            task = asyncio.create_task(_run(reply.followup, posted))
            self._followups.add(task)
            task.add_done_callback(self._finished)

    def pending(self) -> int:
        """Followups still running."""
        return len(self._followups)

    async def drain(self, timeout: float = DRAIN_SECONDS) -> None:
        """Wait up to `timeout` seconds for the followups, then cancel the rest."""
        if not self._followups:
            return
        _, late = await asyncio.wait(set(self._followups), timeout=timeout)
        for task in late:
            task.cancel()
        await asyncio.gather(*late, return_exceptions=True)

    def _finished(self, task: asyncio.Task[None]) -> None:
        self._followups.discard(task)
        if not task.cancelled() and task.exception() is not None:
            logger.error("followup failed", exc_info=task.exception())


async def _run(followup: Callable[[str], Awaitable[None]], message: str) -> None:
    await followup(message)
