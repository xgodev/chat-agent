"""`Agent` on the Gemini CLI, with the skills of every plugin of the tenant's marketplace.

What the CLI does in the pod (its `stream-json` events, how a session resumes, the
login) was seen with the Gemini CLI 0.71.1 and is written in `docs/architecture.md`.
"""

import asyncio
import contextlib
import dataclasses
import json
import logging
import os
import re
import tempfile
import time
from collections.abc import Awaitable, Callable, Mapping, Sequence
from contextlib import AsyncExitStack
from pathlib import Path
from typing import Any

from chat_agent.adapters.agent_sdk import (
    HANDOFF_MODE,
    INCOMING,
    INCOMING_MODE,
    OUTGOING,
    SESSION_DIR_ENV,
    SESSION_ID_ENV,
    attached,
    produced,
)
from chat_agent.adapters.chat_tools import SERVER as CHAT_SERVER
from chat_agent.adapters.docs_index import SERVER as DOCS_SERVER
from chat_agent.adapters.gemini_failure import failure
from chat_agent.adapters.gitlab_issues import SERVER as LEARNING_SERVER
from chat_agent.adapters.learning_http import McpDoor
from chat_agent.adapters.marketplace import plugin_origins, plugin_paths
from chat_agent.adapters.mcp_oauth import oauth_tokens
from chat_agent.agent_session import (
    GEMINI,
    GEMINI_PROJECT_ENV,
    GEMINI_SETTINGS_ENV,
    IA_ENV,
    INSTRUCTIONS_ENV,
    INSTRUCTIONS_FILE_ENV,
    QUESTION_ENV,
    SKILLS_ENV,
)
from chat_agent.domain.command import Command
from chat_agent.domain.ports import (
    REQUESTER_ENV,
    AgentError,
    Answer,
    PluginError,
    Plugins,
    Session,
)

Runner = Callable[
    [Sequence[str], Mapping[str, str]], Awaitable[tuple[int, list[str], str]]
]
"""Runs a process with an env; returns its exit code, its stdout lines and its stderr."""

logger = logging.getLogger(__name__)

CLI_MODELS = {"pro": "gemini-2.5-pro"}
"""`/model` aliases the CLI gets as another name. The CLI 0.71.1 turns `pro` into
gemini-3-pro-preview, which a Gemini Code Assist project answered with 404, like
every 3.x pro; gemini-2.5-pro answers (seen in the pod, 2026-12-05)."""


async def run_process(
    args: Sequence[str], env: Mapping[str, str]
) -> tuple[int, list[str], str]:
    """Run `args` to the end; a cancelled question stops the process and is cancelled
    at once. The wrapper runs as another user, so it cannot be signalled: closing its
    stdin is what makes it stop the CLI (and delete the question's folders)."""
    process = await asyncio.create_subprocess_exec(
        *args,
        stdin=asyncio.subprocess.PIPE,
        stdout=asyncio.subprocess.PIPE,
        stderr=asyncio.subprocess.PIPE,
        env=dict(env),
        limit=LINE_LIMIT,
    )
    # Invariant: stdout and stderr are PIPE above, so both exist.
    assert process.stdout is not None and process.stderr is not None
    try:
        # Not communicate(): it closes the stdin at once, and the wrapper takes an ended
        # stdin as the order to stop the CLI.
        lines, err = await asyncio.gather(
            _watch(process.stdout, time.monotonic()), process.stderr.read()
        )
        await process.wait()
    except asyncio.CancelledError:
        if process.stdin is not None:
            process.stdin.close()
        # Invariant: a process of the same user stops here; the `agent` user's one
        # refuses the signal (PermissionError) and stops by the closed stdin instead.
        with contextlib.suppress(PermissionError, ProcessLookupError):
            process.terminate()
        raise
    if process.stdin is not None:
        process.stdin.close()
    return (
        process.returncode or 0,
        lines,
        err.decode(errors="replace"),
    )


LINE_LIMIT = 16 * 1024 * 1024
"""Longest stdout line read (a tool's parameters come in one line)."""


async def _watch(stdout: asyncio.StreamReader, started: float) -> list[str]:
    """Read `stdout` to its end; log each tool as it starts, with the seconds since
     `started`, so a question that runs past the limit still shows where its time went
    . Never the parameters: they may hold the question."""
    lines = []
    async for raw in stdout:
        line = raw.decode(errors="replace").rstrip("\n")
        lines.append(line)
        tool = _tool(line)
        if tool is not None:
            logger.info(
                "tool ia=gemini name=%s seconds=%.1f",
                tool,
                time.monotonic() - started,
            )
        result = _tool_result(line)
        if result is not None:
            logger.info(
                "tool_result ia=gemini status=%s error=%s exit_code=%s"
                " output_bytes=%d seconds=%.1f",
                *result,
                time.monotonic() - started,
            )
    return lines


EXIT_CODE = re.compile(r"^Exit Code: (-?\d+)", re.MULTILINE)
"""How the Gemini CLI's shell tool ends its output when the command failed."""


def _tool_result(line: str) -> tuple[str, str, str, int] | None:
    """Status, error type, exit code and output size of a `tool_result` line; None
    for any other line. Never the output itself."""
    try:
        event = json.loads(line)
    except ValueError:
        return None
    if not isinstance(event, dict) or event.get("type") != "tool_result":
        return None
    output = str(event.get("output") or "")
    error = event.get("error")
    code = EXIT_CODE.search(output)
    return (
        str(event.get("status")),
        str(error.get("type")) if isinstance(error, dict) else "-",
        code.group(1) if code else "-",
        len(output.encode()),
    )


def _tool(line: str) -> str | None:
    """The tool a `tool_use` line starts; None for any other line."""
    try:
        event = json.loads(line)
    except ValueError:
        return None
    if not isinstance(event, dict) or event.get("type") != "tool_use":
        return None
    return str(event.get("tool_name"))


@dataclasses.dataclass
class _Run:
    """What one run of the CLI printed."""

    text: list[str] = dataclasses.field(default_factory=list)
    session_id: str | None = None
    result: dict[str, Any] | None = None


class GeminiAgent:
    """Runs one Gemini CLI per question, as the `agent` user.

    `cli` is the image's wrapper (`claude-agent`), the same the Claude CLI runs behind:
    it switches to the `agent` user and runs `agent_session`, which, told by `IA_ENV`,
    sets the question up for the Gemini CLI (the user's login in a `HOME` of its own,
    `GEMINI.md`, the skills, the MCP servers) and hands the session back. `browser` is
    the command of the headless browser's MCP server, as in `SdkAgent`; `learning`, the
    bot's `learn` MCP over HTTP (a token a question signs what it saves); `docs`,
    its `docs` MCP (`search_docs`), the same way; `chat`, its `chat` MCP
    (`send_message`, signed with who asked), the same way;
    `installed`, the folders of the plugins of other marketplaces installed in the
    agent's config (xgodev), whose skills the question gets too.

    Every tool of the CLI runs without asking (`--approval-mode=yolo`): the question
    runs as the `agent` user, which reaches neither the pod's account nor the bot's
    files, as with Claude.
    """

    def __init__(
        self,
        plugins: Plugins,
        cli: Path,
        run: Runner = run_process,
        browser: Path | None = None,
        learning: McpDoor | None = None,
        installed: Callable[[], Sequence[Path]] | None = None,
        docs: McpDoor | None = None,
        chat: McpDoor | None = None,
    ) -> None:
        self._docs = docs
        self._chat = chat
        self._plugins = plugins
        self._installed = installed
        self._cli = cli
        self._run = run
        self._browser = browser
        self._learning = learning
        self._origins: dict[Path, list[str]] = {}

    def _servers(
        self, command: Command, env: dict[str, str], root: Path, paths: list[Path]
    ) -> dict[str, Any]:
        """The MCP servers of one question, as the Gemini CLI's settings name them."""
        servers: dict[str, Any] = {
            # Each `oauth` token becomes its MCP server, out of the CLI's env.
            name: {"httpUrl": url, "headers": {"Authorization": f"Bearer {token}"}}
            for name, (url, token) in oauth_tokens(command.tokens, env).items()
        }
        if self._browser is not None:
            if root not in self._origins:
                self._origins[root] = plugin_origins(paths)
            origins = [*command.allowed_sites, *self._origins[root]]
            servers["browser"] = {
                "command": str(self._browser),
                "args": ["--allowed-origins", ";".join(origins)],
            }
        return servers

    async def ask(
        self,
        command: Command,
        question: str,
        env: Mapping[str, str],
        context: str,
        files: Mapping[str, bytes] | None = None,
        session: Session | None = None,
    ) -> Answer:
        """Return the final answer; raise `AgentError` when the CLI fails or says nothing.

        `env` holds the asking user's credentials (`CHAT_AGENT_GEMINI_CREDENTIALS` is
        their login file); they go to the CLI through its env, never its arguments.
        """
        root = self._plugins.root()
        try:
            paths = plugin_paths(root)
        except PluginError as error:
            raise AgentError(str(error)) from error
        question_env = dict(env)
        question_env[INSTRUCTIONS_FILE_ENV] = str(root / command.instructions)
        requester = question_env.pop(REQUESTER_ENV, "")
        async with AsyncExitStack() as stack:
            servers = self._servers(command, question_env, root, paths)
            for name, door in (
                (LEARNING_SERVER, self._learning),
                (DOCS_SERVER, self._docs),
                (CHAT_SERVER, self._chat),
            ):
                if door is not None:
                    servers[name] = await stack.enter_async_context(
                        door.question(requester)
                    )
            return await self._question(
                command, question, question_env, context, paths, servers, files, session
            )

    async def _question(
        self,
        command: Command,
        question: str,
        question_env: dict[str, str],
        context: str,
        paths: list[Path],
        servers: dict[str, Any],
        files: Mapping[str, bytes] | None,
        session: Session | None,
    ) -> Answer:
        settings = {"mcpServers": servers}
        prompt = (
            f"{command.system_prompt}\n\n{context}"
            if context
            else command.system_prompt
        )
        question_env.update(
            {
                IA_ENV: GEMINI,
                INSTRUCTIONS_ENV: prompt,
                QUESTION_ENV: question,
                SKILLS_ENV: os.pathsep.join(
                    str(path) for path in [*paths, *self._others()]
                ),
                GEMINI_SETTINGS_ENV: json.dumps(settings),
            }
        )
        if command.gemini_project is not None:
            question_env[GEMINI_PROJECT_ENV] = command.gemini_project
        args = [
            str(self._cli),
            f"--model={CLI_MODELS.get(command.model, command.model)}",
            "--approval-mode=yolo",
            "--output-format=stream-json",
        ]
        with produced(question_env) as read, attached(files, question_env):
            answer = await self._converse(command, args, question_env, session)
            images, made = read()
            return dataclasses.replace(answer, images=images, files=made)

    async def _converse(
        self,
        command: Command,
        args: list[str],
        env: dict[str, str],
        session: Session | None,
    ) -> Answer:
        """Run the question, continuing `session` through a handoff folder."""
        if session is None:
            return Answer(await self._ask(command, args, env, None))
        with tempfile.TemporaryDirectory(prefix="subject-") as handoff:
            folder = Path(handoff)
            folder.chmod(HANDOFF_MODE)
            if session.transcript is None:
                args.append(f"--session-id={session.id}")
            else:
                incoming = folder / INCOMING
                incoming.write_bytes(session.transcript)
                incoming.chmod(INCOMING_MODE)
                args.append(f"--resume={session.id}")
            env[SESSION_DIR_ENV] = handoff
            env[SESSION_ID_ENV] = session.id
            run = _Run()
            text = await self._ask(command, args, env, run)
            outgoing = folder / OUTGOING
            if not outgoing.exists():
                return Answer(text)
            return Answer(
                text,
                Session(
                    run.session_id or session.id, outgoing.read_bytes(), session.ia
                ),
            )

    def _others(self) -> Sequence[Path]:
        """The other marketplaces' plugins: only the `agent` user reads them, so they
        go to the question by path and are never read here (no browser origins)."""
        return self._installed() if self._installed is not None else []

    async def _ask(
        self, command: Command, args: list[str], env: dict[str, str], run: _Run | None
    ) -> str:
        code, lines, errors = await self._run(args, {**os.environ, **env})
        run = _read(lines, run or _Run())
        if code != 0:
            raise AgentError(failure(command.model, code, errors, run.result))
        if run.result is None:
            raise AgentError("Gemini ended without a result")
        _log_result(command.model, run.result)
        if run.result.get("status") != "success":
            raise AgentError("Gemini ended with an error")
        text = "".join(run.text).strip()
        if not text:
            raise AgentError("Gemini answered nothing")
        return text


def _read(lines: list[str], run: _Run) -> _Run:
    """The answer is what the model said after its last tool; other lines (the CLI's
    warnings) are skipped."""
    for line in lines:
        try:
            event = json.loads(line)
        except ValueError:
            continue
        if not isinstance(event, dict):
            continue
        kind = event.get("type")
        if kind == "init":
            run.session_id = event.get("session_id")
        elif kind == "tool_use":
            run.text.clear()
        elif kind == "message" and event.get("role") == "assistant":
            run.text.append(str(event.get("content", "")))
        elif kind == "result":
            run.result = event
    return run


def _log_result(model: str, result: dict[str, Any]) -> None:
    """One log line a question: time, tools and tokens, never its text."""
    stats = result.get("stats") or {}
    logger.info(
        "result ia=gemini model=%s duration_ms=%s tools=%s"
        " input_tokens=%s output_tokens=%s",
        model,
        stats.get("duration_ms"),
        stats.get("tool_calls"),
        stats.get("input_tokens"),
        stats.get("output_tokens"),
    )
