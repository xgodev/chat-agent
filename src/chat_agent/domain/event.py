"""Reads the Google Chat interaction event into what the bot needs to answer."""

from dataclasses import dataclass
from typing import Any

DIRECT_MESSAGE = "DIRECT_MESSAGE"


class InvalidEvent(Exception):
    """A MESSAGE event without the space, thread or sender the bot needs."""


@dataclass(frozen=True)
class Attachment:
    """A file attached to the message.

    `resource` is the media resource of an uploaded file (Chat API `media.download`);
    `drive_file` the id of a Google Drive file, which the bot cannot read (that needs
    a Drive scope the app does not have).
    """

    name: str
    content_type: str
    resource: str | None
    drive_file: str | None


@dataclass(frozen=True)
class ChatRequest:
    """A user message: where to reply, which slash command (without `/`), and the question.

    `user` is the sender's email; `direct` is true in a 1:1 conversation with the bot.
    `thread` is where the answer goes; `None` in a 1:1 conversation outside a thread,
    so the answer is a message of its own instead of a reply hidden in a thread.
    """

    space: str
    thread: str | None
    command: str | None
    question: str
    user: str
    direct: bool
    attachments: tuple[Attachment, ...] = ()


def parse_event(event: dict[str, Any]) -> ChatRequest | None:
    """Return the request of a MESSAGE event, `None` for any other event type."""
    if event.get("type") != "MESSAGE":
        return None
    message: dict[str, Any] = event.get("message") or {}
    space_info: dict[str, Any] = event.get("space") or {}
    space = space_info.get("name")
    thread = (message.get("thread") or {}).get("name")
    user = (event.get("user") or {}).get("email")
    if not space or not thread or not user:
        raise InvalidEvent(
            "MESSAGE event without space.name, message.thread.name or user.email"
        )
    command, question = _command_and_question(message)
    direct = space_info.get("spaceType") == DIRECT_MESSAGE
    return ChatRequest(
        space=space,
        thread=thread if message.get("threadReply") or not direct else None,
        command=command,
        question=question,
        user=str(user),
        direct=direct,
        attachments=tuple(_attachment(item) for item in message.get("attachment", [])),
    )


def _attachment(item: dict[str, Any]) -> Attachment:
    resource = (item.get("attachmentDataRef") or {}).get("resourceName")
    drive_file = (item.get("driveDataRef") or {}).get("driveFileId")
    return Attachment(
        name=str(item.get("contentName", "")),
        content_type=str(item.get("contentType", "")),
        resource=str(resource) if resource else None,
        drive_file=str(drive_file) if drive_file else None,
    )


def _command_and_question(message: dict[str, Any]) -> tuple[str | None, str]:
    """The slash command and the text after it.

    Chat marks a command picked from its menu with a SLASH_COMMAND annotation; one
    typed or pasted as plain text (`/token claude ...`) comes without it, so a text
    starting with `/` counts as a command too.
    """
    text = str(message.get("argumentText", "")).strip()
    for annotation in message.get("annotations", []):
        if annotation.get("type") == "SLASH_COMMAND":
            return str(annotation["slashCommand"]["commandName"]).lstrip("/"), text
    if text.startswith("/"):
        name, *rest = text[1:].split(maxsplit=1) or [""]
        return name, rest[0] if rest else ""
    return None, text
