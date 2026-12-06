"""Adapters to run the bot on a laptop, without Google credentials."""

import logging
from collections.abc import Callable, Sequence
from datetime import datetime
from pathlib import Path

from chat_agent.domain.ports import Saved, Session
from chat_agent.domain.service import utc_now

logger = logging.getLogger(__name__)


class AcceptAnyVerifier:
    """Accepts every request (local mode only)."""

    def verify(self, authorization: str | None) -> None:
        """Accept the request whatever the header says."""


class LogReplier:
    """Writes the answer to the log instead of posting it to Chat."""

    async def post(
        self,
        space: str,
        thread: str | None,
        text: str,
        buttons: Sequence[tuple[str, str]] = (),
    ) -> str:
        """Log `text` and its buttons with the thread it would go to; name a fake
        message."""
        logger.info("%s: %s %s", thread, text, list(buttons))
        return f"{space}/messages/local"

    async def update(
        self,
        message: str,
        text: str,
        images: Sequence[str] = (),
        files: Sequence[tuple[str, str]] = (),
        buttons: Sequence[tuple[str, str]] = (),
    ) -> None:
        """Log the new text of `message`, its image links, files and buttons."""
        logger.info(
            "%s: %s %s %s %s", message, text, list(images), list(files), list(buttons)
        )


class FixedPlugins:
    """A marketplace checkout the developer keeps up to date by hand."""

    def __init__(self, root: Path) -> None:
        self._root = root

    def root(self) -> Path:
        """The checkout folder."""
        return self._root

    async def refresh(self) -> str:
        """Nothing to download; name the folder in use."""
        return f"local folder {self._root}"


class MemoryCredentials:
    """User logins kept in memory (local mode only; lost on restart)."""

    def __init__(self) -> None:
        self._tokens: dict[tuple[str, str], str] = {}

    async def get(self, user: str, kind: str) -> str | None:
        """`kind` token saved for `user` in this process, if any."""
        return self._tokens.get((user, kind))

    async def save(self, user: str, kind: str, token: str) -> None:
        """Keep `token` for `user` until the process ends."""
        self._tokens[(user, kind)] = token


class MemoryOutbox:
    """Messages posted outside an answer, kept in memory (local mode only)."""

    def __init__(self) -> None:
        self._sent: dict[str, list[str]] = {}

    async def add(self, space: str, text: str) -> None:
        """Keep `text` for the next question in `space`."""
        self._sent.setdefault(space, []).append(text)

    async def take(self, space: str) -> list[str]:
        """What was kept for `space`, and forget it."""
        return self._sent.pop(space, [])


class MemoryConversations:
    """Subjects kept in memory (local mode only; lost on restart)."""

    def __init__(self, now: Callable[[], datetime] = utc_now) -> None:
        self._now = now
        self._saved: dict[tuple[str, str], Saved] = {}

    async def load(self, user: str, subject: str) -> Saved | None:
        """`subject` of `user` saved in this process, if any."""
        return self._saved.get((user, subject))

    async def save(self, user: str, subject: str, session: Session) -> None:
        """Keep `session` as `subject`, stamped with the current time."""
        self._saved[(user, subject)] = Saved(session, self._now())

    async def drop(self, user: str, subject: str) -> None:
        """Forget `subject`."""
        self._saved.pop((user, subject), None)
