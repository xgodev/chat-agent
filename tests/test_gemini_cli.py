import asyncio
import dataclasses
import json
import logging
import os
import stat
import sys
from collections.abc import Callable, Mapping, Sequence
from pathlib import Path
from typing import Any

import pytest

from chat_agent.adapters.docs_index import DocsIndex
from chat_agent.adapters.gemini_cli import GeminiAgent, run_process
from chat_agent.adapters.learning_http import ChatDoor, DocsDoor, LearningDoor
from chat_agent.adapters.local import FixedPlugins, MemoryCredentials
from chat_agent.domain.credential import CredentialKind, OAuthServer
from chat_agent.domain.ports import AgentError, Session
from chat_agent.domain.webhook import Webhook
from tests.conftest import DOCS, Named
from tests.test_gitlab_issues import FakeGitLab, issues
from tests.test_webhook import FakeReplier

AGENT_CLI = Path("/usr/local/bin/claude-agent")
GEMINI = dataclasses.replace(DOCS, ia="gemini", model="flash")
LOGIN = '{"refresh_token": "r-ana"}'
ENV = {"CHAT_AGENT_GEMINI_CREDENTIALS": LOGIN}
METRICS = CredentialKind(
    name="metrics",
    env="CHAT_AGENT_OAUTH_METRICS",
    title="Metrics login",
    steps=(),
    sample="",
    oauth=OAuthServer(
        mcp_url="https://mcp.example.com/mcp",
        authorize="https://mcp.example.com/authorize",
        token="https://mcp.example.com/token",
        register="https://mcp.example.com/register",
    ),
)

# Lines the Gemini CLI 0.71.1 printed in the pod (docs/multi-ia, 2026-11-29).
INIT = (
    '{"type":"init","timestamp":"2026-11-29T13:58:52.346Z",'
    '"session_id":"900f6cca-7f54-4676-800f-6443b0cf0392","model":"flash"}'
)
USER = (
    '{"type":"message","timestamp":"2026-11-29T13:58:52.350Z","role":"user",'
    '"content":"what is billing?"}'
)
TOOL = (
    '{"type":"tool_use","timestamp":"2026-11-29T14:03:44.964Z",'
    '"tool_name":"activate_skill","tool_id":"activate_skill__call_1",'
    '"parameters":{"name":"docs"}}'
)
RESULT = (
    '{"type":"result","timestamp":"2026-11-29T13:58:55.680Z","status":"success",'
    '"stats":{"total_tokens":8210,"input_tokens":8086,"output_tokens":120,'
    '"cached":0,"input":8086,"duration_ms":3335,"tool_calls":1}}'
)


def said(text: str) -> str:
    return json.dumps(
        {"type": "message", "role": "assistant", "content": text, "delta": True}
    )


STREAM = [
    "Loaded cached credentials.",
    INIT,
    USER,
    said("Let me check "),
    said("the skill."),
    TOOL,
    said("Billing is "),
    said("the hub."),
    RESULT,
]

Hook = Callable[[Mapping[str, str]], None]


class FakeRunner:
    def __init__(
        self,
        lines: Sequence[str] = STREAM,
        code: int = 0,
        stderr: str = "",
        hook: Hook | None = None,
    ) -> None:
        self.lines = list(lines)
        self.code = code
        self.stderr = stderr
        self.hook = hook
        self.calls: list[tuple[list[str], dict[str, str]]] = []

    async def __call__(
        self, args: Sequence[str], env: Mapping[str, str]
    ) -> tuple[int, list[str], str]:
        self.calls.append((list(args), dict(env)))
        if self.hook is not None:
            self.hook(env)
        return self.code, self.lines, self.stderr


@pytest.fixture(autouse=True)
def marketplace(tmp_path: Path) -> None:
    folder = tmp_path / ".claude-plugin"
    folder.mkdir()
    plugins = [
        {"name": "team-docs", "source": "./plugins/team/docs"},
        {"name": "team-dev", "source": "./plugins/team/dev"},
    ]
    (folder / "marketplace.json").write_text(json.dumps({"plugins": plugins}))


def agent(tmp_path: Path, runner: FakeRunner, **kwargs: Any) -> GeminiAgent:
    return GeminiAgent(FixedPlugins(tmp_path), AGENT_CLI, runner, **kwargs)


async def test_the_answer_is_what_the_model_said_after_its_last_tool(
    tmp_path: Path,
) -> None:
    runner = FakeRunner()
    answer = await agent(tmp_path, runner).ask(GEMINI, "what is billing?", ENV, "")
    assert answer.text == "Billing is the hub."
    assert answer.session is None
    args, env = runner.calls[0]
    assert args == [
        str(AGENT_CLI),
        "--model=flash",
        "--approval-mode=yolo",
        "--output-format=stream-json",
    ]
    assert all("billing" not in arg for arg in args)
    assert env["CHAT_AGENT_QUESTION"] == "what is billing?"
    assert env["CHAT_AGENT_AGENT_IA"] == "gemini"
    assert "CHAT_AGENT_GEMINI_PROJECT" not in env
    assert env["CHAT_AGENT_GEMINI_CREDENTIALS"] == LOGIN
    assert env["CHAT_AGENT_INSTRUCTIONS"] == "Answer briefly."
    assert env["CHAT_AGENT_SKILLS"] == os.pathsep.join(
        [str(tmp_path / "plugins/team/docs"), str(tmp_path / "plugins/team/dev")]
    )
    assert json.loads(env["CHAT_AGENT_GEMINI_SETTINGS"]) == {"mcpServers": {}}
    assert env["PATH"] == os.environ["PATH"]


async def test_the_tenant_gemini_project_goes_to_the_agent(tmp_path: Path) -> None:
    runner = FakeRunner()
    command = dataclasses.replace(GEMINI, gemini_project="acme-ai")
    await agent(tmp_path, runner).ask(command, "q", ENV, "")
    assert runner.calls[0][1]["CHAT_AGENT_GEMINI_PROJECT"] == "acme-ai"


async def test_the_marketplace_instructions_file_goes_to_the_agent(
    tmp_path: Path,
) -> None:
    runner = FakeRunner()
    await agent(tmp_path, runner).ask(GEMINI, "q", ENV, "")
    assert runner.calls[0][1]["CHAT_AGENT_INSTRUCTIONS_FILE"] == str(
        tmp_path / ".chat-agent" / "instructions.md"
    )


async def test_the_login_never_goes_in_the_command_line(tmp_path: Path) -> None:
    runner = FakeRunner()
    await agent(tmp_path, runner).ask(GEMINI, "q", ENV, "")
    assert not any("r-ana" in arg for arg in runner.calls[0][0])


async def test_the_context_goes_with_the_instructions(tmp_path: Path) -> None:
    runner = FakeRunner()
    await agent(tmp_path, runner).ask(GEMINI, "q", ENV, "Who asks: ana")
    instructions = runner.calls[0][1]["CHAT_AGENT_INSTRUCTIONS"]
    assert instructions == "Answer briefly.\n\nWho asks: ana"


async def test_browser_becomes_an_mcp_server_of_the_question(
    tmp_path: Path,
) -> None:
    (tmp_path / "plugins/team/docs").mkdir(parents=True)
    (tmp_path / "plugins/team/docs/SKILL.md").write_text(
        "see https://billing.example.com"
    )
    runner = FakeRunner()
    browser = Path("/usr/local/bin/browser-mcp")
    gemini = agent(tmp_path, runner, browser=browser)
    await gemini.ask(GEMINI, "q", ENV, "")
    await gemini.ask(GEMINI, "q", ENV, "")
    sent = runner.calls[0][1]
    servers = json.loads(sent["CHAT_AGENT_GEMINI_SETTINGS"])["mcpServers"]
    assert servers["browser"]["command"] == str(browser)
    origins = servers["browser"]["args"][1].split(";")
    assert servers["browser"]["args"][0] == "--allowed-origins"
    assert "acme.example" in origins
    assert "https://billing.example.com" in origins


async def test_learn_is_a_server_whose_token_lives_with_the_question(
    tmp_path: Path,
) -> None:
    door = LearningDoor(issues(FakeGitLab()), "http://127.0.0.1:8080/learn/mcp")
    seen: list[str] = []

    def cli(env: Mapping[str, str]) -> None:
        server = json.loads(env["CHAT_AGENT_GEMINI_SETTINGS"])["mcpServers"]["learn"]
        assert server["httpUrl"] == "http://127.0.0.1:8080/learn/mcp"
        seen.append(server["headers"]["Authorization"].removeprefix("Bearer "))
        assert seen[-1] in door._open

    runner = FakeRunner(hook=cli)
    env = {**ENV, "CHAT_AGENT_REQUESTER": "ana@acme.example"}
    await agent(tmp_path, runner, learning=door).ask(GEMINI, "q", env, "")
    assert "CHAT_AGENT_REQUESTER" not in runner.calls[0][1]
    assert seen and door._open == {}


async def test_a_new_session_starts_with_the_bots_id_and_comes_back(
    tmp_path: Path,
) -> None:
    def cli(env: Mapping[str, str]) -> None:
        folder = Path(env["CHAT_AGENT_SESSION_DIR"])
        assert not (folder / "incoming.jsonl").exists()
        assert stat.S_IMODE(folder.stat().st_mode) == 0o1733
        (folder / "outgoing.jsonl").write_text("conversation")

    runner = FakeRunner(hook=cli)
    answer = await agent(tmp_path, runner).ask(
        GEMINI, "q", ENV, "", session=Session("abc", None, "gemini")
    )
    args, env = runner.calls[0]
    assert args[-1] == "--session-id=abc"
    assert env["CHAT_AGENT_SESSION_ID"] == "abc"
    assert answer.session == Session(
        "900f6cca-7f54-4676-800f-6443b0cf0392", b"conversation", "gemini"
    )


async def test_a_saved_session_is_resumed(tmp_path: Path) -> None:
    def cli(env: Mapping[str, str]) -> None:
        incoming = Path(env["CHAT_AGENT_SESSION_DIR"], "incoming.jsonl")
        assert incoming.read_bytes() == b"before"

    runner = FakeRunner(hook=cli)
    answer = await agent(tmp_path, runner).ask(
        GEMINI, "q", ENV, "", session=Session("abc", b"before", "gemini")
    )
    assert runner.calls[0][0][-1] == "--resume=abc"
    assert answer.session is None


async def test_without_init_the_session_keeps_its_id(tmp_path: Path) -> None:
    def cli(env: Mapping[str, str]) -> None:
        Path(env["CHAT_AGENT_SESSION_DIR"], "outgoing.jsonl").write_text("x")

    runner = FakeRunner([said("hi"), RESULT], hook=cli)
    answer = await agent(tmp_path, runner).ask(
        GEMINI, "q", ENV, "", session=Session("abc", None, "gemini")
    )
    assert answer.session == Session("abc", b"x", "gemini")


async def test_attached_files_and_drawn_images_go_through_folders(
    tmp_path: Path,
) -> None:
    def cli(env: Mapping[str, str]) -> None:
        assert Path(env["CHAT_AGENT_ATTACHMENTS"], "a.txt").read_bytes() == b"hi"
        Path(env["CHAT_AGENT_OUTPUT_DIR"], "grafico.png").write_bytes(b"png")
        Path(env["CHAT_AGENT_OUTPUT_DIR"], "list.csv").write_bytes(b"a;b")

    runner = FakeRunner(hook=cli)
    answer = await agent(tmp_path, runner).ask(
        GEMINI, "q", ENV, "", files={"a.txt": b"hi"}
    )
    assert answer.images == (b"png",)
    assert answer.files == {"list.csv": b"a;b"}


@pytest.mark.parametrize(
    ("runner", "error"),
    [
        (FakeRunner(code=41, stderr="warning\nlogin expired\n"), "login expired"),
        (FakeRunner(code=1, stderr=""), "Gemini exited with error 1"),
        (FakeRunner([INIT, said("middle")]), "Gemini ended without a result"),
        (
            FakeRunner([INIT, '{"type":"result","status":"error"}']),
            "Gemini ended with an error",
        ),
        (FakeRunner([INIT, TOOL, RESULT]), "Gemini answered nothing"),
        (FakeRunner(["[1]", INIT, RESULT]), "Gemini answered nothing"),
    ],
)
async def test_a_failed_run_raises_agent_error(
    tmp_path: Path, runner: FakeRunner, error: str
) -> None:
    with pytest.raises(AgentError, match=error):
        await agent(tmp_path, runner).ask(GEMINI, "q", ENV, "")


async def test_a_broken_marketplace_raises_agent_error(tmp_path: Path) -> None:
    (tmp_path / ".claude-plugin" / "marketplace.json").unlink()
    with pytest.raises(AgentError):
        await agent(tmp_path, FakeRunner()).ask(GEMINI, "q", ENV, "")


async def test_the_result_is_logged_without_the_question(
    tmp_path: Path, caplog: pytest.LogCaptureFixture
) -> None:
    caplog.set_level(logging.INFO, logger="chat_agent.adapters.gemini_cli")
    await agent(tmp_path, FakeRunner()).ask(GEMINI, "secret question", ENV, "")
    assert caplog.messages == [
        (
            "result ia=gemini model=flash duration_ms=3335 tools=1"
            " input_tokens=8086 output_tokens=120"
        )
    ]


def script(tmp_path: Path, body: str) -> Path:
    path = tmp_path / "cli"
    path.write_text(f"#!{sys.executable}\nimport os, sys, time\n{body}")
    path.chmod(path.stat().st_mode | stat.S_IEXEC)
    return path


async def test_run_process_returns_code_lines_and_errors(tmp_path: Path) -> None:
    cli = script(
        tmp_path,
        "print(sys.argv[1]); print(os.environ['X'])\n"
        "sys.stderr.write('failed'); sys.exit(3)\n",
    )
    code, lines, errors = await run_process([str(cli), "a"], {"X": "b"})
    assert (code, lines, errors) == (3, ["a", "b"], "failed")


async def test_run_process_stops_the_cli_when_cancelled(tmp_path: Path) -> None:
    started = tmp_path / "comecou"
    cli = script(tmp_path, f"open({str(started)!r}, 'w').close(); time.sleep(30)\n")
    task = asyncio.create_task(run_process([str(cli)], {}))
    while not started.exists():
        await asyncio.sleep(0.05)
    task.cancel()
    with pytest.raises(asyncio.CancelledError):
        await asyncio.wait_for(task, 5)


async def test_run_process_is_cancelled_even_when_the_cli_cannot_be_signalled(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    """The CLI runs as another user: a signal fails with PermissionError."""
    started = tmp_path / "comecou"
    cli = script(
        tmp_path,
        f"open({str(started)!r}, 'w').write(str(os.getpid())); time.sleep(30)\n",
    )

    def refused(self: object, *args: object) -> None:
        raise PermissionError(1, "Operation not permitted")

    monkeypatch.setattr(asyncio.subprocess.Process, "terminate", refused)
    monkeypatch.setattr(asyncio.subprocess.Process, "kill", refused)
    monkeypatch.setattr(asyncio.subprocess.Process, "send_signal", refused)
    task = asyncio.create_task(run_process([str(cli)], {}))
    while not started.exists() or not started.read_text():
        await asyncio.sleep(0.05)
    try:
        task.cancel()
        with pytest.raises(asyncio.CancelledError):
            await asyncio.wait_for(task, 5)
    finally:
        os.kill(int(started.read_text()), 9)


async def test_run_process_keeps_the_stdin_open_while_the_cli_runs(
    tmp_path: Path,
) -> None:
    """The wrapper stops the CLI when its stdin ends: it must not end early."""
    cli = script(
        tmp_path,
        "import select\n"
        "ready, _, _ = select.select([sys.stdin], [], [], 1)\n"
        "print('fechado' if ready and not sys.stdin.read(1) else 'aberto')\n",
    )
    code, lines, _ = await run_process([str(cli)], {})
    assert (code, lines) == (0, ["aberto"])


async def test_each_tool_is_logged_as_it_starts_even_past_the_limit(
    tmp_path: Path, caplog: pytest.LogCaptureFixture
) -> None:
    """A question cancelled at the limit still shows where its time went."""
    started = tmp_path / "comecou"
    cli = script(
        tmp_path,
        f"print({INIT!r}); print({TOOL!r}, flush=True)\n"
        f"open({str(started)!r}, 'w').close(); time.sleep(30)\n",
    )
    caplog.set_level(logging.INFO, logger="chat_agent.adapters.gemini_cli")
    task = asyncio.create_task(run_process([str(cli)], {}))
    while not started.exists():
        await asyncio.sleep(0.05)
    task.cancel()
    with pytest.raises(asyncio.CancelledError):
        await asyncio.wait_for(task, 5)
    [line] = [
        r.getMessage()
        for r in caplog.records
        if "tool ia=gemini name" in r.getMessage()
    ]
    assert line.startswith("tool ia=gemini name=activate_skill seconds=")
    assert "docs" not in line


async def test_each_tool_result_is_logged_without_its_output(
    tmp_path: Path, caplog: pytest.LogCaptureFixture
) -> None:
    """How each tool ended: status, error type, exit code and output size,
    never the output (it may hold the question, #16)."""
    failed = json.dumps(
        {
            "type": "tool_result",
            "tool_id": "run_shell_command__call_2",
            "status": "error",
            "output": "secret of the question\nExit Code: 7",
            "error": {"type": "TOOL_EXECUTION_ERROR", "message": "secret"},
        }
    )
    ok = json.dumps(
        {"type": "tool_result", "tool_id": "read_file__call_3", "status": "success"}
    )
    cli = script(tmp_path, f"print({failed!r}); print({ok!r})\n")
    caplog.set_level(logging.INFO, logger="chat_agent.adapters.gemini_cli")
    await run_process([str(cli)], {})
    lines = [r.getMessage() for r in caplog.records if "tool_result" in r.getMessage()]
    assert lines[0].startswith(
        "tool_result ia=gemini status=error error=TOOL_EXECUTION_ERROR"
        " exit_code=7 output_bytes=35 seconds="
    )
    assert lines[1].startswith(
        "tool_result ia=gemini status=success error=- exit_code=-"
        " output_bytes=0 seconds="
    )
    assert not any("secret" in line for line in lines)


async def test_the_installed_plugins_of_other_marketplaces_bring_their_skills(
    tmp_path: Path,
) -> None:
    runner = FakeRunner()
    dev = Path("/data/agent/.claude/plugins/cache/xgodev/dev/2.0.0")
    await agent(tmp_path, runner, installed=lambda: [dev]).ask(GEMINI, "q", ENV, "")
    assert runner.calls[0][1]["CHAT_AGENT_SKILLS"].split(os.pathsep) == [
        str(tmp_path / "plugins/team/docs"),
        str(tmp_path / "plugins/team/dev"),
        str(dev),
    ]


async def test_docs_is_a_server_of_the_question_too(tmp_path: Path) -> None:
    door = DocsDoor(
        DocsIndex(Named(lambda texts, task: []), tmp_path / "v.db", Path("docs")),
        "http://127.0.0.1:8080/docs/mcp",
    )

    def cli(env: Mapping[str, str]) -> None:
        server = json.loads(env["CHAT_AGENT_GEMINI_SETTINGS"])["mcpServers"]["docs"]
        assert server["httpUrl"] == "http://127.0.0.1:8080/docs/mcp"
        assert server["headers"]["Authorization"].removeprefix("Bearer ") in door._open

    runner = FakeRunner(hook=cli)
    await agent(tmp_path, runner, docs=door).ask(GEMINI, "q", ENV, "")
    assert runner.calls and door._open == {}


# The stderr tail of a real run: the Gemini CLI failed with ModelNotFoundError and
# the wrapper's faulthandler dump came last, so the Chat only got "<no Python frame>".
MODEL_NOT_FOUND = (
    "Error when talking to Gemini API Full report available at: "
    "/tmp/gemini-client-error-Turn.run-sendMessageStream-2026-12-05T00-42-51-450Z.json\n"
    "ModelNotFoundError: Requested entity was not found.\n"
    "Thread 0x00007f3c (most recent call first):\n"
    "  <no Python frame>\n"
)


async def test_a_model_the_project_lacks_gets_a_clear_reply(tmp_path: Path) -> None:
    runner = FakeRunner([], code=1, stderr=MODEL_NOT_FOUND)
    pro = dataclasses.replace(GEMINI, model="pro")
    with pytest.raises(AgentError) as error:
        await agent(tmp_path, runner).ask(pro, "q", ENV, "")
    assert "<no Python frame>" not in str(error.value)
    assert "pro" in str(error.value)
    assert "is not available in Gemini." in str(error.value)
    assert "/model" in str(error.value)


@pytest.mark.parametrize(
    "stderr",
    [
        "Thread 0x00007f3c (most recent call first):\n  <no Python frame>\n",
        (
            "Fatal Python error: Aborted\n\nCurrent thread 0x1 (most recent call first):\n"
            '  File "/app/x.py", line 3 in main\n'
        ),
    ],
)
async def test_a_faulthandler_dump_is_never_the_reply(
    tmp_path: Path, stderr: str
) -> None:
    runner = FakeRunner([], code=1, stderr=stderr)
    with pytest.raises(AgentError) as error:
        await agent(tmp_path, runner).ask(GEMINI, "q", ENV, "")
    assert str(error.value) == "Gemini exited with error 1"


async def test_a_failed_run_logs_the_stderr_tail(
    tmp_path: Path, caplog: pytest.LogCaptureFixture
) -> None:
    caplog.set_level(logging.INFO, logger="chat_agent.adapters.gemini_cli")
    runner = FakeRunner([], code=1, stderr=MODEL_NOT_FOUND)
    with pytest.raises(AgentError):
        await agent(tmp_path, runner).ask(GEMINI, "q", ENV, "")
    logged = "\n".join(caplog.messages)
    assert "code=1" in logged
    assert "ModelNotFoundError: Requested entity was not found." in logged


# What the Gemini CLI 0.71.1 wrote in the pod for `-m pro` (#45, 2026-12-05).
NODE_STDERR = (
    "Warning: 256-color support not detected.\n"
    "Error when talking to Gemini API Full report available at: /tmp/x.json"
    " ModelNotFoundError: Requested entity was not found.\n"
    "    at classifyGoogleError (file:///gemini-cli/bundle/chunk.js:328703:12)\n"
    "    at async main (file:///gemini-cli/bundle/gemini.js:19883:5) {\n"
    "  code: 404\n"
    "}\n"
)
FAILED = (
    '{"type":"result","status":"error","error":{"type":"Error",'
    '"message":"[API Error: quota exceeded]"},"stats":{}}'
)


async def test_the_real_model_not_found_stderr_gets_the_clear_reply(
    tmp_path: Path,
) -> None:
    runner = FakeRunner([INIT], code=1, stderr=NODE_STDERR)
    with pytest.raises(AgentError, match=r"model flash .*/model"):
        await agent(tmp_path, runner).ask(GEMINI, "q", ENV, "")


async def test_a_failed_run_replies_with_the_error_the_cli_reported(
    tmp_path: Path,
) -> None:
    runner = FakeRunner([INIT, FAILED], code=1, stderr="  code: 429\n}\n")
    with pytest.raises(
        AgentError, match=r"^Gemini failed: \[API Error: quota exceeded\]$"
    ):
        await agent(tmp_path, runner).ask(GEMINI, "q", ENV, "")


async def test_pro_goes_to_the_pro_model_the_project_serves(tmp_path: Path) -> None:
    """The CLI's `pro` alias is gemini-3-pro-preview, which a Gemini Code Assist
    project answered with 404; gemini-2.5-pro answers."""
    runner = FakeRunner()
    pro = dataclasses.replace(GEMINI, model="pro")
    await agent(tmp_path, runner).ask(pro, "q", ENV, "")
    assert "--model=gemini-2.5-pro" in runner.calls[0][0]


async def test_chat_is_a_server_of_the_question(tmp_path: Path) -> None:
    hook = Webhook(MemoryCredentials(), FakeReplier())
    door = ChatDoor(hook, "http://127.0.0.1:8080/chat/mcp")
    seen: list[str] = []

    def cli(env: Mapping[str, str]) -> None:
        server = json.loads(env["CHAT_AGENT_GEMINI_SETTINGS"])["mcpServers"]["chat"]
        assert server["httpUrl"] == "http://127.0.0.1:8080/chat/mcp"
        seen.append(server["headers"]["Authorization"].removeprefix("Bearer "))

    runner = FakeRunner(hook=cli)
    env = {**ENV, "CHAT_AGENT_REQUESTER": "ana@acme.example"}
    await agent(tmp_path, runner, chat=door).ask(GEMINI, "q", env, "")
    assert seen and door._open == {}


async def test_an_oauth_token_is_a_server_of_the_question_out_of_the_env(
    tmp_path: Path,
) -> None:
    servers: list[dict[str, Any]] = []

    def cli(env: Mapping[str, str]) -> None:
        settings = json.loads(env["CHAT_AGENT_GEMINI_SETTINGS"])
        servers.append(settings["mcpServers"]["metrics"])

    runner = FakeRunner(hook=cli)
    command = dataclasses.replace(GEMINI, tokens={"metrics": METRICS})
    env = {**ENV, "CHAT_AGENT_OAUTH_METRICS": "at-ana"}
    await agent(tmp_path, runner).ask(command, "q", env, "")
    assert servers == [
        {
            "httpUrl": "https://mcp.example.com/mcp",
            "headers": {"Authorization": "Bearer at-ana"},
        }
    ]
    assert "CHAT_AGENT_OAUTH_METRICS" not in runner.calls[0][1]
