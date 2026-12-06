from typing import Any

import pytest

from chat_agent.adapters.chat_tools import SENT, chat_tools
from chat_agent.adapters.local import MemoryCredentials
from chat_agent.domain.webhook import Webhook
from tests.test_webhook import FailingCredentials, FakeReplier

REQUESTER = "ana@acme.example"


async def call(hook: Webhook, args: dict[str, Any]) -> dict[str, Any]:
    (send,) = chat_tools(hook, REQUESTER)
    assert send.name == "send_message"
    result: dict[str, Any] = await send.handler(args)
    return result


def text(result: dict[str, Any]) -> str:
    return str(result["content"][0]["text"])


async def test_send_message_posts_signed_with_who_asked() -> None:
    replier = FakeReplier()
    hook = Webhook(MemoryCredentials(), replier)
    await hook.remember_dm("jean@acme.example", "spaces/DMJ")
    result = await call(hook, {"to": " jean@acme.example ", "text": "hi"})
    assert text(result) == SENT
    assert "is_error" not in result
    assert replier.posts == [("spaces/DMJ", None, f"*Message from {REQUESTER}*:\nhi")]


async def test_someone_who_never_talked_in_private_is_explained() -> None:
    hook = Webhook(MemoryCredentials(), FakeReplier())
    result = await call(hook, {"to": "jean@acme.example", "text": "hi"})
    assert result["is_error"] is True
    assert "jean@acme.example never talked to me in private" in text(result)


async def test_chat_refusal_says_the_bot_must_be_in_the_group() -> None:
    hook = Webhook(MemoryCredentials(), FakeReplier(fail=True))
    result = await call(hook, {"to": "spaces/GGG", "text": "hi"})
    assert result["is_error"] is True
    assert "I must be a member" in text(result)
    assert "chat refused" in text(result)


@pytest.mark.parametrize("args", [{"to": "jean", "text": "hi"}, {"to": "spaces/G"}])
async def test_bad_target_or_empty_text_is_an_error(args: dict[str, Any]) -> None:
    replier = FakeReplier()
    result = await call(Webhook(MemoryCredentials(), replier), args)
    assert result["is_error"] is True
    assert replier.posts == []


async def test_credential_store_failure_is_an_error() -> None:
    hook = Webhook(FailingCredentials(), FakeReplier())
    result = await call(hook, {"to": "jean@acme.example", "text": "hi"})
    assert result["is_error"] is True
    assert "cofre" in text(result)
