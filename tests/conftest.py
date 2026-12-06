"""Shared builders for Google Chat events and fakes of the domain ports."""

from collections.abc import Callable, Sequence
from typing import Any

import pytest

from chat_agent.domain.command import Command, CommandCatalog

USER = "ana@acme.example"


def slash_event(
    command: str = "/docs",
    argument: str = " what is billing?",
    space_type: str = "SPACE",
) -> dict[str, Any]:
    """A MESSAGE event as Google Chat sends it when a slash command is used."""
    return {
        "type": "MESSAGE",
        "user": {"email": USER},
        "space": {"name": "spaces/AAA", "spaceType": space_type},
        "message": {
            "name": "spaces/AAA/messages/M1",
            "argumentText": argument,
            "thread": {"name": "spaces/AAA/threads/T1"},
            "slashCommand": {"commandId": "1"},
            "annotations": [
                {"type": "USER_MENTION"},
                {"type": "SLASH_COMMAND", "slashCommand": {"commandName": command}},
            ],
        },
    }


def plain_event(text: str = "hi") -> dict[str, Any]:
    """A MESSAGE event without a slash command."""
    return {
        "type": "MESSAGE",
        "user": {"email": USER},
        "space": {"name": "spaces/AAA", "spaceType": "SPACE"},
        "message": {
            "name": "spaces/AAA/messages/M2",
            "argumentText": text,
            "thread": {"name": "spaces/AAA/threads/T2"},
        },
    }


DOCS = Command(
    name="docs",
    model="claude-haiku-5-5",
    models={"claude": "claude-haiku-5-5", "gemini": "flash"},
    tools=("Skill", "Read"),
    max_turns=10,
    system_prompt="Answer briefly.",
    credentials=(),
    allowed_sites=("acme.example", "*.acme.example"),
)


@pytest.fixture
def catalog() -> CommandCatalog:
    return CommandCatalog((DOCS,))


class Named:
    """A plain function as an embedding model, under the name `name`."""

    def __init__(
        self,
        embed: Callable[[Sequence[str], str], list[list[float]]],
        name: str = "fake",
    ) -> None:
        self._embed = embed
        self.name = name

    def __call__(self, texts: Sequence[str], task: str) -> list[list[float]]:
        return self._embed(texts, task)
