"""What the bot does with a user message."""

import logging
import re
import uuid
from collections.abc import Awaitable, Callable, Mapping, Sequence
from dataclasses import dataclass, replace
from datetime import UTC, datetime, timedelta
from pathlib import PurePosixPath

from chat_agent.domain.command import Command, CommandCatalog
from chat_agent.domain.credential import TOKEN_COMMAND, CredentialKind
from chat_agent.domain.event import Attachment, ChatRequest
from chat_agent.domain.ia import (
    DEFAULT_IA,
    IA_COMMAND,
    IA_KIND,
    IAS,
    Ia,
    ia_help,
    pick_ia,
)
from chat_agent.domain.model import MODEL_COMMAND, MODEL_KIND, help_text, owner, pick
from chat_agent.domain.ports import (
    FILES_FOLDER,
    REQUESTER_ENV,
    Agent,
    AgentError,
    Authorizer,
    ConversationError,
    Conversations,
    CredentialError,
    Credentials,
    ImageError,
    Images,
    Login,
    LoginError,
    Media,
    MediaError,
    Outbox,
    PluginError,
    Plugins,
    Replier,
    Session,
)

logger = logging.getLogger(__name__)

NEW_COMMAND = "new"
SYNC_COMMAND = "sync"
NO_SYNC = "I do not refresh the marketplace here: it is fixed in this install."
USAGE = (
    "Send me your question in plain text (in a space, mention me with @)."
    f" /{TOKEN_COMMAND} explains how to add your tokens; /{IA_COMMAND} switches the AI"
    f" (claude or gemini); /{MODEL_COMMAND} switches the model. I remember the"
    " subject: in a space, while it is the same thread; in private, until 30 min"
    f" without a message or until you send /{NEW_COMMAND}."
)
NO_COMMANDS = (
    f"I have no other commands, only /{TOKEN_COMMAND}, /{IA_COMMAND},"
    f" /{MODEL_COMMAND}, /{NEW_COMMAND} and /{SYNC_COMMAND}."
    f" {USAGE}"
)
CLOSED = "Subject closed: the next question starts from scratch."
THREAD_SUBJECT = (
    "Here the subject is the thread: to start from scratch, ask outside of it."
)
DIRECT_SUBJECT = "direct"
"""The subject of a direct message outside a thread."""
DIRECT_IDLE = timedelta(minutes=30)
"""A direct message subject closes after this long without a saved answer."""


def utc_now() -> datetime:
    """The current time, timezone-aware."""
    return datetime.now(UTC)


OWN_ACCOUNT = "I answer with your own account, never with a shared one."
PRIVATE_ONLY = (
    "I only set up tokens in private, never in a space with other people: message"
    " me directly and I will show you the steps there."
)
NOT_PASTED = "{name} is not pasted: authorize it through the link."
NO_OAUTH = "I cannot connect {name} in this install."
LEAKED = "The token you sent is visible in the space: revoke it and make a new one."
ONLY_FILES = "Read the attached files and say, briefly, what they hold."
FILES_LIST = (
    "\n\nFiles attached to the message (read them with Read; paths relative to the"
    " current folder): "
)
DRIVE_UNSUPPORTED = (
    "I did not read {names}: I cannot open Google Drive files yet. Upload the file"
    " to the conversation instead."
)
NO_MEDIA = "this mode does not download attachments"
IA_CREDENTIALS = tuple(ia.credential for ia in IAS.values())
"""The keys of every AI: without any of them, the bot teaches all."""
FILE_FAILED = "I could not deliver the file {name}."
PASTE_CODE = (
    "Click the button, sign in and authorize. The page shows a code: copy it and"
    " paste it here, in a private message to me."
)
USE_IA = re.compile(r"use\s+(\w+)", re.IGNORECASE)
""""Use Claude" written in the private chat, the label of the login button, works as
`/ia claude`."""
LOGIN_CODES = {
    # What each login page shows (adapters/ia_login.py): Claude `<code>#<state>`,
    # Google an authorization code starting with `4/`.
    "claude": re.compile(r"[\w.~-]+#[\w.~-]+"),
    "gemini": re.compile(r"4/[\w.~-]+"),
}


@dataclass(frozen=True)
class Reply:
    """The immediate reply to Chat, plus the slow work that answers later.

    With a followup, the door posts `text` as a message and hands its name to the
    followup, which replaces that same message with the answer.
    """

    text: str
    followup: Callable[[str], Awaitable[None]] | None = None
    buttons: tuple[tuple[str, str], ...] = ()
    """`(label, link)` buttons shown under `text` (the AI logins)."""


class BotService:
    """Acknowledges at once (Chat waits ~30s) and answers through the agent afterwards.

    Users ask in free text. `/token <kind> <value>`, sent in a direct message, saves
    the user's own credentials: there is no shared account. `/model <name>` saves the
    model the user's answers run on (the command's model until they pick one).
    Whenever a credential is missing, the bot teaches step by step how to make it, but
    only in a direct message: in a space it never asks for nor teaches a token (nor
    posts a login link), it asks to be called in private. The kinds are the AI logins
    and the tenant's `tokens`; `oauth` ones (granted through a browser link) exist
    only with an `authorizer`.
    Files uploaded with the message are downloaded through `media` and handed to the
    agent; Google Drive files are not readable, and the answer says so.

    With `conversations`, each question continues the session of its subject: the
    Chat thread, or in a direct message outside a thread the `direct` subject, which
    closes after `DIRECT_IDLE` or with `/new`. The subject is per user, so nobody
    resumes someone else's conversation in a shared thread.

    `/sync` refreshes `plugins` (the marketplace) now instead of waiting for the next
    periodic refresh; without `plugins` the marketplace is fixed and it says so.
    """

    def __init__(
        self,
        catalog: CommandCatalog,
        agent: Agent,
        replier: Replier,
        credentials: Credentials,
        media: Media | None = None,
        conversations: Conversations | None = None,
        now: Callable[[], datetime] = utc_now,
        images: Images | None = None,
        logins: Mapping[str, Login] | None = None,
        plugins: Plugins | None = None,
        outbox: Outbox | None = None,
        authorizer: Authorizer | None = None,
    ) -> None:
        self._authorizer = authorizer
        self._command = catalog.single()
        self._outbox = outbox
        self._plugins = plugins
        self._logins = dict(logins or {})
        self._images = images
        self._media = media
        self._agent = agent
        self._replier = replier
        self._credentials = credentials
        self._conversations = conversations
        self._now = now
        self._kinds = self._command.kinds()
        self._optional = tuple(
            name
            for name in self._command.optional_credentials
            if authorizer is not None or self._kinds[name].oauth is None
        )

    async def receive(self, request: ChatRequest) -> Reply:
        """Decide the immediate reply and, when there is slow work, the followup.

        The user's credentials are read here, so a first contact gets the greeting and
        the steps to save them at once, instead of an acknowledgement.
        """
        if request.command == NEW_COMMAND:
            return await self._close(request)
        if request.command == SYNC_COMMAND:
            return self._sync()
        if request.command not in (None, TOKEN_COMMAND, IA_COMMAND, MODEL_COMMAND):
            return Reply(NO_COMMANDS)
        pasted = self._login_code(request.question) if request.direct else None
        if request.command is None and pasted is not None:
            return self._login(request, *pasted)
        use = USE_IA.fullmatch(request.question.strip()) if request.direct else None
        if request.command is None and use is not None and pick_ia(use[1]):
            request = replace(request, command=IA_COMMAND, question=use[1])
        try:
            if request.command == TOKEN_COMMAND:
                return await self._token(request)
            if request.command == IA_COMMAND:
                return await self._ia(request)
            if request.command == MODEL_COMMAND:
                return await self._model(request)
            ia = await self._user_ia(request.user)
            command = await self._user_command(request.user, ia or IAS[DEFAULT_IA])
            keys = IA_CREDENTIALS if ia is None else (ia.credential,)
            env, missing, context = await self._lookup(request, keys)
            if missing:
                if not request.direct:
                    return Reply(_welcome_in_space(missing))
                return await self._welcome(request.user, missing)
        except CredentialError as error:
            logger.exception("credential lookup failed")
            return Reply(f"I could not read your credentials: {error}")
        uploads = [item for item in request.attachments if item.resource]
        unreadable = [item for item in request.attachments if not item.resource]
        if not request.question and not uploads:
            return Reply(_drive_note(unreadable) if unreadable else USAGE)
        return Reply("...", self._answer(request, command, env, context))

    async def _sent(self, space: str) -> list[str]:
        """What the bot posted in `space` outside an answer since the last question."""
        if self._outbox is None:
            return []
        try:
            return await self._outbox.take(space)
        except ConversationError:
            # The question goes on without it; the log tells what was lost.
            logger.exception("outbox read failed space=%s", space)
            return []

    def _answer(
        self,
        request: ChatRequest,
        command: Command,
        env: dict[str, str],
        context: str,
    ) -> Callable[[str], Awaitable[None]]:
        uploads = [item for item in request.attachments if item.resource]
        unreadable = [item for item in request.attachments if not item.resource]

        async def answer(message: str) -> None:
            files = await self._download(message, uploads)
            question = request.question or ONLY_FILES
            if files:
                question += FILES_LIST + ", ".join(
                    f"{FILES_FOLDER}/{name}" for name in files
                )
            session = await self._session(request, command.ia)
            sent = await self._sent(request.space)
            try:
                reply = await self._agent.ask(
                    command, question, env, _with_sent(context, sent), files, session
                )
            except AgentError as error:
                logger.exception("agent failed")
                await self._replier.update(message, f"I could not answer: {error}")
                raise
            text = reply.text
            if unreadable:
                text += "\n\n" + _drive_note(unreadable)
            buttons, failed = await self._links(request.user, reply.files)
            if failed:
                text += "\n\n" + "\n".join(failed)
            links = await self._publish(request.user, reply.images)
            await self._replier.update(message, text, links, buttons)
            if self._conversations is not None and reply.session is not None:
                try:
                    await self._conversations.save(
                        request.user, _subject(request), reply.session
                    )
                except ConversationError:
                    # The answer is already posted; the next question starts anew.
                    logger.exception("history save failed")

        return answer

    async def _publish(self, user: str, images: tuple[bytes, ...]) -> list[str]:
        """Links to the answer's images; none without a store or when one fails (the
        text answer still goes out)."""
        if self._images is None:
            return []
        try:
            return [await self._images.publish(user, png) for png in images]
        except ImageError:
            logger.exception("image publish failed")
            return []

    async def _links(
        self, user: str, files: Mapping[str, bytes]
    ) -> tuple[list[tuple[str, str]], list[str]]:
        """The `(name, link)` of each file that went out, and a line for each that
        could not."""
        links: list[tuple[str, str]] = []
        lines: list[str] = []
        for name, content in files.items():
            try:
                if self._images is None:
                    raise ImageError("no store")
                url = await self._images.publish_file(user, name, content)
            except ImageError:
                logger.exception("file publish failed")
                lines.append(FILE_FAILED.format(name=name))
            else:
                links.append((name, url))
        return links, lines

    async def _download(
        self, message: str, uploads: list[Attachment]
    ) -> dict[str, bytes]:
        """Content of each uploaded file by a safe, unique file name.

        A failed download replaces `message` with the reason and raises, instead of
        answering without the file.
        """
        files: dict[str, bytes] = {}
        for name, item in zip(_file_names(uploads), uploads, strict=True):
            try:
                if self._media is None or item.resource is None:
                    raise MediaError(NO_MEDIA)
                files[name] = await self._media.download(item.resource)
            except MediaError as error:
                logger.exception("attachment download failed")
                await self._replier.update(
                    message, f"I could not download the attachment {item.name}: {error}"
                )
                raise
        return files

    async def _session(self, request: ChatRequest, ia: str) -> Session | None:
        """The session the question continues: the saved one of its subject, or a new
        one on `ia` when there is none, it could not be read, it ran on another AI
        (which cannot resume it), or the direct message subject sat idle too long.
        `None` without a store: nothing is kept."""
        if self._conversations is None:
            return None
        subject = _subject(request)
        try:
            saved = await self._conversations.load(request.user, subject)
        except ConversationError:
            # Answering without the history beats not answering.
            logger.exception("history load failed")
            saved = None
        idle = saved is not None and self._now() - saved.updated > DIRECT_IDLE
        if (
            saved is None
            or saved.session.ia != ia
            or (subject == DIRECT_SUBJECT and idle)
        ):
            return Session(str(uuid.uuid4()), ia=ia)
        return saved.session

    def _sync(self) -> Reply:
        """`/sync`: refresh the marketplace now and say which commit is loaded."""
        plugins = self._plugins
        if plugins is None:
            return Reply(NO_SYNC)

        async def sync(message: str) -> None:
            try:
                commit = await plugins.refresh()
            except PluginError as error:
                logger.exception("marketplace sync failed")
                await self._replier.update(
                    message, f"I could not refresh the marketplace: {error}"
                )
                raise
            await self._replier.update(message, f"Marketplace updated: {commit[:8]}.")

        return Reply("Refreshing the marketplace...", sync)

    async def _close(self, request: ChatRequest) -> Reply:
        """`/new`: a thread is its own subject; in a direct message, forget it."""
        if request.thread is not None:
            return Reply(THREAD_SUBJECT)
        if self._conversations is not None:
            try:
                await self._conversations.drop(request.user, DIRECT_SUBJECT)
            except ConversationError as error:
                logger.exception("history drop failed")
                return Reply(f"I could not close the subject: {error}")
        return Reply(CLOSED)

    async def _lookup(
        self, request: ChatRequest, keys: Sequence[str]
    ) -> tuple[dict[str, str], list[str], str]:
        """The user's saved credentials as env vars, the required kinds still missing
        (`keys`, the AI ones, then the command's), and the agent context: what the
        saved optional ones allow and how to teach the missing ones, so the agent asks
        for a credential only when the question needs it.
        """
        env: dict[str, str] = {REQUESTER_ENV: request.user}
        missing: list[str] = []
        for name in (*keys, *self._command.credentials):
            token = await self._credentials.get(request.user, name)
            if token is None:
                missing.append(name)
            else:
                env.update(_credential_env(self._kinds[name], token, request.user))
        uses: list[str] = []
        absent: list[str] = []
        for name in self._optional:
            token = await self._credentials.get(request.user, name)
            if token is None:
                absent.append(name)
            else:
                env.update(_credential_env(self._kinds[name], token, request.user))
                credential = self._kinds[name]
                uses.append(
                    credential.use or f"{credential.env}: the person's {name} token."
                )
        if not request.direct:
            # A guide posted here would be seen by everyone.
            return env, missing, _context(uses, absent, "", private=False)
        guides, _ = await self._guides(request.user, absent)
        return env, missing, _context(uses, absent, guides)

    async def _token(self, request: ChatRequest) -> Reply:
        # A pasted token may come broken across lines; tokens have no spaces.
        name, *pieces = request.question.split() or [""]
        token = "".join(pieces)
        if not request.direct:
            # Never teach nor ask for a token where other people read it.
            return Reply(f"{LEAKED} {PRIVATE_ONLY}" if token else PRIVATE_ONLY)
        if name not in self._kinds:
            return await self._token_help(request.user)
        if self._kinds[name].oauth is not None:
            if self._authorizer is None:
                return Reply(NO_OAUTH.format(name=name))
            guide, _ = await self._guides(request.user, (name,))
            return Reply(
                f"{NOT_PASTED.format(name=name)}\n\n{guide}" if token else guide
            )
        if not token:
            guide, buttons = await self._guides(request.user, (name,))
            return Reply(guide, buttons=buttons)
        pasted = self._login_code(token)
        if pasted is not None and pasted[0] == name:
            return self._login(request, name, token)
        problem = self._kinds[name].check(token)
        if problem is not None:
            guide, buttons = await self._guides(request.user, (name,))
            return Reply(
                f"I did not save your {name} token: {problem}\n\n" + guide,
                buttons=buttons,
            )

        async def save(message: str) -> None:
            try:
                await self._credentials.save(request.user, name, token)
            except CredentialError as error:
                logger.exception("credential save failed")
                await self._replier.update(
                    message, f"I could not save your {name} token: {error}"
                )
                raise
            await self._replier.update(message, f"Your {name} token is saved. {USAGE}")

        return Reply(f"Saving your {name} token...", save)

    async def _user_ia(self, user: str) -> Ia | None:
        """The AI `user` picked with `/ia`; without one, the first AI whose key they
        saved (Claude before Gemini); `None` when they have no AI key at all."""
        saved = pick_ia(await self._credentials.get(user, IA_KIND) or "")
        if saved is not None:
            return saved
        for ia in IAS.values():
            if await self._credentials.get(user, ia.credential) is not None:
                return ia
        return None

    async def _user_model(self, user: str, ia: Ia) -> str | None:
        """The model `user` picked with `/model`, if it is one of `ia`."""
        saved = await self._credentials.get(user, MODEL_KIND)
        return saved if saved in ia.models else None

    async def _user_command(self, user: str, ia: Ia) -> Command:
        """The command on `ia`, with the model `user` picked for it or its default."""
        model = await self._user_model(user, ia) or self._command.models[ia.name]
        return replace(self._command, ia=ia.name, model=model)

    async def _ia(self, request: ChatRequest) -> Reply:
        """`/ia <name>` saves the user's AI, only when they saved its key (else it
        teaches the key); without a known name, shows it."""
        ia = pick_ia(request.question)
        if ia is None:
            saved = pick_ia(await self._credentials.get(request.user, IA_KIND) or "")
            current = saved or await self._user_ia(request.user) or IAS[DEFAULT_IA]
            return Reply(ia_help(current, saved is None))
        name = ia.name
        if not await self._credentials.get(request.user, ia.credential):
            if not request.direct:
                return Reply(
                    f"To use {name}, first add the {ia.credential} token."
                    f" {PRIVATE_ONLY}"
                )
            guide, buttons = await self._guides(request.user, (ia.credential,))
            return Reply(f"To use {name}, first add:\n\n{guide}", buttons=buttons)

        async def save(message: str) -> None:
            try:
                await self._credentials.save(request.user, IA_KIND, name)
            except CredentialError as error:
                logger.exception("ia save failed")
                await self._replier.update(message, f"I could not save the AI: {error}")
                raise
            await self._replier.update(message, f"Done: I answer you with {name}.")

        return Reply(f"Saving the AI {name}...", save)

    async def _model(self, request: ChatRequest) -> Reply:
        """`/model <name>` saves the user's model among the models of their AI; a model
        of another AI is not saved, and without a known name it shows the current one."""
        ia = await self._user_ia(request.user) or IAS[DEFAULT_IA]
        model = pick(request.question, ia)
        if model is None:
            other = owner(request.question)
            if other is not None:
                name = request.question.strip().lower()
                return Reply(
                    f"{name} belongs to {other.name}: send /{IA_COMMAND} {other.name}"
                    " first."
                )
            saved = await self._user_model(request.user, ia)
            current = saved or self._command.models[ia.name]
            return Reply(help_text(current, saved is None, ia))

        async def save(message: str) -> None:
            try:
                await self._credentials.save(request.user, MODEL_KIND, model)
            except CredentialError as error:
                logger.exception("model save failed")
                await self._replier.update(
                    message, f"I could not save the model: {error}"
                )
                raise
            await self._replier.update(message, f"Done: I answer you with {model}.")

        return Reply(f"Saving the model {model}...", save)

    async def _token_help(self, user: str) -> Reply:
        """Only the AI login buttons, no text; the other tokens are taught by
        `/token <name>`."""
        _, buttons = await self._guides(user, IA_CREDENTIALS)
        return Reply("", buttons=buttons)

    async def _welcome(self, user: str, names: list[str]) -> Reply:
        guides, buttons = await self._guides(user, tuple(names))
        return Reply(
            f"Hi! {OWN_ACCOUNT} Before I answer, you still need to add:\n\n" + guides,
            buttons=buttons,
        )

    async def _guides(
        self, user: str, names: Sequence[str]
    ) -> tuple[str, tuple[tuple[str, str], ...]]:
        """Steps of each kind and the login buttons. A kind with a login is one line
        and a button, with one closing line on the code for all of them; an `oauth`
        one ends with a link made for `user`."""
        guides: list[str] = []
        buttons: list[tuple[str, str]] = []
        for name in names:
            login = self._logins.get(name)
            if login is not None:
                buttons.append((self._kinds[name].button, await login.link(user)))
                guides.append(self._kinds[name].login_guide())
                continue
            link = ""
            if self._kinds[name].oauth is not None and self._authorizer is not None:
                link = await self._authorizer.link(user, name)
            guides.append(self._kinds[name].guide(link))
        if buttons:
            logins = len(buttons)
            guides.insert(logins, PASTE_CODE)
            guides[:logins] = ["\n".join(guides[:logins])]
        return "\n\n".join(guides), tuple(buttons)

    def _login_code(self, text: str) -> tuple[str, str] | None:
        """`(ia, code)` when `text` is the code a login page showed."""
        code = text.strip()
        for name, pattern in LOGIN_CODES.items():
            if name in self._logins and pattern.fullmatch(code):
                return name, code
        return None

    def _login(self, request: ChatRequest, name: str, code: str) -> Reply:
        """Trade the pasted `code` for the `name` login, save it and answer with it
        from now on."""
        login = self._logins[name]

        async def save(message: str) -> None:
            try:
                token = await login.exchange(request.user, code)
                await self._credentials.save(request.user, name, token)
                await self._credentials.save(request.user, IA_KIND, name)
            except LoginError as error:
                guide, buttons = await self._guides(request.user, (name,))
                await self._replier.update(
                    message,
                    f"I did not sign in to {name}: {error}.\n\n{guide}",
                    buttons=buttons,
                )
                return
            except CredentialError as error:
                logger.exception("login failed")
                await self._replier.update(
                    message, f"I could not sign in to {name}: {error}"
                )
                raise
            await self._replier.update(
                message, f"Done: {name} is connected. Send your question."
            )

        return Reply(f"Signing in to {name}...", save)


def _subject(request: ChatRequest) -> str:
    return request.thread or DIRECT_SUBJECT


def _welcome_in_space(names: list[str]) -> str:
    return (
        f"Hi! {OWN_ACCOUNT} Before I answer, you still need to add:"
        f" {', '.join(names)}. {PRIVATE_ONLY}"
    )


def _with_sent(context: str, sent: list[str]) -> str:
    if not sent:
        return context
    told = (
        "Messages you sent in this conversation since the last answer"
        " (the person may be replying to them):\n"
        + "\n".join(f"- {text}" for text in sent)
    )
    return "\n\n".join(part for part in (context, told) if part)


def _context(
    uses: list[str], absent: list[str], guides: str, private: bool = True
) -> str:
    parts: list[str] = []
    if uses:
        parts.append(
            "The person's credentials:\n" + "\n".join(f"- {use}" for use in uses)
        )
    if absent and not private:
        parts.append(
            f"The person has not added yet: {', '.join(absent)}. This conversation"
            " is in a space with other people: never ask for nor teach a token here."
            " If the question needs one of them, do not try without it nor answer"
            " from memory: answer only with this sentence, copied as is: "
            + PRIVATE_ONLY
        )
    elif absent:
        parts.append(
            f"The person has not added yet: {', '.join(absent)}. If the question needs"
            " one of them, do not try without it nor answer from memory: answer only"
            " with its steps, copied as they are below.\n\n" + guides
        )
    return "\n\n".join(parts)


def _file_names(items: list[Attachment]) -> list[str]:
    """File names for `items` that stay inside the files folder and never repeat."""
    names: list[str] = []
    for index, item in enumerate(items, start=1):
        name = PurePosixPath(item.name.replace("\\", "/")).name.strip()
        if name in ("", ".", ".."):
            name = f"attachment-{index}"
        if name in names:
            name = f"{index}-{name}"
        names.append(name)
    return names


def _drive_note(items: list[Attachment]) -> str:
    return DRIVE_UNSUPPORTED.format(
        names=", ".join(item.name or "the attachment" for item in items)
    )


def _credential_env(
    credential: CredentialKind, token: str, user: str
) -> dict[str, str]:
    """The env vars one saved credential gives a question: the token, plus the
    asking user's email when the kind's API logs in with email + token."""
    env = {credential.env: token}
    if credential.email_env:
        env[credential.email_env] = user
    return env
