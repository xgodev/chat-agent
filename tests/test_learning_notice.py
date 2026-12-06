import logging

import pytest

from chat_agent.adapters.gitlab_issues import Opened
from chat_agent.adapters.learning_notice import LearningNotice
from chat_agent.adapters.local import MemoryCredentials
from chat_agent.domain.webhook import Webhook
from tests.test_webhook import FailingCredentials, FakeReplier

OPENED = Opened(
    iid=7,
    title="Billing changed",
    url="https://g/x/-/work_items/7",
    requester="ana@c.com",
)
TEXT = (
    "*Message from ana@c.com*:\n"
    "New request in the learning queue: <https://g/x/-/work_items/7|Billing changed>"
)


async def test_each_recipient_gets_the_title_and_link_signed_with_who_asked() -> None:
    replier = FakeReplier()
    hook = Webhook(MemoryCredentials(), replier)
    await hook.remember_dm("joao@c.com", "spaces/DMJ")
    await hook.remember_dm("victor@c.com", "spaces/DMV")
    await LearningNotice(hook, ["joao@c.com", "victor@c.com"])(OPENED)
    assert replier.posts == [("spaces/DMJ", None, TEXT), ("spaces/DMV", None, TEXT)]


async def test_a_failed_recipient_is_logged_and_the_others_still_get_it(
    caplog: pytest.LogCaptureFixture,
) -> None:
    replier = FakeReplier()
    hook = Webhook(MemoryCredentials(), replier)
    await hook.remember_dm("victor@c.com", "spaces/DMV")
    with caplog.at_level(logging.WARNING):
        await LearningNotice(hook, ["joao@c.com", "victor@c.com"])(OPENED)
    assert replier.posts == [("spaces/DMV", None, TEXT)]
    assert "learning notice failed iid=7 to=joao@c.com" in caplog.text


async def test_chat_refusal_and_store_failure_do_not_raise() -> None:
    await LearningNotice(
        Webhook(MemoryCredentials(), FakeReplier(fail=True)), ["spaces/G"]
    )(OPENED)
    await LearningNotice(Webhook(FailingCredentials(), FakeReplier()), ["a@c.com"])(
        OPENED
    )
