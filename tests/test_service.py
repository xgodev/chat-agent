import uuid
from collections.abc import Mapping, Sequence
from dataclasses import dataclass, field
from datetime import UTC, datetime, timedelta

import pytest

from chat_agent.adapters.local import MemoryOutbox
from chat_agent.domain.command import Command, CommandCatalog
from chat_agent.domain.credential import CredentialKind, OAuthServer, builtins
from chat_agent.domain.event import Attachment, ChatRequest
from chat_agent.domain.ports import (
    AgentError,
    Answer,
    ConversationError,
    CredentialError,
    ImageError,
    LoginError,
    MediaError,
    PluginError,
    Saved,
    Session,
)
from chat_agent.domain.service import (
    CLOSED,
    DRIVE_UNSUPPORTED,
    FILE_FAILED,
    LEAKED,
    NO_COMMANDS,
    NO_MEDIA,
    NO_OAUTH,
    NO_SYNC,
    NOT_PASTED,
    ONLY_FILES,
    PRIVATE_ONLY,
    THREAD_SUBJECT,
    USAGE,
    BotService,
    Reply,
    utc_now,
)
from tests.conftest import DOCS, USER
from tests.test_plugins import FakePlugins

CLAUDE_GUIDE = (
    "*Claude token (answers use your own Claude subscription)*\n"
    "1. Install Claude Code on your computer (Windows, Mac or Linux):"
    " https://claude.com/claude-code\n"
    "2. Open the terminal (on Windows, PowerShell; on Mac, the Terminal app) and"
    " run: `claude setup-token`\n"
    "3. The browser opens: sign in with your Claude account and authorize.\n"
    "4. Back in the terminal, copy the token it shows (it starts with sk-ant-oat"
    " and lasts 1 year).\n"
    "5. Here, in a private message to me, send /token claude followed by the"
    " token, like this: `/token claude sk-ant-oat...`"
)
GEMINI_GUIDE = builtins()["gemini"].guide()  # its text is pinned in test_ia
GEMINI_LOGIN = '{"refresh_token": "r-ana"}'
IA_GUIDES = CLAUDE_GUIDE + "\n\n" + GEMINI_GUIDE
GITLAB = CredentialKind(
    name="gitlab",
    env="GITLAB_TOKEN",
    title="GitLab token",
    steps=("Create a personal access token in GitLab.",),
    sample="glpat-",
)
TRACKER = CredentialKind(
    name="tracker",
    env="TRACKER_TOKEN",
    title="Tracker token",
    steps=("Create an API token in the tracker.",),
    sample="tt-",
    use="TRACKER_TOKEN: opens tickets as the person.",
    email_env="TRACKER_EMAIL",
)
TOKENS = {kind.name: kind for kind in (GITLAB, TRACKER)}
GITLAB_GUIDE = (
    "*GitLab token*\n"
    "1. Create a personal access token in GitLab.\n"
    "2. Here, in a private message to me, send /token gitlab followed by the"
    " token, like this: `/token gitlab glpat-...`"
)
OWN = "I answer with your own account, never with a shared one."
MISSING = f"Hi! {OWN} Before I answer, you still need to add:\n\n"
MESSAGE = "spaces/AAA/messages/B1"


@dataclass
class FakeAgent:
    answer: str = "billing is the hub"
    fail: bool = False
    calls: list[tuple[Command, str, dict[str, str]]] = field(default_factory=list)
    contexts: list[str] = field(default_factory=list)
    files: list[dict[str, bytes]] = field(default_factory=list)
    sessions: list[Session | None] = field(default_factory=list)
    keeps: bool = True
    images: tuple[bytes, ...] = ()
    made: dict[str, bytes] = field(default_factory=dict)

    async def ask(
        self,
        command: Command,
        question: str,
        env: Mapping[str, str],
        context: str,
        files: Mapping[str, bytes] | None = None,
        session: Session | None = None,
    ) -> Answer:
        self.calls.append((command, question, dict(env)))
        self.contexts.append(context)
        self.files.append(dict(files or {}))
        self.sessions.append(session)
        if self.fail:
            raise AgentError("no credit")
        if session is None or not self.keeps:
            return Answer(self.answer, images=self.images, files=self.made)
        return Answer(
            self.answer, Session(session.id, b"conversation", session.ia), self.images
        )


NOW = datetime(2026, 11, 26, 12, 0, tzinfo=UTC)
THREAD = "spaces/AAA/threads/T1"


@dataclass
class FakeConversations:
    saved: dict[tuple[str, str], Saved] = field(default_factory=dict)
    fail_load: bool = False
    fail_save: bool = False
    dropped: list[tuple[str, str]] = field(default_factory=list)

    async def load(self, user: str, subject: str) -> Saved | None:
        if self.fail_load:
            raise ConversationError("GCS: HTTP 503")
        return self.saved.get((user, subject))

    async def save(self, user: str, subject: str, session: Session) -> None:
        if self.fail_save:
            raise ConversationError("GCS: HTTP 503")
        self.saved[(user, subject)] = Saved(session, NOW)

    async def drop(self, user: str, subject: str) -> None:
        if self.fail_save:
            raise ConversationError("GCS: HTTP 503")
        self.dropped.append((user, subject))
        self.saved.pop((user, subject), None)


@dataclass
class FakeReplier:
    posts: list[tuple[str, str | None, str]] = field(default_factory=list)
    buttons: list[list[tuple[str, str]]] = field(default_factory=list)
    updates: list[tuple[str, str]] = field(default_factory=list)
    images: list[list[str]] = field(default_factory=list)
    files: list[list[tuple[str, str]]] = field(default_factory=list)

    async def post(
        self,
        space: str,
        thread: str | None,
        text: str,
        buttons: Sequence[tuple[str, str]] = (),
    ) -> str:
        self.buttons.append(list(buttons))
        self.posts.append((space, thread, text))
        return MESSAGE

    async def update(
        self,
        message: str,
        text: str,
        images: Sequence[str] = (),
        files: Sequence[tuple[str, str]] = (),
        buttons: Sequence[tuple[str, str]] = (),
    ) -> None:
        self.updates.append((message, text))
        self.images.append(list(images))
        self.files.append(list(files))
        if buttons:
            self.buttons.append(list(buttons))


@dataclass
class FakeImages:
    fail: bool = False
    published: list[tuple[str, bytes]] = field(default_factory=list)

    async def publish(self, user: str, png: bytes) -> str:
        if self.fail:
            raise ImageError("GCS: HTTP 403")
        self.published.append((user, png))
        return f"https://img/{len(self.published)}.png"

    async def publish_file(self, user: str, name: str, content: bytes) -> str:
        if self.fail:
            raise ImageError("GCS: HTTP 403")
        self.published.append((user, content))
        return f"https://arq/{name}"


@dataclass
class FakeCredentials:
    tokens: dict[tuple[str, str], str] = field(
        default_factory=lambda: {(USER, "claude"): "sk-ana"}
    )
    fail: bool = False

    async def get(self, user: str, kind: str) -> str | None:
        if self.fail:
            raise CredentialError("Secret Manager: HTTP 403")
        return self.tokens.get((user, kind))

    async def save(self, user: str, kind: str, token: str) -> None:
        if self.fail:
            raise CredentialError("Secret Manager: HTTP 403")
        self.tokens[(user, kind)] = token


def request(
    command: str | None = None,
    question: str = "what is billing?",
    direct: bool = False,
    attachments: tuple[Attachment, ...] = (),
    thread: str | None = THREAD,
) -> ChatRequest:
    return ChatRequest(
        space="spaces/AAA",
        thread=thread,
        command=command,
        question=question,
        user=USER,
        direct=direct,
        attachments=attachments,
    )


@dataclass
class FakeMedia:
    contents: dict[str, bytes] = field(
        default_factory=lambda: {"spaces/AAA/attachments/R1": b"%PDF-1.4 sales"}
    )
    fail: bool = False
    downloads: list[str] = field(default_factory=list)

    async def download(self, resource: str) -> bytes:
        self.downloads.append(resource)
        if self.fail:
            raise MediaError("Chat API: HTTP 403")
        return self.contents[resource]


def service(
    catalog: CommandCatalog,
    agent: FakeAgent | None = None,
    credentials: FakeCredentials | None = None,
    media: FakeMedia | None = None,
    conversations: FakeConversations | None = None,
    images: FakeImages | None = None,
    logins: dict[str, "FakeLogin"] | None = None,
    plugins: FakePlugins | None = None,
    authorizer: "FakeAuthorizer | None" = None,
) -> tuple[BotService, FakeAgent, FakeReplier]:
    fake_agent = agent or FakeAgent()
    replier = FakeReplier()
    bot = BotService(
        catalog,
        fake_agent,
        replier,
        credentials or FakeCredentials(),
        media=media,
        conversations=conversations,
        now=lambda: NOW,
        images=images,
        logins=logins,
        plugins=plugins,
        authorizer=authorizer,
    )
    return bot, fake_agent, replier


def tenant(**fields: object) -> CommandCatalog:
    """The docs command with the tenant's `TOKENS` and `fields` on top."""
    return CommandCatalog((Command(**{**DOCS.__dict__, "tokens": TOKENS, **fields}),))


def infra_catalog() -> CommandCatalog:
    return tenant(credentials=("gitlab",))


async def test_free_text_acknowledges_and_turns_that_message_into_the_answer(
    catalog: CommandCatalog,
) -> None:
    bot, agent, replier = service(catalog)
    reply = await bot.receive(request())
    assert reply.text == "..."
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert agent.calls == [
        (
            DOCS,
            "what is billing?",
            {"CHAT_AGENT_REQUESTER": USER, "CLAUDE_CODE_OAUTH_TOKEN": "sk-ana"},
        )
    ]
    assert replier.updates == [(MESSAGE, "billing is the hub")]
    assert replier.posts == []
    assert agent.sessions == [None]


async def test_sync_refreshes_the_marketplace_now(catalog: CommandCatalog) -> None:
    plugins = FakePlugins(commit="0123456789abcdef")
    bot, agent, replier = service(catalog, plugins=plugins)
    reply = await bot.receive(request(command="sync", question=""))
    assert reply.text == "Refreshing the marketplace..."
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert plugins.refreshes == 1
    assert replier.updates == [(MESSAGE, "Marketplace updated: 01234567.")]
    assert agent.calls == []


async def test_sync_failure_is_said_and_raised(catalog: CommandCatalog) -> None:
    plugins = FakePlugins(failures=[True])
    bot, _, replier = service(catalog, plugins=plugins)
    reply = await bot.receive(request(command="sync", question=""))
    assert reply.followup is not None
    with pytest.raises(PluginError, match="GitLab: 401"):
        await reply.followup(MESSAGE)
    assert replier.updates == [
        (MESSAGE, "I could not refresh the marketplace: GitLab: 401")
    ]


async def test_sync_without_a_marketplace_source_says_so(
    catalog: CommandCatalog,
) -> None:
    bot, _, _ = service(catalog)
    reply = await bot.receive(request(command="sync", question=""))
    assert reply == Reply(NO_SYNC)


@pytest.mark.parametrize("command", ["docs", "atualizar"])
async def test_old_slash_commands_point_to_free_text(
    catalog: CommandCatalog, command: str
) -> None:
    bot, agent, _ = service(catalog)
    reply = await bot.receive(request(command=command))
    assert reply.text == NO_COMMANDS
    assert reply.followup is None
    assert agent.calls == []


async def test_empty_message_explains_usage_when_set_up(
    catalog: CommandCatalog,
) -> None:
    bot, agent, _ = service(catalog)
    reply = await bot.receive(request(question=""))
    assert reply == Reply(USAGE)
    assert agent.calls == []


@pytest.mark.parametrize("question", ["", "hi", "what is billing?"])
async def test_first_contact_greets_and_teaches_the_key_of_each_ia(
    catalog: CommandCatalog, question: str
) -> None:
    bot, agent, replier = service(catalog, credentials=FakeCredentials(tokens={}))
    reply = await bot.receive(request(question=question, direct=True))
    assert reply == Reply(MISSING + IA_GUIDES)
    assert agent.calls == []
    assert replier.posts == []


async def test_every_missing_token_is_taught_step_by_step() -> None:
    bot, _, _ = service(infra_catalog(), credentials=FakeCredentials(tokens={}))
    reply = await bot.receive(request(direct=True))
    assert reply == Reply(MISSING + IA_GUIDES + "\n\n" + GITLAB_GUIDE)


async def test_only_missing_tokens_are_taught() -> None:
    bot, agent, _ = service(infra_catalog())
    reply = await bot.receive(request(direct=True))
    assert reply == Reply(MISSING + GITLAB_GUIDE)
    assert agent.calls == []


async def test_answer_gets_every_token_it_needs_as_env() -> None:
    tokens = {(USER, "claude"): "sk-ana", (USER, "gitlab"): "glpat-ana"}
    bot, agent, _ = service(infra_catalog(), credentials=FakeCredentials(tokens=tokens))
    reply = await bot.receive(request())
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert agent.calls[0][2] == {
        "CHAT_AGENT_REQUESTER": USER,
        "CLAUDE_CODE_OAUTH_TOKEN": "sk-ana",
        "GITLAB_TOKEN": "glpat-ana",
    }


async def test_agent_failure_is_told_in_the_message_and_reraised(
    catalog: CommandCatalog,
) -> None:
    bot, _, replier = service(catalog, FakeAgent(fail=True))
    reply = await bot.receive(request())
    assert reply.followup is not None
    with pytest.raises(AgentError, match="no credit"):
        await reply.followup(MESSAGE)
    assert replier.updates == [(MESSAGE, "I could not answer: no credit")]


async def test_credential_lookup_failure_is_told_at_once(
    catalog: CommandCatalog,
) -> None:
    bot, agent, replier = service(catalog, credentials=FakeCredentials(fail=True))
    reply = await bot.receive(request())
    assert reply == Reply("I could not read your credentials: Secret Manager: HTTP 403")
    assert agent.calls == []
    assert replier.posts == []


async def test_token_in_direct_message_is_saved_for_the_sender() -> None:
    credentials = FakeCredentials(tokens={})
    bot, _, replier = service(optional_catalog(), credentials=credentials)
    reply = await bot.receive(
        request(command="token", question="gitlab  glpat-new ", direct=True)
    )
    assert reply.text == "Saving your gitlab token..."
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert credentials.tokens == {(USER, "gitlab"): "glpat-new"}
    assert replier.updates == [(MESSAGE, f"Your gitlab token is saved. {USAGE}")]


async def test_token_broken_across_lines_is_saved_joined(
    catalog: CommandCatalog,
) -> None:
    credentials = FakeCredentials(tokens={})
    bot, _, _ = service(catalog, credentials=credentials)
    reply = await bot.receive(
        request(
            command="token", question="\n claude\nsk-ant-oat01-ab\n cd", direct=True
        )
    )
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert credentials.tokens == {(USER, "claude"): "sk-ant-oat01-abcd"}


async def test_token_outside_direct_message_is_refused_and_sent_to_private(
    catalog: CommandCatalog,
) -> None:
    credentials = FakeCredentials(tokens={})
    bot, _, _ = service(catalog, credentials=credentials)
    reply = await bot.receive(request(command="token", question="claude sk-vazou"))
    assert reply == Reply(f"{LEAKED} {PRIVATE_ONLY}")
    assert credentials.tokens == {}


@pytest.mark.parametrize("question", ["", "claude", "tracker", "gitlab glpat-x"])
async def test_token_help_in_a_space_only_sends_to_private(question: str) -> None:
    bot, _, _ = service(optional_catalog())
    reply = await bot.receive(request(command="token", question=question))
    assert reply.text.endswith(PRIVATE_ONLY)
    assert "/token" not in reply.text


async def test_first_contact_in_a_space_sends_to_private_without_guides() -> None:
    bot, agent, _ = service(infra_catalog(), credentials=FakeCredentials(tokens={}))
    reply = await bot.receive(request())
    assert reply == Reply(
        f"Hi! {OWN} Before I answer, you still need to add:"
        f" claude, gemini, gitlab. {PRIVATE_ONLY}"
    )
    assert agent.calls == []


async def test_missing_optional_token_in_a_space_is_never_taught_there() -> None:
    bot, agent, _ = service(tenant(optional_credentials=("tracker",)))
    reply = await bot.receive(request())
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    context = agent.contexts[0]
    assert "The person has not added yet: tracker." in context
    assert "never ask for nor teach a token here" in context
    assert context.endswith(PRIVATE_ONLY)
    assert "/token tracker" not in context


@pytest.mark.parametrize("question", ["", "jira xyz", "sk-sem-tipo"])
async def test_token_without_kind_shows_only_the_ia_buttons(question: str) -> None:
    bot, _, _ = service(infra_catalog(), logins=logins())
    reply = await bot.receive(request(command="token", question=question, direct=True))
    assert reply == Reply("", buttons=LOGIN_BUTTONS)
    assert reply.followup is None


async def test_token_of_a_kind_without_value_teaches_only_that_kind() -> None:
    bot, _, _ = service(infra_catalog())
    reply = await bot.receive(request(command="token", question="gitlab", direct=True))
    assert reply == Reply(GITLAB_GUIDE)


async def test_token_save_failure_is_told_in_the_message_and_reraised(
    catalog: CommandCatalog,
) -> None:
    bot, _, replier = service(catalog, credentials=FakeCredentials(fail=True))
    reply = await bot.receive(
        request(command="token", question="claude sk-new", direct=True)
    )
    assert reply.followup is not None
    with pytest.raises(CredentialError, match="403"):
        await reply.followup(MESSAGE)
    assert replier.updates == [
        (MESSAGE, "I could not save your claude token: Secret Manager: HTTP 403")
    ]


def optional_catalog() -> CommandCatalog:
    return tenant(optional_credentials=("gitlab", "tracker"))


async def test_missing_optional_token_does_not_block_and_is_taught_by_the_agent() -> (
    None
):
    tokens = {(USER, "claude"): "sk-ana", (USER, "gitlab"): "glpat-ana"}
    bot, agent, _ = service(
        optional_catalog(), credentials=FakeCredentials(tokens=tokens)
    )
    reply = await bot.receive(request(direct=True))
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert agent.calls[0][2] == {
        "CHAT_AGENT_REQUESTER": USER,
        "CLAUDE_CODE_OAUTH_TOKEN": "sk-ana",
        "GITLAB_TOKEN": "glpat-ana",
    }
    context = agent.contexts[0]
    assert context.startswith(
        "The person's credentials:\n- GITLAB_TOKEN: the person's gitlab token."
    )
    assert "The person has not added yet: tracker." in context
    assert "Create an API token in the tracker." in context
    assert "/token tracker tt-..." in context


async def test_no_optional_tokens_means_no_context(catalog: CommandCatalog) -> None:
    bot, agent, _ = service(catalog)
    reply = await bot.receive(request())
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert agent.contexts == [""]


async def test_a_tenant_token_pasted_across_lines_is_saved_joined() -> None:
    credentials = FakeCredentials(tokens={})
    bot, _, _ = service(optional_catalog(), credentials=credentials)
    pasted = "tracker tt-0a1b\n2c3d"
    reply = await bot.receive(request(command="token", question=pasted, direct=True))
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert credentials.tokens[(USER, "tracker")] == "tt-0a1b2c3d"


PDF = Attachment(
    name="report.pdf",
    content_type="application/pdf",
    resource="spaces/AAA/attachments/R1",
    drive_file=None,
)
SHEET = Attachment(
    name="spreadsheet",
    content_type="application/vnd.google-apps.spreadsheet",
    resource=None,
    drive_file="D1",
)
PDF_LIST = (
    "\n\nFiles attached to the message (read them with Read; paths relative to"
    " the current folder): attachments/report.pdf"
)


async def test_uploaded_attachment_goes_to_the_agent_with_the_question(
    catalog: CommandCatalog,
) -> None:
    media = FakeMedia()
    bot, agent, replier = service(catalog, media=media)
    reply = await bot.receive(request(question="resume", attachments=(PDF,)))
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert media.downloads == ["spaces/AAA/attachments/R1"]
    assert agent.calls[0][1] == "resume" + PDF_LIST
    assert agent.files == [{"report.pdf": b"%PDF-1.4 sales"}]
    assert replier.updates == [(MESSAGE, "billing is the hub")]


async def test_message_with_only_an_attachment_is_answered_about_it(
    catalog: CommandCatalog,
) -> None:
    bot, agent, _ = service(catalog, media=FakeMedia())
    reply = await bot.receive(request(question="", attachments=(PDF,)))
    assert reply.text == "..."
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert agent.calls[0][1] == ONLY_FILES + PDF_LIST
    assert agent.files == [{"report.pdf": b"%PDF-1.4 sales"}]


async def test_only_a_drive_attachment_says_drive_is_not_supported(
    catalog: CommandCatalog,
) -> None:
    media = FakeMedia()
    bot, agent, _ = service(catalog, media=media)
    reply = await bot.receive(request(question="", attachments=(SHEET,)))
    assert reply == Reply(DRIVE_UNSUPPORTED.format(names="spreadsheet"))
    assert agent.calls == []
    assert media.downloads == []


async def test_drive_attachment_with_a_question_answers_and_warns(
    catalog: CommandCatalog,
) -> None:
    bot, agent, replier = service(catalog, media=FakeMedia())
    reply = await bot.receive(request(question="resume", attachments=(PDF, SHEET)))
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert agent.files == [{"report.pdf": b"%PDF-1.4 sales"}]
    assert replier.updates == [
        (
            MESSAGE,
            "billing is the hub\n\n" + DRIVE_UNSUPPORTED.format(names="spreadsheet"),
        )
    ]


async def test_failed_download_tells_the_user_instead_of_answering_without_it(
    catalog: CommandCatalog,
) -> None:
    bot, agent, replier = service(catalog, media=FakeMedia(fail=True))
    reply = await bot.receive(request(question="resume", attachments=(PDF,)))
    assert reply.followup is not None
    with pytest.raises(MediaError):
        await reply.followup(MESSAGE)
    assert agent.calls == []
    assert replier.updates == [
        (
            MESSAGE,
            "I could not download the attachment report.pdf: Chat API: HTTP 403",
        )
    ]


async def test_attachment_names_become_safe_and_unique_files(
    catalog: CommandCatalog,
) -> None:
    media = FakeMedia(
        contents={"r1": b"a", "r2": b"b", "r3": b"c"},
    )
    files = (
        Attachment("../../etc/passwd", "text/plain", "r1", None),
        Attachment("passwd", "text/plain", "r2", None),
        Attachment("", "image/png", "r3", None),
    )
    bot, agent, _ = service(catalog, media=media)
    reply = await bot.receive(request(question="ve", attachments=files))
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert agent.files == [{"passwd": b"a", "2-passwd": b"b", "attachment-3": b"c"}]


async def test_attachment_without_media_says_it_cannot_download(
    catalog: CommandCatalog,
) -> None:
    bot, agent, replier = service(catalog)
    reply = await bot.receive(request(question="", attachments=(PDF,)))
    assert reply.followup is not None
    with pytest.raises(MediaError):
        await reply.followup(MESSAGE)
    assert agent.calls == []
    assert replier.updates == [
        (MESSAGE, "I could not download the attachment report.pdf: " + NO_MEDIA)
    ]


async def answer(bot: BotService, chat: ChatRequest) -> None:
    reply = await bot.receive(chat)
    assert reply.followup is not None
    await reply.followup(MESSAGE)


async def test_a_thread_resumes_its_session_and_keeps_the_new_transcript(
    catalog: CommandCatalog,
) -> None:
    old = Saved(Session("s1", b"before"), NOW - timedelta(days=2))
    store = FakeConversations({(USER, THREAD): old})
    bot, agent, replier = service(catalog, conversations=store)
    await answer(bot, request(question="and in store 2?"))
    assert agent.sessions == [Session("s1", b"before")]
    assert store.saved[(USER, THREAD)].session == Session("s1", b"conversation")
    assert replier.updates == [(MESSAGE, "billing is the hub")]


async def test_the_first_question_of_a_subject_starts_a_new_session(
    catalog: CommandCatalog,
) -> None:
    store = FakeConversations()
    bot, agent, _ = service(catalog, conversations=store)
    await answer(bot, request())
    session = agent.sessions[0]
    assert session is not None
    assert session.transcript is None
    assert str(uuid.UUID(session.id)) == session.id
    assert store.saved[(USER, THREAD)].session == Session(session.id, b"conversation")


async def test_each_person_has_a_subject_of_their_own_in_the_same_thread(
    catalog: CommandCatalog,
) -> None:
    other = "bia@acme.example"
    old = Saved(Session("s1", b"before"), NOW)
    store = FakeConversations({(other, THREAD): old})
    bot, agent, _ = service(catalog, conversations=store)
    await answer(bot, request())
    session = agent.sessions[0]
    assert session is not None
    assert session.transcript is None


@pytest.mark.parametrize(
    ("idle", "resumed"),
    [(timedelta(minutes=29), True), (timedelta(minutes=31), False)],
)
async def test_direct_message_subject_closes_after_30_minutes_idle(
    catalog: CommandCatalog, idle: timedelta, resumed: bool
) -> None:
    old = Saved(Session("s1", b"before"), NOW - idle)
    store = FakeConversations({(USER, "direct"): old})
    bot, agent, _ = service(catalog, conversations=store)
    await answer(bot, request(direct=True, thread=None))
    session = agent.sessions[0]
    assert session is not None
    assert (session == Session("s1", b"before")) is resumed
    assert store.saved[(USER, "direct")].updated == NOW


async def test_novo_closes_the_direct_message_subject_without_the_agent(
    catalog: CommandCatalog,
) -> None:
    store = FakeConversations({(USER, "direct"): Saved(Session("s1", b"a"), NOW)})
    bot, agent, _ = service(
        catalog, credentials=FakeCredentials(tokens={}), conversations=store
    )
    reply = await bot.receive(request(command="new", direct=True, thread=None))
    assert reply == Reply(CLOSED)
    assert store.dropped == [(USER, "direct")]
    assert agent.calls == []


async def test_novo_in_a_thread_says_a_new_thread_is_a_new_subject(
    catalog: CommandCatalog,
) -> None:
    store = FakeConversations()
    bot, _, _ = service(catalog, conversations=store)
    assert await bot.receive(request(command="new")) == Reply(THREAD_SUBJECT)
    assert store.dropped == []


async def test_novo_without_history_just_confirms(catalog: CommandCatalog) -> None:
    bot, _, _ = service(catalog)
    reply = await bot.receive(request(command="new", direct=True, thread=None))
    assert reply == Reply(CLOSED)


async def test_novo_failure_is_told_at_once(catalog: CommandCatalog) -> None:
    bot, _, _ = service(catalog, conversations=FakeConversations(fail_save=True))
    reply = await bot.receive(request(command="new", direct=True, thread=None))
    assert reply == Reply("I could not close the subject: GCS: HTTP 503")


async def test_unreadable_history_starts_from_zero_and_still_answers(
    catalog: CommandCatalog, caplog: pytest.LogCaptureFixture
) -> None:
    bot, agent, replier = service(
        catalog, conversations=FakeConversations(fail_load=True)
    )
    await answer(bot, request())
    session = agent.sessions[0]
    assert session is not None
    assert session.transcript is None
    assert replier.updates == [(MESSAGE, "billing is the hub")]
    assert "history load failed" in caplog.text


async def test_unsaved_history_is_logged_and_the_answer_stays(
    catalog: CommandCatalog, caplog: pytest.LogCaptureFixture
) -> None:
    bot, _, replier = service(catalog, conversations=FakeConversations(fail_save=True))
    await answer(bot, request())
    assert replier.updates == [(MESSAGE, "billing is the hub")]
    assert "history save failed" in caplog.text


async def test_an_answer_without_transcript_saves_nothing(
    catalog: CommandCatalog,
) -> None:
    store = FakeConversations()
    bot, _, _ = service(catalog, FakeAgent(keeps=False), conversations=store)
    await answer(bot, request())
    assert store.saved == {}


def test_the_default_clock_is_utc() -> None:
    assert utc_now().tzinfo is UTC


@pytest.mark.parametrize("model", ["opus", "sonnet", "haiku"])
async def test_model_command_saves_the_users_choice_and_answers_with_it(
    catalog: CommandCatalog, model: str
) -> None:
    credentials = FakeCredentials()
    bot, agent, replier = service(catalog, credentials=credentials)
    reply = await bot.receive(request(command="model", question=f" {model.upper()} "))
    assert reply.text == f"Saving the model {model}..."
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert credentials.tokens[(USER, "model")] == model
    assert replier.updates == [(MESSAGE, f"Done: I answer you with {model}.")]
    answer = await bot.receive(request())
    assert answer.followup is not None
    await answer.followup(MESSAGE)
    assert agent.calls[-1][0] == Command(**{**DOCS.__dict__, "model": model})
    assert agent.calls[-1][2] == {
        "CHAT_AGENT_REQUESTER": USER,
        "CLAUDE_CODE_OAUTH_TOKEN": "sk-ana",
    }


async def test_model_command_without_a_known_model_shows_the_current_one(
    catalog: CommandCatalog,
) -> None:
    credentials = FakeCredentials()
    credentials.tokens[(USER, "model")] = "opus"
    bot, _, _ = service(catalog, credentials=credentials)
    for question in ("", "gpt"):
        reply = await bot.receive(request(command="model", question=question))
        assert reply.followup is None
        assert reply.text == (
            "Your model: opus. To switch, send /model and the name:"
            " opus, sonnet or haiku."
        )


async def test_model_command_shows_the_default_when_the_user_never_chose(
    catalog: CommandCatalog,
) -> None:
    bot, _, _ = service(catalog)
    reply = await bot.receive(request(command="model", question=""))
    assert reply.text == (
        f"Your model: {DOCS.model} (default). To switch, send /model and the name:"
        " opus, sonnet or haiku."
    )


async def test_model_command_reports_a_store_failure(
    catalog: CommandCatalog,
) -> None:
    credentials = FakeCredentials()
    bot, _, replier = service(catalog, credentials=credentials)
    reply = await bot.receive(request(command="model", question="opus"))
    assert reply.followup is not None
    credentials.fail = True
    with pytest.raises(CredentialError):
        await reply.followup(MESSAGE)
    assert replier.updates == [
        (MESSAGE, "I could not save the model: Secret Manager: HTTP 403")
    ]
    shown = await bot.receive(request(command="model", question=""))
    assert shown.text == ("I could not read your credentials: Secret Manager: HTTP 403")


async def test_ia_command_saves_the_choice() -> None:
    credentials = FakeCredentials()
    credentials.tokens[(USER, "gemini")] = '{"refresh_token": "r"}'
    bot, _, replier = service(CommandCatalog((DOCS,)), credentials=credentials)
    reply = await bot.receive(request(command="ia", question=" Gemini "))
    assert reply.text == "Saving the AI gemini..."
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert credentials.tokens[(USER, "ia")] == "gemini"
    assert replier.updates == [(MESSAGE, "Done: I answer you with gemini.")]


async def test_ia_command_without_a_known_ia_shows_the_current_one() -> None:
    credentials = FakeCredentials()
    bot, _, _ = service(CommandCatalog((DOCS,)), credentials=credentials)
    shown = await bot.receive(request(command="ia", question="chatgpt"))
    assert shown == Reply(
        "Your AI: claude (default). To switch, send /ia and the name: claude or gemini."
    )
    credentials.tokens[(USER, "ia")] = "gemini"
    shown = await bot.receive(request(command="ia", question=""))
    assert shown == Reply(
        "Your AI: gemini. To switch, send /ia and the name: claude or gemini."
    )


async def test_ia_without_its_key_is_not_saved_and_teaches_the_key() -> None:
    credentials = FakeCredentials()
    bot, _, _ = service(CommandCatalog((DOCS,)), credentials=credentials)
    reply = await bot.receive(request(command="ia", question="gemini", direct=True))
    assert reply.followup is None
    assert reply.text.startswith("To use gemini, first add:\n\n")
    assert "oauth_creds.json" in reply.text
    in_space = await bot.receive(request(command="ia", question="gemini"))
    assert in_space.followup is None
    assert in_space.text == (
        "To use gemini, first add the gemini token. I only set up tokens in private,"
        " never in a space with other people: message me directly and I will show"
        " you the steps there."
    )
    assert (USER, "ia") not in credentials.tokens


async def test_use_ia_written_in_private_is_the_ia_command() -> None:
    credentials = FakeCredentials()
    bot, agent, _ = service(CommandCatalog((DOCS,)), credentials=credentials)
    reply = await bot.receive(request(question=" Use  Gemini ", direct=True))
    assert reply.text.startswith("To use gemini, first add:\n\n")
    credentials.tokens[(USER, "gemini")] = '{"refresh_token": "r"}'
    reply = await bot.receive(request(question="use gemini", direct=True))
    assert reply.text == "Saving the AI gemini..."
    assert agent.calls == []


async def test_ia_command_reports_a_store_failure() -> None:
    credentials = FakeCredentials()
    credentials.tokens[(USER, "gemini")] = '{"refresh_token": "r"}'
    bot, _, replier = service(CommandCatalog((DOCS,)), credentials=credentials)
    reply = await bot.receive(request(command="ia", question="gemini"))
    assert reply.followup is not None
    credentials.fail = True
    with pytest.raises(CredentialError):
        await reply.followup(MESSAGE)
    assert replier.updates == [
        (MESSAGE, "I could not save the AI: Secret Manager: HTTP 403")
    ]


async def answered(bot: BotService) -> None:
    reply = await bot.receive(request())
    assert reply.followup is not None
    await reply.followup(MESSAGE)


async def test_without_ia_a_claude_token_answers_with_claude_and_its_saved_model() -> (
    None
):
    tokens = {(USER, "claude"): "sk-ana", (USER, "model"): "opus"}
    bot, agent, _ = service(
        CommandCatalog((DOCS,)), credentials=FakeCredentials(tokens=tokens)
    )
    await answered(bot)
    command = agent.calls[0][0]
    assert (command.ia, command.model) == ("claude", "opus")


async def test_only_a_gemini_key_answers_with_gemini_and_its_default_model() -> None:
    tokens = {(USER, "gemini"): GEMINI_LOGIN}
    bot, agent, _ = service(
        CommandCatalog((DOCS,)), credentials=FakeCredentials(tokens=tokens)
    )
    await answered(bot)
    command, _, env = agent.calls[0]
    assert (command.ia, command.model) == ("gemini", "flash")
    assert env == {
        "CHAT_AGENT_REQUESTER": USER,
        "CHAT_AGENT_GEMINI_CREDENTIALS": GEMINI_LOGIN,
    }


async def test_chosen_gemini_without_its_key_teaches_only_that_key() -> None:
    tokens = {(USER, "claude"): "sk-ana", (USER, "ia"): "gemini"}
    bot, agent, _ = service(
        CommandCatalog((DOCS,)), credentials=FakeCredentials(tokens=tokens)
    )
    reply = await bot.receive(request(direct=True))
    assert reply == Reply(MISSING + GEMINI_GUIDE)
    assert agent.calls == []


async def test_both_keys_and_gemini_chosen_send_only_the_gemini_key() -> None:
    tokens = {
        (USER, "claude"): "sk-ana",
        (USER, "gemini"): GEMINI_LOGIN,
        (USER, "ia"): "gemini",
    }
    bot, agent, _ = service(
        CommandCatalog((DOCS,)), credentials=FakeCredentials(tokens=tokens)
    )
    await answered(bot)
    assert "CLAUDE_CODE_OAUTH_TOKEN" not in agent.calls[0][2]


async def test_model_of_another_ia_is_not_saved() -> None:
    credentials = FakeCredentials()
    bot, _, _ = service(CommandCatalog((DOCS,)), credentials=credentials)
    reply = await bot.receive(request(command="model", question="flash"))
    assert reply == Reply("flash belongs to gemini: send /ia gemini first.")
    assert (USER, "model") not in credentials.tokens


async def test_model_command_on_gemini_saves_a_gemini_model() -> None:
    tokens = {(USER, "gemini"): GEMINI_LOGIN}
    credentials = FakeCredentials(tokens=tokens)
    bot, agent, _ = service(CommandCatalog((DOCS,)), credentials=credentials)
    shown = await bot.receive(request(command="model", question=""))
    assert shown.text == (
        "Your model: flash (default). To switch, send /model and the name:"
        " pro, flash or flash-lite."
    )
    reply = await bot.receive(request(command="model", question="pro"))
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    await answered(bot)
    assert agent.calls[0][0].model == "pro"


async def test_saved_model_of_another_ia_falls_back_to_the_default() -> None:
    tokens = {(USER, "gemini"): GEMINI_LOGIN, (USER, "model"): "opus"}
    bot, agent, _ = service(
        CommandCatalog((DOCS,)), credentials=FakeCredentials(tokens=tokens)
    )
    await answered(bot)
    assert agent.calls[0][0].model == "flash"


async def test_switching_ia_starts_the_subject_anew() -> None:
    old = Saved(Session("s1", b"x", ia="claude"), NOW)
    store = FakeConversations({(USER, THREAD): old})
    tokens = {(USER, "gemini"): GEMINI_LOGIN}
    bot, agent, _ = service(
        CommandCatalog((DOCS,)),
        credentials=FakeCredentials(tokens=tokens),
        conversations=store,
    )
    await answered(bot)
    session = agent.sessions[0]
    assert session is not None
    assert session.id != "s1"
    assert session.transcript is None
    assert session.ia == "gemini"
    assert store.saved[(USER, THREAD)].session.ia == "gemini"


async def test_images_the_agent_drew_go_to_the_store_and_into_the_answer(
    catalog: CommandCatalog,
) -> None:
    store = FakeImages()
    bot, _, replier = service(
        catalog, FakeAgent(images=(b"png1", b"png2")), images=store
    )
    reply = await bot.receive(request())
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert store.published == [(USER, b"png1"), (USER, b"png2")]
    assert replier.updates == [(MESSAGE, "billing is the hub")]
    assert replier.images == [["https://img/1.png", "https://img/2.png"]]


async def test_images_that_cannot_be_published_leave_the_text_answer(
    catalog: CommandCatalog, caplog: pytest.LogCaptureFixture
) -> None:
    bot, _, replier = service(
        catalog, FakeAgent(images=(b"png1",)), images=FakeImages(fail=True)
    )
    reply = await bot.receive(request())
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert replier.updates == [(MESSAGE, "billing is the hub")]
    assert replier.images == [[]]
    assert "image publish failed" in caplog.text


async def test_without_a_store_images_are_dropped(catalog: CommandCatalog) -> None:
    bot, _, replier = service(catalog, FakeAgent(images=(b"png1",)))
    reply = await bot.receive(request())
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert replier.images == [[]]


async def test_files_the_agent_made_go_to_the_store_and_out_as_buttons_not_text(
    catalog: CommandCatalog,
) -> None:
    store = FakeImages()
    agent = FakeAgent(made={"price.pdf": b"%PDF", "lista.csv": b"a;b"})
    bot, _, replier = service(catalog, agent, images=store)
    reply = await bot.receive(request())
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert store.published == [(USER, b"%PDF"), (USER, b"a;b")]
    assert replier.updates == [(MESSAGE, "billing is the hub")]
    assert replier.files == [
        [("price.pdf", "https://arq/price.pdf"), ("lista.csv", "https://arq/lista.csv")]
    ]


async def test_a_file_that_cannot_go_out_is_told_in_the_text(
    catalog: CommandCatalog, caplog: pytest.LogCaptureFixture
) -> None:
    for store in (FakeImages(fail=True), None):
        bot, _, replier = service(
            catalog, FakeAgent(made={"price.pdf": b"%PDF"}), images=store
        )
        reply = await bot.receive(request())
        assert reply.followup is not None
        await reply.followup(MESSAGE)
        assert replier.updates == [
            (MESSAGE, "billing is the hub\n\n" + FILE_FAILED.format(name="price.pdf"))
        ]
    assert "file publish failed" in caplog.text


@dataclass
class FakeLogin:
    name: str
    fail: Exception | None = None
    codes: list[str] = field(default_factory=list)

    async def link(self, user: str) -> str:
        return f"https://login/{self.name}?para={user}"

    async def exchange(self, user: str, code: str) -> str:
        self.codes.append(code)
        if self.fail is not None:
            raise self.fail
        return f"token-{self.name}"


def logins(fail: Exception | None = None) -> dict[str, FakeLogin]:
    return {name: FakeLogin(name, fail) for name in ("claude", "gemini")}


LOGIN_TEXT = (
    "*Use Claude*: sign in with your Claude account (it needs a Claude"
    " subscription).\n*Use Gemini*: sign in with your company Google account."
    "\n\nClick the button, sign in and authorize. The page shows a code: copy it"
    " and paste it here, in a private message to me."
)
LOGIN_BUTTONS = (
    ("Use Claude", f"https://login/claude?para={USER}"),
    ("Use Gemini", f"https://login/gemini?para={USER}"),
)


async def test_first_contact_shows_a_button_per_ia(catalog: CommandCatalog) -> None:
    bot, _, _ = service(
        catalog, credentials=FakeCredentials(tokens={}), logins=logins()
    )
    reply = await bot.receive(request(question="hi", direct=True))
    assert reply == Reply(MISSING + LOGIN_TEXT, buttons=LOGIN_BUTTONS)


async def test_login_buttons_come_before_the_other_guides() -> None:
    bot, _, _ = service(
        infra_catalog(), credentials=FakeCredentials(tokens={}), logins=logins()
    )
    reply = await bot.receive(request(direct=True))
    assert reply.text == MISSING + LOGIN_TEXT + "\n\n" + GITLAB_GUIDE


@pytest.mark.parametrize(
    ("code", "ia"), [("abc-1#st_2", "claude"), (" 4/0AbC-d_e \n", "gemini")]
)
async def test_pasted_code_logs_in_and_answers_with_that_ia(
    catalog: CommandCatalog, code: str, ia: str
) -> None:
    credentials = FakeCredentials(tokens={})
    found = logins()
    bot, agent, replier = service(catalog, credentials=credentials, logins=found)
    reply = await bot.receive(request(question=code, direct=True))
    assert reply.text == f"Signing in to {ia}..."
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert found[ia].codes == [code.strip()]
    assert credentials.tokens == {(USER, ia): f"token-{ia}", (USER, "ia"): ia}
    assert replier.updates == [
        (MESSAGE, f"Done: {ia} is connected. Send your question.")
    ]
    assert agent.calls == []


async def test_code_after_token_command_logs_in_too(catalog: CommandCatalog) -> None:
    credentials = FakeCredentials(tokens={})
    bot, _, _ = service(catalog, credentials=credentials, logins=logins())
    reply = await bot.receive(request("token", "gemini 4/0Ab", direct=True))
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert credentials.tokens[(USER, "gemini")] == "token-gemini"


async def test_code_in_a_space_is_not_a_login(catalog: CommandCatalog) -> None:
    bot, _, _ = service(catalog, logins=logins())
    reply = await bot.receive(request(question="4/0Ab"))
    assert reply.text == "..."


async def test_refused_code_tells_why_and_shows_the_button_again(
    catalog: CommandCatalog,
) -> None:
    bot, _, replier = service(
        catalog,
        credentials=FakeCredentials(tokens={}),
        logins=logins(LoginError("the link expired")),
    )
    reply = await bot.receive(request(question="4/0Ab", direct=True))
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert replier.updates[0][1].startswith(
        "I did not sign in to gemini: the link expired."
    )
    assert replier.buttons == [[LOGIN_BUTTONS[1]]]


async def test_login_failure_is_told_and_reraised(catalog: CommandCatalog) -> None:
    bot, _, replier = service(
        catalog, logins=logins(CredentialError("login gemini: HTTP 503"))
    )
    reply = await bot.receive(request(question="4/0Ab", direct=True))
    assert reply.followup is not None
    with pytest.raises(CredentialError):
        await reply.followup(MESSAGE)
    assert replier.updates == [
        (MESSAGE, "I could not sign in to gemini: login gemini: HTTP 503")
    ]


async def test_wrong_value_after_token_shows_the_login_button(
    catalog: CommandCatalog,
) -> None:
    bot, _, _ = service(catalog, logins=logins())
    reply = await bot.receive(request("token", "gemini hi", direct=True))
    assert reply.buttons == (LOGIN_BUTTONS[1],)


async def test_tenant_token_reaches_the_agent_with_the_requester_email() -> None:
    credentials = FakeCredentials(tokens={(USER, "claude"): "sk-ana"})
    bot, agent, _ = service(
        tenant(optional_credentials=("tracker",)), credentials=credentials
    )
    reply = await bot.receive(request(direct=True))
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert "The person has not added yet: tracker." in agent.contexts[0]
    reply = await bot.receive(
        request(command="token", question="tracker tt-0a1b", direct=True)
    )
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert credentials.tokens[(USER, "tracker")] == "tt-0a1b"
    reply = await bot.receive(request(direct=True))
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    env = agent.calls[-1][2]
    assert env["TRACKER_TOKEN"] == "tt-0a1b"
    assert env["TRACKER_EMAIL"] == USER
    assert "TRACKER_TOKEN: opens tickets as the person." in agent.contexts[-1]
    assert "has not added yet: tracker" not in agent.contexts[-1]


async def test_what_the_bot_sent_in_the_chat_is_in_the_context_of_the_next_question(
    catalog: CommandCatalog,
) -> None:
    outbox = MemoryOutbox()
    await outbox.add("spaces/AAA", "I learned what you asked: orders by email")
    agent = FakeAgent()
    bot = BotService(
        catalog, agent, FakeReplier(), FakeCredentials(), now=lambda: NOW, outbox=outbox
    )
    for _ in range(2):
        reply = await bot.receive(request(question="I did not get that message"))
        assert reply.followup is not None
        await reply.followup(MESSAGE)
    assert "I learned what you asked: orders by email" in agent.contexts[0]
    assert agent.contexts[0].startswith("Messages you sent in this conversation")
    assert "pedidos por email" not in agent.contexts[1]


async def test_a_failing_outbox_never_stops_the_answer(
    catalog: CommandCatalog, caplog: pytest.LogCaptureFixture
) -> None:
    agent = FakeAgent()
    bot = BotService(
        catalog,
        agent,
        FakeReplier(),
        FakeCredentials(),
        now=lambda: NOW,
        outbox=FailingOutbox(),
    )
    reply = await bot.receive(request())
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert len(agent.calls) == 1
    assert "outbox read failed space=spaces/AAA" in caplog.text


class FailingOutbox:
    async def add(self, space: str, text: str) -> None:
        raise ConversationError("GCS: HTTP 503")

    async def take(self, space: str) -> list[str]:
        raise ConversationError("GCS: HTTP 503")


METRICS = CredentialKind(
    name="metrics",
    env="CHAT_AGENT_OAUTH_METRICS",
    title="Metrics login",
    steps=("You need a metrics account.",),
    sample="",
    use="The metrics MCP server is connected with the person's account.",
    oauth=OAuthServer(
        mcp_url="https://mcp.example.com/mcp",
        authorize="https://mcp.example.com/authorize",
        token="https://mcp.example.com/token",
        register="https://mcp.example.com/register",
    ),
)
METRICS_LINK = f"https://mcp.example.com/authorize?for={USER}"
METRICS_GUIDE = (
    "*Metrics login*\n"
    "1. You need a metrics account.\n"
    "2. Open this link (only yours, valid for 1 hour) and authorize: " + METRICS_LINK
)


@dataclass
class FakeAuthorizer:
    fail: bool = False
    links: list[tuple[str, str]] = field(default_factory=list)

    async def link(self, user: str, kind: str) -> str:
        if self.fail:
            raise CredentialError("metrics client registration: HTTP 503")
        self.links.append((user, kind))
        return METRICS_LINK


def metrics_catalog() -> CommandCatalog:
    return tenant(
        tokens={**TOKENS, "metrics": METRICS}, optional_credentials=("metrics",)
    )


async def test_missing_oauth_token_gives_the_agent_a_link_made_for_the_user() -> None:
    authorizer = FakeAuthorizer()
    bot, agent, _ = service(metrics_catalog(), authorizer=authorizer)
    reply = await bot.receive(request(direct=True))
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    context = agent.contexts[0]
    assert "The person has not added yet: metrics." in context
    assert METRICS_GUIDE in context
    assert "/token metrics" not in context
    assert authorizer.links == [(USER, "metrics")]


async def test_missing_oauth_token_in_a_space_never_shows_the_link() -> None:
    bot, agent, _ = service(metrics_catalog(), authorizer=FakeAuthorizer(fail=True))
    reply = await bot.receive(request())
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert "The person has not added yet: metrics." in agent.contexts[0]
    assert METRICS_LINK not in agent.contexts[0]


async def test_saved_oauth_token_reaches_the_agent_with_its_use() -> None:
    tokens = {(USER, "claude"): "sk-ana", (USER, "metrics"): "at-ana"}
    bot, agent, _ = service(
        metrics_catalog(),
        credentials=FakeCredentials(tokens=tokens),
        authorizer=FakeAuthorizer(),
    )
    reply = await bot.receive(request())
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert agent.calls[0][2]["CHAT_AGENT_OAUTH_METRICS"] == "at-ana"
    assert METRICS.use in agent.contexts[0]


async def test_oauth_token_is_off_without_an_authorizer() -> None:
    bot, agent, _ = service(metrics_catalog())
    reply = await bot.receive(request())
    assert reply.followup is not None
    await reply.followup(MESSAGE)
    assert agent.contexts == [""]
    token = await bot.receive(request(command="token", question="metrics", direct=True))
    assert token == Reply(NO_OAUTH.format(name="metrics"))


@pytest.mark.parametrize(
    ("question", "text"),
    [
        ("metrics", METRICS_GUIDE),
        ("metrics at-x", NOT_PASTED.format(name="metrics") + "\n\n" + METRICS_GUIDE),
    ],
)
async def test_oauth_token_is_authorized_through_the_link_never_pasted(
    question: str, text: str
) -> None:
    credentials = FakeCredentials()
    bot, _, _ = service(
        metrics_catalog(), credentials=credentials, authorizer=FakeAuthorizer()
    )
    reply = await bot.receive(request(command="token", question=question, direct=True))
    assert reply == Reply(text)
    assert (USER, "metrics") not in credentials.tokens
