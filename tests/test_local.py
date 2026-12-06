import logging
from datetime import UTC, datetime
from pathlib import Path

import pytest

from chat_agent.adapters.local import (
    AcceptAnyVerifier,
    FixedPlugins,
    LogReplier,
    MemoryConversations,
    MemoryCredentials,
)
from chat_agent.domain.ports import Saved, Session


def test_accept_any_verifier_accepts_no_header() -> None:
    AcceptAnyVerifier().verify(None)


async def test_log_replier_logs_the_message(caplog: pytest.LogCaptureFixture) -> None:
    with caplog.at_level(logging.INFO):
        name = await LogReplier().post("spaces/AAA", "spaces/AAA/threads/T1", "hi")
    assert "spaces/AAA/threads/T1: hi" in caplog.text
    assert name == "spaces/AAA/messages/local"


async def test_log_replier_logs_the_update(caplog: pytest.LogCaptureFixture) -> None:
    with caplog.at_level(logging.INFO):
        await LogReplier().update("spaces/AAA/messages/local", "answer")
    assert "spaces/AAA/messages/local: answer" in caplog.text


async def test_fixed_plugins_is_the_given_folder() -> None:
    plugins = FixedPlugins(Path("/src/claude-plugin"))
    assert plugins.root() == Path("/src/claude-plugin")
    assert await plugins.refresh() == "local folder /src/claude-plugin"


async def test_memory_credentials_keep_tokens_per_user() -> None:
    credentials = MemoryCredentials()
    assert await credentials.get("ana@x.com", "claude") is None
    await credentials.save("ana@x.com", "claude", "sk-ana")
    assert await credentials.get("ana@x.com", "claude") == "sk-ana"
    assert await credentials.get("ana@x.com", "gitlab") is None


async def test_memory_conversations_keep_each_subject_with_its_time() -> None:
    now = datetime(2026, 11, 26, 12, 0, tzinfo=UTC)
    conversations = MemoryConversations(lambda: now)
    assert await conversations.load("ana@x.com", "direct") is None
    await conversations.save("ana@x.com", "direct", Session("s1", b"a"))
    assert await conversations.load("ana@x.com", "direct") == Saved(
        Session("s1", b"a"), now
    )
    await conversations.drop("ana@x.com", "direct")
    await conversations.drop("ana@x.com", "direct")
    assert await conversations.load("ana@x.com", "direct") is None
