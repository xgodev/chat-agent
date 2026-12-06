"""Caps how many questions run at once in this process."""

import asyncio
from collections.abc import Mapping

from chat_agent.domain.command import Command
from chat_agent.domain.ports import Agent, Answer, Session


class LimitedAgent:
    """`Agent` that lets at most `limit` questions reach `inner` at the same time.

    Each question of the Agent SDK is a process of the Claude CLI; the ones beyond the
    limit wait in arrival order for a free slot instead of opening another process. It
    covers both doors, since the HTTP and the Pub/Sub followups all go through here.
    """

    def __init__(self, inner: Agent, limit: int) -> None:
        if limit < 1:
            raise ValueError(f"limit must be at least 1, got {limit}")
        self._inner = inner
        self._slots = asyncio.Semaphore(limit)
        self._waiting = 0

    async def ask(
        self,
        command: Command,
        question: str,
        env: Mapping[str, str],
        context: str,
        files: Mapping[str, bytes] | None = None,
        session: Session | None = None,
    ) -> Answer:
        """Wait for a free slot, then answer through `inner`; the slot frees on error too."""
        self._waiting += 1
        try:
            await self._slots.acquire()
        finally:
            self._waiting -= 1
        try:
            return await self._inner.ask(
                command, question, env, context, files, session
            )
        finally:
            self._slots.release()

    def waiting(self) -> int:
        """Questions waiting for a free slot now."""
        return self._waiting
