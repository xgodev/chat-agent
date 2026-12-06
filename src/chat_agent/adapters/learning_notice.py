"""Tells the people who look after the learning queue about each new item, through
the same Chat delivery as the agent's messages."""

import logging
from collections.abc import Sequence

from chat_agent.adapters.gitlab_issues import Opened
from chat_agent.domain.ports import CredentialError
from chat_agent.domain.webhook import (
    DeliveryError,
    InvalidMessage,
    UnknownRecipient,
    Webhook,
)

logger = logging.getLogger(__name__)

NOTICE = "New request in the learning queue: <{url}|{title}>"


class LearningNotice:
    """Sends `NOTICE` to each of `recipients` (emails), signed with who asked.

    Best effort: the item is already open, so a failed message only goes to the log and
    the others are still sent.
    """

    def __init__(self, webhook: Webhook, recipients: Sequence[str]) -> None:
        self._webhook = webhook
        self._recipients = tuple(recipients)

    async def __call__(self, opened: Opened) -> None:
        """Send the notice of `opened` to every recipient; never raises."""
        text = NOTICE.format(url=opened.url, title=opened.title)
        for to in self._recipients:
            try:
                await self._webhook.forward(opened.requester, to, text)
            except (
                InvalidMessage,
                UnknownRecipient,
                DeliveryError,
                CredentialError,
            ) as error:
                logger.warning(
                    "learning notice failed iid=%s to=%s: %r", opened.iid, to, error
                )
