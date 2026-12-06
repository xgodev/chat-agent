from collections.abc import Mapping
from dataclasses import dataclass, field, replace

import pytest

from chat_agent.domain.command import Command
from chat_agent.domain.ports import AgentError, Answer, Session
from chat_agent.domain.routed_agent import RoutedAgent
from tests.conftest import DOCS


@dataclass
class NamedAgent:
    name: str
    questions: list[tuple[str, dict[str, str], str, object, object]] = field(
        default_factory=list
    )

    async def ask(
        self,
        command: Command,
        question: str,
        env: Mapping[str, str],
        context: str,
        files: Mapping[str, bytes] | None = None,
        session: Session | None = None,
    ) -> Answer:
        self.questions.append((question, dict(env), context, files, session))
        return Answer(f"{self.name}: {question}", session)


async def test_a_question_goes_to_the_agent_of_its_ia() -> None:
    claude, gemini = NamedAgent("claude"), NamedAgent("gemini")
    routed = RoutedAgent({"claude": claude, "gemini": gemini})
    session = Session("s", ia="gemini")
    answer = await routed.ask(
        replace(DOCS, ia="gemini"), "hi", {"A": "1"}, "ctx", {"f": b"x"}, session
    )
    assert answer == Answer("gemini: hi", session)
    assert gemini.questions == [("hi", {"A": "1"}, "ctx", {"f": b"x"}, session)]
    assert claude.questions == []


async def test_an_ia_without_an_agent_is_an_agent_error() -> None:
    routed = RoutedAgent({"claude": NamedAgent("claude")})
    with pytest.raises(AgentError, match="the AI gemini is not turned on yet"):
        await routed.ask(replace(DOCS, ia="gemini"), "hi", {}, "")
