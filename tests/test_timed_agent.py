import asyncio
from collections.abc import Mapping

import pytest

from chat_agent.domain.command import Command
from chat_agent.domain.ports import AgentError, Answer, Session
from chat_agent.domain.timed_agent import TimedAgent
from tests.conftest import DOCS


class SlowAgent:
    """Sleeps `delay` seconds before answering; `cancelled` says it was stopped."""

    def __init__(self, delay: float) -> None:
        self.delay = delay
        self.cancelled = False

    async def ask(
        self,
        command: Command,
        question: str,
        env: Mapping[str, str],
        context: str,
        files: Mapping[str, bytes] | None = None,
        session: Session | None = None,
    ) -> Answer:
        try:
            await asyncio.sleep(self.delay)
        except asyncio.CancelledError:
            self.cancelled = True
            raise
        return Answer(f"answer to {question}", session)


async def test_answers_within_the_limit() -> None:
    agent = TimedAgent(SlowAgent(0), 1)

    answer = await agent.ask(DOCS, "hi", {}, "")

    assert answer.text == "answer to hi"


async def test_stops_the_question_after_the_limit() -> None:
    slow = SlowAgent(10)
    agent = TimedAgent(slow, 0.01)

    with pytest.raises(AgentError, match="ran past 0.01s without finishing"):
        await agent.ask(DOCS, "hi", {}, "")

    assert slow.cancelled


@pytest.mark.parametrize(
    ("seconds", "shown"), [(7200, "2h"), (300, "5 min"), (90, "90s")]
)
async def test_reply_shows_the_limit(seconds: float, shown: str) -> None:
    from chat_agent.domain.timed_agent import _duration

    assert _duration(seconds) == shown


def test_rejects_a_non_positive_limit() -> None:
    with pytest.raises(ValueError):
        TimedAgent(SlowAgent(0), 0)
