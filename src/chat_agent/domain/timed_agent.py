"""Caps how long one question may run."""

import asyncio
from collections.abc import Mapping

from chat_agent.domain.command import Command
from chat_agent.domain.ports import Agent, AgentError, Answer, Session

TIMEOUT_REPLY = (
    "the question ran past {hours} without finishing. "
    "Try to narrow it: period, environment or service."
)
"""What the user sees when the question ran out of time."""


class TimedAgent:
    """`Agent` that stops `inner` after `seconds` and answers with an `AgentError`.

    Cancelling the question ends the AI's CLI process (both adapters terminate it on
    cancellation), so a question that scans too much data does not hold a slot forever.
    """

    def __init__(self, inner: Agent, seconds: float) -> None:
        if seconds <= 0:
            raise ValueError(f"seconds must be positive, got {seconds}")
        self._inner = inner
        self._seconds = seconds

    async def ask(
        self,
        command: Command,
        question: str,
        env: Mapping[str, str],
        context: str,
        files: Mapping[str, bytes] | None = None,
        session: Session | None = None,
    ) -> Answer:
        """Answer through `inner`, or raise `AgentError` once `seconds` have passed."""
        try:
            async with asyncio.timeout(self._seconds):
                return await self._inner.ask(
                    command, question, env, context, files, session
                )
        except TimeoutError as error:
            raise AgentError(
                TIMEOUT_REPLY.format(hours=_duration(self._seconds))
            ) from error


def _duration(seconds: float) -> str:
    if seconds >= 3600 and seconds % 3600 == 0:
        hours = int(seconds // 3600)
        return f"{hours}h"
    if seconds >= 60 and seconds % 60 == 0:
        return f"{int(seconds // 60)} min"
    return f"{seconds:g}s"
