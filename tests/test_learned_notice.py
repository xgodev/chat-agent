import asyncio
import logging
from dataclasses import dataclass, field, replace

import pytest

from chat_agent.adapters.gitlab_issues import Closed, IssueError
from chat_agent.adapters.learned_notice import (
    CHECKPOINT_KIND,
    CHECKPOINT_USER,
    LearnedNotice,
    keep_checking,
)
from chat_agent.adapters.local import MemoryCredentials
from chat_agent.domain.webhook import Webhook
from tests.test_webhook import FailingCredentials, FakeReplier

BEFORE = "2026-12-05T10:00:00.000Z"
NOW = "2026-12-05T09:00:00Z"
ASKED = "billing changed\n\nRequested by Ana@c.com in the chat."


@dataclass
class FakeIssues:
    closed: list[Closed] = field(default_factory=list)
    notes: dict[int, list[str]] = field(default_factory=dict)
    down: bool = False
    asked_after: list[str] = field(default_factory=list)

    def link(self, iid: int) -> str:
        return f"https://g/m/-/work_items/{iid}"

    async def closed_since(self, after: str) -> list[Closed]:
        self.asked_after.append(after)
        if self.down:
            raise IssueError("GitLab: fora")
        return self.closed

    async def comments(self, iid: int) -> list[str]:
        return self.notes.get(iid, [])


def closed(iid: int, closed_at: str) -> Closed:
    return Closed(iid, f"item {iid}", closed_at, ASKED, "Joao Faria", moved=False)


async def setup(
    fake: FakeIssues, checkpoint: str | None = BEFORE
) -> tuple[LearnedNotice, FakeReplier, MemoryCredentials]:
    credentials = MemoryCredentials()
    if checkpoint is not None:
        await credentials.save(CHECKPOINT_USER, CHECKPOINT_KIND, checkpoint)
    replier = FakeReplier()
    hook = Webhook(credentials, replier)
    for user, space in (("ana@c.com", "spaces/DMA"), ("bia@c.com", "spaces/DMB")):
        await hook.remember_dm(user, space)
    return LearnedNotice(fake, hook, credentials, lambda: NOW), replier, credentials


async def checkpoint(credentials: MemoryCredentials) -> str | None:
    return await credentials.get(CHECKPOINT_USER, CHECKPOINT_KIND)


async def test_first_check_only_saves_now_so_old_closed_items_are_never_told() -> None:
    fake = FakeIssues([closed(1, "2026-12-01T00:00:00Z")])
    notice, replier, credentials = await setup(fake, checkpoint=None)
    await notice.check()
    assert replier.posts == []
    assert fake.asked_after == []
    assert await checkpoint(credentials) == NOW


async def test_requesters_get_title_link_and_closing_comment_signed_by_closer() -> None:
    fake = FakeIssues(
        [closed(8, "2026-12-05T11:00:00.000Z")],
        {
            8: [
                "me too\n\nRequested by bia@c.com in the chat.",
                "Done: the billing skill explains it now.",
            ]
        },
    )
    notice, replier, credentials = await setup(fake)
    await notice.check()
    text = (
        "*Message from Joao Faria*:\n"
        "I learned what you asked: <https://g/m/-/work_items/8|item 8>\n\n"
        "Done: the billing skill explains it now."
    )
    assert replier.posts == [("spaces/DMA", None, text), ("spaces/DMB", None, text)]
    assert fake.asked_after == [BEFORE]
    assert await checkpoint(credentials) == "2026-12-05T11:00:00.000Z"


async def test_without_closing_comment_or_closer_it_is_title_and_link_only() -> None:
    fake = FakeIssues([replace(closed(8, "2026-12-05T11:00:00Z"), closer="")])
    notice, replier, _ = await setup(fake)
    await notice.check()
    assert replier.posts == [
        (
            "spaces/DMA",
            None,
            (
                "*Message from learning queue*:\n"
                "I learned what you asked: <https://g/m/-/work_items/8|item 8>"
            ),
        )
    ]


async def test_the_same_requester_twice_is_told_once() -> None:
    fake = FakeIssues(
        [closed(8, "2026-12-05T11:00:00Z")],
        {8: ["again\n\nRequested by ana@c.com in the chat."]},
    )
    notice, replier, _ = await setup(fake)
    await notice.check()
    assert [space for space, _, _ in replier.posts] == ["spaces/DMA"]


async def test_skips_told_moved_and_unrequested_items_and_goes_oldest_close_first() -> (
    None
):
    fake = FakeIssues(
        [
            closed(3, "2026-12-05T12:00:00Z"),
            closed(1, BEFORE),
            replace(closed(2, "2026-12-05T11:00:00Z"), moved=True),
            replace(closed(4, "2026-12-05T10:30:00Z"), description="aberto a mao"),
            closed(5, "2026-12-05T10:45:00Z"),
        ]
    )
    notice, replier, credentials = await setup(fake)
    await notice.check()
    assert [text.split("|")[1] for _, _, text in replier.posts] == [
        "item 5>",
        "item 3>",
    ]
    assert await checkpoint(credentials) == "2026-12-05T12:00:00Z"


async def test_a_failed_message_is_logged_and_the_others_still_go(
    caplog: pytest.LogCaptureFixture,
) -> None:
    fake = FakeIssues(
        [closed(8, "2026-12-05T11:00:00Z")],
        {
            8: [
                "Requested by zeca@c.com in the chat.",
                "Requested by bia@c.com in the chat.",
            ]
        },
    )
    notice, replier, credentials = await setup(fake)
    with caplog.at_level(logging.WARNING):
        await notice.check()
    assert [space for space, _, _ in replier.posts] == ["spaces/DMA", "spaces/DMB"]
    assert "learned notice failed iid=8 to=zeca@c.com" in caplog.text
    assert await checkpoint(credentials) == "2026-12-05T11:00:00Z"


async def test_gitlab_down_is_logged_and_the_checkpoint_stays(
    caplog: pytest.LogCaptureFixture,
) -> None:
    notice, _, credentials = await setup(FakeIssues(down=True))
    with caplog.at_level(logging.WARNING):
        await notice.check()
    assert "learned check failed" in caplog.text
    assert await checkpoint(credentials) == BEFORE


async def test_store_down_is_logged(caplog: pytest.LogCaptureFixture) -> None:
    hook = Webhook(FailingCredentials(), FakeReplier())
    with caplog.at_level(logging.WARNING):
        await LearnedNotice(FakeIssues(), hook, FailingCredentials()).check()
    assert "learned check failed" in caplog.text


async def test_keep_checking_checks_until_cancelled() -> None:
    checks: list[int] = []

    class Counting:
        async def check(self) -> None:
            checks.append(1)

    task = asyncio.create_task(keep_checking(Counting(), 0))
    while len(checks) < 3:
        await asyncio.sleep(0)
    task.cancel()
    with pytest.raises(asyncio.CancelledError):
        await task
