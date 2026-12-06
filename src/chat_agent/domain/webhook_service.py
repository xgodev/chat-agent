"""The `/webhook` command in Chat, in front of the bot."""

from typing import Protocol

from chat_agent.domain.event import ChatRequest
from chat_agent.domain.ports import CredentialError
from chat_agent.domain.service import Reply
from chat_agent.domain.webhook import InvalidSystem, Webhook

WEBHOOK_COMMAND = "webhook"
REVOKE = "revoke"
HELP = (
    "/webhook <system> (in private) makes the token a system uses to send messages"
    " through me; /webhook revoke <system> turns it off. Inside a group, /webhook"
    " alone shows the group id."
)
SPACE_ID = (
    "This group's id for the webhook: {space}. The system sends"
    ' {{"to": "{space}", "text": "..."}}.'
)
PRIVATE_ONLY = (
    "I only show webhook tokens in private: message me directly and send"
    " /webhook {system}."
)
ISSUED = (
    "Token of the system {system} (keep it now, I do not show it again; making"
    " another one revokes this one):\n{token}\n\n"
    "POST {url}\n"
    "Authorization: Bearer <token>\n"
    '{{"to": "the person\'s email" or "spaces/...", "text": "..."}}\n\n'
    "The person must have talked to me in private before; for a group, I must be"
    " in it."
)
REVOKED = "Webhook of the system {system} revoked: the old token no longer works."
BAD_SYSTEM = (
    "Invalid system name: use lowercase letters, digits and hyphens (up to 40), for"
    " example monitoring-alerts."
)
STORE_FAILED = "I could not store the token: {error}"


class Service(Protocol):
    async def receive(self, request: ChatRequest) -> Reply: ...


class WebhookService:
    """Answers `/webhook` and records each person's DM; anything else goes to `inner`.

    A token is shown only in a direct message, never in a group.
    """

    def __init__(self, inner: Service, webhook: Webhook, url: str) -> None:
        self._inner = inner
        self._webhook = webhook
        self._url = url

    async def receive(self, request: ChatRequest) -> Reply:
        """Reply to `/webhook`, or hand the request to the bot."""
        if request.direct:
            await self._webhook.remember_dm(request.user, request.space)
        if request.command != WEBHOOK_COMMAND:
            return await self._inner.receive(request)
        try:
            return await self._command(request)
        except InvalidSystem:
            return Reply(BAD_SYSTEM)
        except CredentialError as error:
            return Reply(STORE_FAILED.format(error=error))

    async def _command(self, request: ChatRequest) -> Reply:
        words = request.question.split()
        if words and words[0] == REVOKE:
            system = words[1] if len(words) > 1 else ""
            await self._webhook.revoke(system, request.user)
            return Reply(REVOKED.format(system=system))
        if not words:
            if request.direct:
                return Reply(HELP)
            return Reply(SPACE_ID.format(space=request.space))
        system = words[0]
        if not request.direct:
            return Reply(PRIVATE_ONLY.format(system=system))
        token = await self._webhook.issue(system, request.user)
        return Reply(ISSUED.format(system=system, token=token, url=self._url))
