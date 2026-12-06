import asyncio
from collections.abc import Callable, Mapping

import pytest

from chat_agent.domain.command import Command
from chat_agent.domain.limited_agent import LimitedAgent
from chat_agent.domain.ports import AgentError, Answer, Session
from tests.conftest import DOCS


class GatedAgent:
    """Each `ask` waits on `release`; `running` counts the questions inside it."""

    def __init__(self) -> None:
        self.release = asyncio.Event()
        self.running = 0
        self.entered = asyncio.Condition()
        self.files: list[Mapping[str, bytes] | None] = []

    async def ask(
        self,
        command: Command,
        question: str,
        env: Mapping[str, str],
        context: str,
        files: Mapping[str, bytes] | None = None,
        session: Session | None = None,
    ) -> Answer:
        self.files.append(files)
        async with self.entered:
            self.running += 1
            self.entered.notify_all()
        try:
            await self.release.wait()
            if question == "failure":
                raise AgentError("quebrou")
            return Answer(f"answer to {question}", session)
        finally:
            self.running -= 1

    async def wait_running(self, count: int) -> None:
        async with self.entered:
            await self.entered.wait_for(lambda: self.running == count)


async def until(condition: Callable[[], bool]) -> None:
    """Bounded by the caller's `wait_for`; yields so the other tasks advance."""
    while not condition():
        await asyncio.sleep(0)


async def test_questions_beyond_the_limit_wait_for_a_free_slot() -> None:
    inner = GatedAgent()
    agent = LimitedAgent(inner, 2)
    tasks = [asyncio.create_task(agent.ask(DOCS, f"q{n}", {}, "")) for n in range(5)]
    await asyncio.wait_for(inner.wait_running(2), timeout=1)
    await asyncio.wait_for(until(lambda: agent.waiting() == 3), timeout=1)
    assert inner.running == 2
    inner.release.set()
    answers = await asyncio.wait_for(asyncio.gather(*tasks), timeout=1)
    assert [answer.text for answer in answers] == [f"answer to q{n}" for n in range(5)]
    assert agent.waiting() == 0


async def test_a_failed_question_frees_its_slot() -> None:
    inner = GatedAgent()
    inner.release.set()
    agent = LimitedAgent(inner, 1)
    with pytest.raises(AgentError, match="quebrou"):
        await agent.ask(DOCS, "failure", {}, "")
    session = Session("s1", b"before")
    answer = await asyncio.wait_for(
        agent.ask(DOCS, "q", {}, "", session=session), timeout=1
    )
    assert answer == Answer("answer to q", session)


@pytest.mark.parametrize("limit", [0, -1])
def test_limit_must_be_positive(limit: int) -> None:
    with pytest.raises(ValueError, match="limit"):
        LimitedAgent(GatedAgent(), limit)


async def test_attached_files_reach_the_inner_agent() -> None:
    inner = GatedAgent()
    inner.release.set()
    agent = LimitedAgent(inner, 1)
    await agent.ask(DOCS, "q", {}, "", {"a.txt": b"hi"})
    assert inner.files == [{"a.txt": b"hi"}]
