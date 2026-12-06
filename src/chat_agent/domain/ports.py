"""Contracts the domain depends on; adapters implement them."""

from collections.abc import Mapping, Sequence
from dataclasses import dataclass, field
from datetime import datetime
from pathlib import Path
from typing import Protocol

from chat_agent.domain.command import Command
from chat_agent.domain.ia import DEFAULT_IA

FILES_FOLDER = "attachments"
"""Folder, inside the agent's working folder, where the attached files land."""


REQUESTER_ENV = "CHAT_AGENT_REQUESTER"
"""Env var with the asking user's email; the agent adapter takes it out before the CLI."""


class AgentError(Exception):
    """The agent could not produce an answer."""


@dataclass(frozen=True)
class Session:
    """The agent session of one subject: its id, the CLI transcript (JSONL) so far
    (`None` before its first answer) and the AI it runs on, since one AI cannot
    resume another's transcript."""

    id: str
    transcript: bytes | None = None
    ia: str = DEFAULT_IA


@dataclass(frozen=True)
class Answer:
    """The answer text and, when the question ran in a session, that session with the
    transcript that now includes this question. `images` are the PNGs (charts,
    diagrams) the agent drew for the answer; `files` the other files it made (PDF,
    spreadsheet), by name."""

    text: str
    session: Session | None = None
    images: tuple[bytes, ...] = ()
    files: Mapping[str, bytes] = field(default_factory=dict)


class Agent(Protocol):
    """Answers a question with the plugin and settings of a command."""

    async def ask(
        self,
        command: Command,
        question: str,
        env: Mapping[str, str],
        context: str,
        files: Mapping[str, bytes] | None = None,
        session: Session | None = None,
    ) -> Answer:
        """Answer with the asking user's own credentials, given as env vars.

        `context` goes after the command's system prompt: which credentials the user
        has and how to teach the missing ones. `files` (name -> content) are the files
        attached to the message; the agent finds them in `attachments/` of its folder.
        With a `session`, the question continues it (or starts it, when it has no
        transcript yet); without one, nothing is kept.

        Raise `AgentError` when there is no answer.
        """
        ...


class ConversationError(Exception):
    """The store of subjects could not be read or written."""


@dataclass(frozen=True)
class Saved:
    """A subject's session as stored, with when it was last saved."""

    session: Session
    updated: datetime


class Conversations(Protocol):
    """Each user's subjects (a Chat thread, or `direct`), kept between questions."""

    async def load(self, user: str, subject: str) -> Saved | None:
        """`subject` of `user`, `None` if never saved; raise `ConversationError`."""
        ...

    async def save(self, user: str, subject: str, session: Session) -> None:
        """Store `session` (with its transcript) as `subject`; raise `ConversationError`."""
        ...

    async def drop(self, user: str, subject: str) -> None:
        """Forget `subject`, saved or not; raise `ConversationError`."""
        ...


class Outbox(Protocol):
    """Messages the bot posted in a chat outside an answer (webhook, a message sent on
    someone's behalf, a notice), kept until the next question there reads them."""

    async def add(self, space: str, text: str) -> None:
        """Keep `text` as posted in `space`; raise `ConversationError`."""
        ...

    async def take(self, space: str) -> list[str]:
        """What was kept for `space`, oldest first, and forget it; raise
        `ConversationError`."""
        ...


class Replier(Protocol):
    """Posts and edits the bot's own Google Chat messages."""

    async def post(
        self,
        space: str,
        thread: str | None,
        text: str,
        buttons: Sequence[tuple[str, str]] = (),
    ) -> str:
        """Post `text` in `thread` of `space` (a new message when `None`), with a
        button per `(label, link)` of `buttons` under it.

        Return the message name; raise on failure.
        """
        ...

    async def update(
        self,
        message: str,
        text: str,
        images: Sequence[str] = (),
        files: Sequence[tuple[str, str]] = (),
        buttons: Sequence[tuple[str, str]] = (),
    ) -> None:
        """Replace the text of `message`, posted by `post`, showing `images` (HTTPS
        links), a button per `(name, link)` of `files` and one per `(label, link)` of
        `buttons` under it; raise on failure."""
        ...


class ImageError(Exception):
    """An image or file of the answer could not be published."""


class Images(Protocol):
    """Where the answer's images and files go so Chat can reach them by link."""

    async def publish(self, user: str, png: bytes) -> str:
        """Store `png` for `user` and return an HTTPS link; raise `ImageError`."""
        ...

    async def publish_file(self, user: str, name: str, content: bytes) -> str:
        """Store the file `name` for `user` and return an HTTPS link; raise
        `ImageError`."""
        ...


class MediaError(Exception):
    """A file attached to a Chat message could not be downloaded."""


class Media(Protocol):
    """Downloads the files attached to Chat messages."""

    async def download(self, resource: str) -> bytes:
        """Content of the attachment media `resource`; raise `MediaError` on failure."""
        ...


class PluginError(Exception):
    """The marketplace could not be fetched."""


class Plugins(Protocol):
    """The local copy of the marketplace the agent reads skills from."""

    def root(self) -> Path:
        """Folder of the version loaded now; a later refresh never changes its contents."""
        ...

    async def refresh(self) -> str:
        """Load the latest version and return its commit; raise `PluginError` on failure."""
        ...


class CredentialError(Exception):
    """The store of user logins could not be read or written."""


class Credentials(Protocol):
    """Each user's tokens, keyed by Chat email and credential kind (`claude`, `gitlab`)."""

    async def get(self, user: str, kind: str) -> str | None:
        """`kind` token of `user`, `None` if never saved; raise `CredentialError` on failure."""
        ...

    async def save(self, user: str, kind: str, token: str) -> None:
        """Store `token` as the `kind` credential of `user`; raise `CredentialError`."""
        ...


class Authorizer(Protocol):
    """Makes the browser link with which a user grants an `oauth` credential."""

    async def link(self, user: str, kind: str) -> str:
        """Authorization link of the `kind` credential only `user` can complete;
        raise `CredentialError`."""
        ...


class LoginError(Exception):
    """A pasted login code was not accepted; the message is said to the user."""


class Login(Protocol):
    """Logs a user into an AI with a link and the code its page shows."""

    async def link(self, user: str) -> str:
        """Login link of `user`; raise `CredentialError`."""
        ...

    async def exchange(self, user: str, code: str) -> str:
        """The credential to save from the pasted `code`; raise `LoginError` when it
        is refused, `CredentialError` when the provider or the store fails."""
        ...
