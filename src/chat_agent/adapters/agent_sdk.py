"""`Agent` on the Claude Agent SDK, loading every plugin of the tenant's marketplace."""

import dataclasses
import logging
import os
import shutil
import stat
import tempfile
from collections.abc import AsyncIterator, Callable, Iterator, Mapping
from contextlib import contextmanager
from dataclasses import dataclass
from pathlib import Path
from typing import Any

from claude_agent_sdk import (
    ClaudeAgentOptions,
    ClaudeSDKError,
    McpServerConfig,
    ResultMessage,
    query,
)

from chat_agent.adapters.chat_tools import SERVER as CHAT_SERVER
from chat_agent.adapters.chat_tools import chat_server
from chat_agent.adapters.docs_index import SERVER as DOCS_SERVER
from chat_agent.adapters.docs_index import Searcher, docs_server
from chat_agent.adapters.gitlab_issues import SERVER as LEARNING_SERVER
from chat_agent.adapters.gitlab_issues import GitLabIssues, learning_server
from chat_agent.adapters.marketplace import (
    plugin_mcp_tools,
    plugin_origins,
    plugin_paths,
)
from chat_agent.adapters.mcp_oauth import oauth_tokens
from chat_agent.agent_session import ATTACHMENTS_ENV, INSTRUCTIONS_FILE_ENV, OUTPUT_ENV
from chat_agent.domain.command import Command
from chat_agent.domain.ports import (
    REQUESTER_ENV,
    AgentError,
    Answer,
    PluginError,
    Plugins,
    Session,
)
from chat_agent.domain.webhook import Webhook

Query = Callable[..., AsyncIterator[Any]]
Produced = tuple[tuple[bytes, ...], dict[str, bytes]]
"""The PNGs and the other files the agent made."""

logger = logging.getLogger(__name__)

NO_SESSION_PERSISTENCE = "no-session-persistence"
"""CLI flag that keeps the transcript out of `~/.claude/projects/` (one file a question)."""

SESSION_DIR_ENV = "CHAT_AGENT_SESSION_DIR"
SESSION_ID_ENV = "CHAT_AGENT_SESSION_ID"
INCOMING = "incoming.jsonl"
"""Handoff file with the saved transcript, written by the bot for the agent user."""
OUTGOING = "outgoing.jsonl"
"""Handoff file with the transcript after the question, written by the agent user."""
HANDOFF_MODE = 0o1733
"""Others may create files and open known names, not list; only owners delete."""
INCOMING_MODE = 0o644
MAX_IMAGES = 4
MAX_IMAGE_BYTES = 5 * 1024 * 1024
"""Bigger PNGs stay out of the answer (a chart is far smaller)."""
MAX_FILE_BYTES = 20 * 1024 * 1024
"""A bigger file (PDF, spreadsheet) stays out: the bot holds it in memory."""


@dataclass(frozen=True)
class _Result:
    text: str
    session_id: str


class SdkAgent:
    """Runs one fresh Agent SDK session per question.

    `plugins` holds the copy of the tenant's marketplace; every plugin listed in its
    `.claude-plugin/marketplace.json` is loaded. The root is read once per question, so a
    refresh in the middle does not change the files this session sees. `cli` is what
    the SDK starts as the Claude CLI: the `chat-agent-session` script (`agent_session`),
    behind the image's wrapper that switches to the `agent` user, which cannot reach the
    pod's account; it creates the question's folder and credential files itself. Only
    the user settings of the CLI config are loaded (where `CliPlugins` installs the
    plugins the tenant's ones depend on, without which the CLI turns them off) and the
    project ones (the bot's `CLAUDE.md`, which `agent_session` puts in the question's
    folder), and only
    the command's tools exist. `browser`, when set, is the command that starts the
    headless browser's MCP server (Playwright, image's `browser-mcp`); it becomes the
    `browser` server of every question. `issues`, when set, becomes the `learn`
    server: the bot's own GitLab token opens the issues, in this process. `docs`, when
    set, becomes the `docs` server (`search_docs`), also in this process; the search
    runs in the indexer. `chat`, when
    set, becomes the `chat` server (`send_message`, signed with who asked).

    Without a session the CLI saves no transcript. With one, the transcript goes
    through a handoff folder the bot creates (`agent_session` places it where the CLI
    resumes from and hands the new one back), since the agent user reads neither the
    bot's files nor the bucket.
    """

    def __init__(
        self,
        plugins: Plugins,
        cli: Path,
        run_query: Query = query,
        browser: Path | None = None,
        issues: GitLabIssues | None = None,
        docs: Searcher | None = None,
        chat: Webhook | None = None,
    ) -> None:
        self._plugins = plugins
        self._chat = chat
        self._docs = docs
        self._cli = cli
        self._query = run_query
        self._browser = browser
        self._issues = issues
        self._origins: dict[Path, list[str]] = {}

    def _browser_server(
        self, command: Command, root: Path, paths: list[Path]
    ) -> McpServerConfig | None:
        """The `browser` MCP, allowed only on the tenant's sites and the plugins' sites.

        The tenant's sites (`allowed_sites`) are always open, whatever the plugins
        mention; a host without scheme is a Playwright glob (`*://host/**`). The
        plugins' origins are read once per marketplace commit (`root` never changes).
        """
        if self._browser is None:
            return None
        if root not in self._origins:
            self._origins[root] = plugin_origins(paths)
        origins = [*command.allowed_sites, *self._origins[root]]
        return {
            "type": "stdio",
            "command": str(self._browser),
            "args": ["--allowed-origins", ";".join(origins)],
        }

    async def ask(
        self,
        command: Command,
        question: str,
        env: Mapping[str, str],
        context: str,
        files: Mapping[str, bytes] | None = None,
        session: Session | None = None,
    ) -> Answer:
        """Return the final answer; raise `AgentError` on an error result or SDK failure.

        `env` holds the asking user's credentials (`CLAUDE_CODE_OAUTH_TOKEN` makes the
        session run on their plan); `agent_session` turns them into files and settings.
        The process must not carry `ANTHROPIC_API_KEY` or `ANTHROPIC_AUTH_TOKEN`: the CLI
        prefers them over the OAuth token. `files` go to a folder of their own that the
        `agent` user can read (named in `ATTACHMENTS_ENV`), deleted after the answer;
        `agent_session` copies them into the question's folder. `context` (what this
        question knows of the user, such as the saved credentials) goes before
        `question`.
        """
        root = self._plugins.root()
        try:
            paths = plugin_paths(root)
        except PluginError as error:
            raise AgentError(str(error)) from error
        question_env = dict(env)
        question_env[INSTRUCTIONS_FILE_ENV] = str(root / command.instructions)
        requester = question_env.pop(REQUESTER_ENV, "")
        mcp: dict[str, McpServerConfig] = {}
        # Each `oauth` token becomes its MCP server (Bearer header): Bash never sees it.
        for name, (url, token) in oauth_tokens(command.tokens, question_env).items():
            mcp[name] = {
                "type": "http",
                "url": url,
                "headers": {"Authorization": f"Bearer {token}"},
            }
        if self._issues is not None:
            mcp[LEARNING_SERVER] = learning_server(self._issues, requester)
        if self._docs is not None:
            mcp[DOCS_SERVER] = docs_server(self._docs)
        if self._chat is not None:
            mcp[CHAT_SERVER] = chat_server(self._chat, requester)
        browser = self._browser_server(command, root, paths)
        if browser is not None:
            mcp["browser"] = browser
        # The CLI keeps the system prompt of a session's first question when it resumes
        # , so what changes per question (the credentials saved so far) goes with
        # the question.
        if context:
            question = f"{context}\n\n{question}"
        with produced(question_env) as read:
            answer = await self._attach(
                command, question, question_env, mcp, paths, files, session
            )
            images, made = read()
            return dataclasses.replace(answer, images=images, files=made)

    async def _attach(
        self,
        command: Command,
        question: str,
        question_env: dict[str, str],
        mcp: dict[str, McpServerConfig],
        paths: list[Path],
        files: Mapping[str, bytes] | None,
        session: Session | None,
    ) -> Answer:
        """Run the question with `files` in a folder the agent user can read."""
        with attached(files, question_env):
            return await self._converse(
                command, question, question_env, mcp, paths, session
            )

    async def _converse(
        self,
        command: Command,
        question: str,
        question_env: dict[str, str],
        mcp: dict[str, McpServerConfig],
        paths: list[Path],
        session: Session | None,
    ) -> Answer:
        """Run the question, continuing `session` through a handoff folder."""
        if session is None:
            options = self._options(command, question_env, mcp, paths)
            options.extra_args = {NO_SESSION_PERSISTENCE: None}
            return Answer((await self._run(question, options)).text)
        with tempfile.TemporaryDirectory(prefix="subject-") as handoff:
            folder = Path(handoff)
            folder.chmod(HANDOFF_MODE)
            if session.transcript is not None:
                incoming = folder / INCOMING
                incoming.write_bytes(session.transcript)
                incoming.chmod(INCOMING_MODE)
            question_env[SESSION_DIR_ENV] = handoff
            question_env[SESSION_ID_ENV] = session.id
            options = self._options(command, question_env, mcp, paths)
            if session.transcript is None:
                options.session_id = session.id
            else:
                options.resume = session.id
            result = await self._run(question, options)
            outgoing = folder / OUTGOING
            if not outgoing.exists():
                return Answer(result.text)
            return Answer(
                result.text,
                Session(result.session_id, outgoing.read_bytes(), session.ia),
            )

    def _options(
        self,
        command: Command,
        env: Mapping[str, str],
        mcp: dict[str, McpServerConfig],
        paths: list[Path],
    ) -> ClaudeAgentOptions:
        return ClaudeAgentOptions(
            system_prompt=command.system_prompt,
            tools=list(command.tools),
            allowed_tools=[
                *command.tools,
                *(f"mcp__{name}" for name in mcp),
                *plugin_mcp_tools(paths),
            ],
            mcp_servers=mcp,
            permission_mode="dontAsk",
            setting_sources=["user", "project"],
            plugins=[{"type": "local", "path": str(path)} for path in paths],
            cli_path=self._cli,
            model=command.model,
            max_turns=command.max_turns,
            env=dict(env),
        )

    async def _run(self, question: str, options: ClaudeAgentOptions) -> _Result:
        """Read the stream to its end: only then has the SDK waited for the CLI process
        to exit, which is when `agent_session` hands the transcript back (leaving at
        the result also left the process to be killed mid-cleanup)."""
        result: ResultMessage | None = None
        try:
            async for message in self._query(prompt=question, options=options):
                if isinstance(message, ResultMessage):
                    result = message
        except ClaudeSDKError as error:
            raise AgentError(str(error)) from error
        if result is None:
            raise AgentError("the session ended without a result")
        _log_result(options.model, result)
        return _Result(_answer(result), result.session_id)


@contextmanager
def attached(files: Mapping[str, bytes] | None, env: dict[str, str]) -> Iterator[None]:
    """`files` in a folder the agent user can read, named in `env` (`ATTACHMENTS_ENV`)
    and deleted at the end; nothing without files."""
    if not files:
        yield
        return
    folder = Path(tempfile.mkdtemp(prefix="attachments-"))
    try:
        folder.chmod(0o755)
        for name, content in files.items():
            path = folder / name
            path.write_bytes(content)
            path.chmod(0o644)
        env[ATTACHMENTS_ENV] = str(folder)
        yield
    finally:
        shutil.rmtree(folder, ignore_errors=True)


@contextmanager
def produced(env: dict[str, str]) -> Iterator[Callable[[], Produced]]:
    """A folder for what the agent makes (`OUTPUT_ENV` in `env`), deleted at the end;
    the callable reads it (`_produced`)."""
    with tempfile.TemporaryDirectory(prefix="images-") as output:
        Path(output).chmod(HANDOFF_MODE)
        env[OUTPUT_ENV] = output
        yield lambda: _produced(Path(output))


def _log_result(model: str | None, message: ResultMessage) -> None:
    """One log line a question: time, turns, cost and tokens, never its text."""
    usage = message.usage or {}
    logger.info(
        "result model=%s duration_ms=%d api_duration_ms=%d turns=%d cost_usd=%s"
        " input_tokens=%s output_tokens=%s cache_read_tokens=%s"
        " cache_creation_tokens=%s error=%s",
        model,
        message.duration_ms,
        message.duration_api_ms,
        message.num_turns,
        message.total_cost_usd,
        usage.get("input_tokens"),
        usage.get("output_tokens"),
        usage.get("cache_read_input_tokens"),
        usage.get("cache_creation_input_tokens"),
        message.is_error,
    )


def _produced(folder: Path) -> Produced:
    """The first `MAX_IMAGES` PNGs in `folder` by name and the other files, leaving
    out the too big ones. Only regular files, opened without following links: the
    agent writes the folder and must not hand over the bot's own files."""
    images: list[bytes] = []
    made: dict[str, bytes] = {}
    for path in sorted(folder.iterdir()):
        png = path.suffix.lower() == ".png"
        content = _read(path, MAX_IMAGE_BYTES if png else MAX_FILE_BYTES)
        if content is None:
            continue
        if not png:
            made[path.name] = content
        elif len(images) < MAX_IMAGES:
            images.append(content)
    return tuple(images), made


def _read(path: Path, limit: int) -> bytes | None:
    """`path` if it is a regular file of at most `limit` bytes."""
    try:
        fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    except OSError:
        return None
    info = os.fstat(fd)
    if not stat.S_ISREG(info.st_mode) or info.st_size > limit:
        os.close(fd)
        return None
    with os.fdopen(fd, "rb") as file:
        return file.read()


def _answer(message: ResultMessage) -> str:
    if message.is_error or not message.result:
        raise AgentError("; ".join(message.errors or [message.subtype]))
    return message.result
