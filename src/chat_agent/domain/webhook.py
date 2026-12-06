"""Messages other systems send through the bot to a person or a group."""

import hashlib
import hmac
import json
import logging
import re
import secrets
from collections.abc import Callable

from chat_agent.domain.ports import (
    ConversationError,
    CredentialError,
    Credentials,
    Outbox,
    Replier,
)

logger = logging.getLogger(__name__)

TOKEN_KIND = "webhook"
"""Credentials kind of a system's token; the "user" is the system name."""
DM_KIND = "dm"
"""Credentials kind of a person's direct message space with the bot."""
SYSTEM = re.compile(r"[a-z0-9][a-z0-9-]{0,39}")
"""A system name: it is part of the token, before the dot."""
SPACE_PREFIX = "spaces/"
SECRET_BYTES = 32


class InvalidSystem(Exception):
    """The system name does not match `SYSTEM`."""


class InvalidWebhookToken(Exception):
    """The token is missing, malformed, revoked or not the system's current one."""


class InvalidMessage(Exception):
    """The target is neither `spaces/...` nor an email, or the text is empty."""


class UnknownRecipient(Exception):
    """The person never talked to the bot in private, so there is no DM to post in."""


class DeliveryError(Exception):
    """Chat refused the message (for example: the bot is not in the group)."""


def _new_secret() -> str:
    return secrets.token_urlsafe(SECRET_BYTES)


def _digest(secret: str) -> str:
    return hashlib.sha256(secret.encode()).hexdigest()


def _check_system(system: str) -> None:
    if not SYSTEM.fullmatch(system):
        raise InvalidSystem(system)


class Webhook:
    """Issues and revokes system tokens and posts what a system sends.

    A token is `<system>.<secret>`; the store keeps only the sha256 of the secret and
    who issued it, so issuing again replaces the old token. A person is reached by
    email through the DM space recorded by `remember_dm`, because the Chat API with
    app auth cannot find a DM by email. Each message posted goes to `outbox`, so the
    next question in that chat knows what the bot sent there.
    """

    def __init__(
        self,
        credentials: Credentials,
        replier: Replier,
        new_secret: Callable[[], str] = _new_secret,
        outbox: Outbox | None = None,
    ) -> None:
        self._credentials = credentials
        self._outbox = outbox
        self._replier = replier
        self._new_secret = new_secret
        self._known_dms: dict[str, str] = {}

    async def issue(self, system: str, creator: str) -> str:
        """Store a new token for `system` and return it; raise `InvalidSystem` or
        `CredentialError`."""
        _check_system(system)
        secret = self._new_secret()
        await self._store(system, _digest(secret), creator)
        logger.info("webhook token issued system=%s by=%s", system, creator)
        return f"{system}.{secret}"

    async def revoke(self, system: str, by: str) -> None:
        """Make every token of `system` invalid; raise `InvalidSystem` or
        `CredentialError`."""
        _check_system(system)
        await self._store(system, "", by)
        logger.info("webhook token revoked system=%s by=%s", system, by)

    async def send(self, token: str | None, to: str, text: str) -> str:
        """Post `text` as a new message to `to` (`spaces/...` or an email) and return
        its name.

        Raise `InvalidWebhookToken`, `InvalidMessage`, `UnknownRecipient`,
        `CredentialError` or `DeliveryError`.
        """
        system = await self._system(token)
        return await self._post(f"system={system}", to, text)

    async def forward(self, requester: str, to: str, text: str) -> str:
        """Post `text` to `to` for `requester`, who asked the bot in Chat.

        The message says who sent it, so it never reads as the bot's own. Raise
        `InvalidMessage`, `UnknownRecipient`, `CredentialError` or `DeliveryError`.
        """
        if not text.strip():
            raise InvalidMessage("empty text")
        signed = f"*Message from {requester}*:\n{text}"
        return await self._post(f"requester={requester}", to, signed)

    async def _post(self, origin: str, to: str, text: str) -> str:
        if not text.strip():
            raise InvalidMessage("empty text")
        space = await self._space(to)
        try:
            message = await self._replier.post(space, None, text)
        # reason: the Replier contract only says it raises on failure, of any type.
        except Exception as error:
            logger.warning("webhook refused %s to=%s: %s", origin, to, error)
            raise DeliveryError(str(error)) from error
        logger.info("webhook sent %s to=%s message=%s", origin, to, message)
        await self._keep(space, text)
        return message

    async def _keep(self, space: str, text: str) -> None:
        # The message is already posted: an outbox failure only costs its context.
        if self._outbox is None:
            return
        try:
            await self._outbox.add(space, text)
        except ConversationError:
            logger.exception("outbox write failed space=%s", space)

    async def remember_dm(self, user: str, space: str) -> None:
        """Record `space` as the DM of `user`, saving only when the store differs.

        A store failure only goes to the log: the user's question must not wait on it,
        and the next message tries again.
        """
        user = user.lower()
        if self._known_dms.get(user) == space:
            return
        try:
            if await self._credentials.get(user, DM_KIND) != space:
                await self._credentials.save(user, DM_KIND, space)
        except CredentialError:
            logger.exception("dm record failed")
            return
        self._known_dms[user] = space

    async def _store(self, system: str, digest: str, by: str) -> None:
        payload = json.dumps({"sha256": digest, "by": by})
        await self._credentials.save(system, TOKEN_KIND, payload)

    async def _system(self, token: str | None) -> str:
        system, _, secret = (token or "").partition(".")
        if not secret or not SYSTEM.fullmatch(system):
            raise InvalidWebhookToken("invalid token")
        stored = await self._credentials.get(system, TOKEN_KIND)
        expected = json.loads(stored)["sha256"] if stored else ""
        if not expected or not hmac.compare_digest(expected, _digest(secret)):
            raise InvalidWebhookToken("invalid token")
        return system

    async def _space(self, to: str) -> str:
        if to.startswith(SPACE_PREFIX):
            return to
        if "@" not in to:
            raise InvalidMessage("'to' must be spaces/... or an email")
        space = await self._credentials.get(to.lower(), DM_KIND)
        if space is None:
            raise UnknownRecipient(to)
        return space
