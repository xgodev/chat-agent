"""Tells each person who asked for a learning item that it was closed, through
the same Chat delivery as the agent's messages."""

import asyncio
import logging
import re
from collections.abc import Callable
from datetime import UTC, datetime
from typing import Protocol

from chat_agent.adapters.gitlab_issues import REQUESTED, Closed, IssueError
from chat_agent.domain.ports import CredentialError, Credentials
from chat_agent.domain.webhook import (
    DeliveryError,
    InvalidMessage,
    UnknownRecipient,
    Webhook,
)

logger = logging.getLogger(__name__)

NOTICE = "I learned what you asked: <{url}|{title}>"
UNKNOWN_CLOSER = "learning queue"
"""Signs the notice when GitLab does not say who closed the item."""
CHECKPOINT_USER = "learning-queue"
CHECKPOINT_KIND = "closed-after"
"""Where the close time of the last item told is kept, in the `Credentials` store."""
REQUESTER = re.compile(
    re.escape(REQUESTED).replace(re.escape("{requester}"), r"(\S+@\S+)")
)


class ClosedItems(Protocol):
    """The part of `GitLabIssues` this notice reads."""

    def link(self, iid: int) -> str:
        """The page of item `iid`."""
        ...

    async def closed_since(self, after: str) -> list[Closed]:
        """Closed items updated after `after`; raise `IssueError`."""
        ...

    async def comments(self, iid: int) -> list[str]:
        """Comment texts of `iid`, oldest first; raise `IssueError`."""
        ...


class Checker(Protocol):
    """Anything `keep_checking` can run."""

    async def check(self) -> None:
        """One check; must not raise."""
        ...


def _utc_now() -> str:
    return datetime.now(UTC).isoformat().replace("+00:00", "Z")


class LearnedNotice:
    """Sends `NOTICE`, plus the closing comment, to everyone who asked for each item
    closed since the last check, signed with who closed it.

    The first check only saves the current time, so items closed before the deploy are
    never told. The checkpoint moves after each item, so a failure in the middle never
    tells the earlier items twice.
    """

    def __init__(
        self,
        issues: ClosedItems,
        webhook: Webhook,
        credentials: Credentials,
        now: Callable[[], str] = _utc_now,
    ) -> None:
        self._issues = issues
        self._webhook = webhook
        self._credentials = credentials
        self._now = now

    async def check(self) -> None:
        """Tell the items closed since the checkpoint; failures only go to the log."""
        try:
            await self._check()
        except (IssueError, CredentialError) as error:
            logger.warning("learned check failed: %r", error)

    async def _check(self) -> None:
        after = await self._credentials.get(CHECKPOINT_USER, CHECKPOINT_KIND)
        if after is None:
            await self._save(self._now())
            return
        since = _time(after)
        closed = sorted(
            (
                item
                for item in await self._issues.closed_since(after)
                if not item.moved and _time(item.closed_at) > since
            ),
            key=lambda item: _time(item.closed_at),
        )
        for item in closed:
            await self._tell(item)
            await self._save(item.closed_at)

    async def _tell(self, item: Closed) -> None:
        comments = await self._issues.comments(item.iid)
        requesters = _requesters([item.description, *comments])
        if not requesters:
            return
        text = NOTICE.format(url=self._issues.link(item.iid), title=item.title)
        closing = [each for each in comments if not REQUESTER.search(each)]
        if closing:
            text += f"\n\n{closing[-1]}"
        for to in requesters:
            try:
                await self._webhook.forward(item.closer or UNKNOWN_CLOSER, to, text)
            except (
                InvalidMessage,
                UnknownRecipient,
                DeliveryError,
                CredentialError,
            ) as error:
                logger.warning(
                    "learned notice failed iid=%s to=%s: %r", item.iid, to, error
                )

    async def _save(self, closed_at: str) -> None:
        await self._credentials.save(CHECKPOINT_USER, CHECKPOINT_KIND, closed_at)
        logger.info("learned checkpoint at %s", closed_at)


def _requesters(texts: list[str]) -> list[str]:
    """Who asked, in order of the first request, each once."""
    found = [match.lower() for text in texts for match in REQUESTER.findall(text)]
    return list(dict.fromkeys(found))


def _time(value: str) -> datetime:
    return datetime.fromisoformat(value)


async def keep_checking(notice: Checker, seconds: float) -> None:
    """Run `notice.check` now and then every `seconds`, until cancelled."""
    while True:
        await notice.check()
        await asyncio.sleep(seconds)
