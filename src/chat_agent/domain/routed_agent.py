"""Sends each question to the agent of the AI it runs on."""

from collections.abc import Mapping

from chat_agent.domain.command import Command
from chat_agent.domain.ports import Agent, AgentError, Answer, Session


class RoutedAgent:
    """`Agent` that answers through `agents[command.ia]`.

    An AI the bot knows but has no agent for yet answers with an `AgentError`, which
    the user sees as the reason there is no answer.
    """

    def __init__(self, agents: Mapping[str, Agent]) -> None:
        self._agents = dict(agents)

    async def ask(
        self,
        command: Command,
        question: str,
        env: Mapping[str, str],
        context: str,
        files: Mapping[str, bytes] | None = None,
        session: Session | None = None,
    ) -> Answer:
        """Answer through the agent of `command.ia`."""
        agent = self._agents.get(command.ia)
        if agent is None:
            raise AgentError(f"the AI {command.ia} is not turned on yet")
        return await agent.ask(command, question, env, context, files, session)
