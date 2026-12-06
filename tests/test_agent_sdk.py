import dataclasses
import json
import logging
import stat
from collections.abc import AsyncIterator, Callable
from pathlib import Path
from typing import Any

import pytest
from claude_agent_sdk import (
    ClaudeAgentOptions,
    ClaudeSDKError,
    ResultMessage,
    SystemMessage,
)

from chat_agent.adapters.agent_sdk import SdkAgent
from chat_agent.adapters.docs_index import DocsIndex
from chat_agent.adapters.gitlab_issues import GitLabIssues
from chat_agent.adapters.local import FixedPlugins, MemoryCredentials
from chat_agent.domain.credential import CredentialKind, OAuthServer
from chat_agent.domain.ports import AgentError, Answer, PluginError, Session
from chat_agent.domain.webhook import Webhook
from tests.conftest import DOCS, Named
from tests.test_webhook import FakeReplier

AGENT_CLI = Path("/usr/local/bin/claude-agent")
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


def result(
    text: str | None = "answer", is_error: bool = False, subtype: str = "success"
) -> ResultMessage:
    return ResultMessage(
        subtype=subtype,
        duration_ms=1,
        duration_api_ms=1,
        is_error=is_error,
        num_turns=1,
        session_id="s",
        result=text,
        errors=["estourou turnos"] if subtype != "success" else None,
    )


def mcp_server(options: ClaudeAgentOptions, name: str) -> dict[str, Any]:
    assert isinstance(options.mcp_servers, dict)
    server: dict[str, Any] = dict(options.mcp_servers[name])
    return server


class FakeQuery:
    def __init__(
        self,
        *messages: Any,
        error: Exception | None = None,
        cli: Callable[[ClaudeAgentOptions], None] | None = None,
    ) -> None:
        self.messages = messages
        self.error = error
        self.cli = cli
        self.calls: list[tuple[str, ClaudeAgentOptions]] = []

    def __call__(
        self, *, prompt: str, options: ClaudeAgentOptions
    ) -> AsyncIterator[Any]:
        self.calls.append((prompt, options))
        return self._stream(options)

    async def _stream(self, options: ClaudeAgentOptions) -> AsyncIterator[Any]:
        if self.error is not None:
            raise self.error
        for message in self.messages:
            yield message
        # Like the SDK, the CLI process (and `agent_session` behind it) only ends
        # when the stream does, after the result.
        if self.cli is not None:
            self.cli(options)


@pytest.fixture(autouse=True)
def marketplace(tmp_path: Path) -> None:
    folder = tmp_path / ".claude-plugin"
    folder.mkdir()
    plugins = [
        {"name": "team-docs", "source": "./plugins/team/docs"},
        {"name": "team-dev", "source": "./plugins/team/dev"},
    ]
    (folder / "marketplace.json").write_text(json.dumps({"plugins": plugins}))


async def test_ask_logs_time_turns_cost_and_tokens_of_the_result(
    tmp_path: Path, caplog: pytest.LogCaptureFixture
) -> None:
    message = ResultMessage(
        subtype="success",
        duration_ms=8200,
        duration_api_ms=7100,
        is_error=False,
        num_turns=4,
        session_id="s",
        total_cost_usd=0.0312,
        usage={
            "input_tokens": 12,
            "output_tokens": 340,
            "cache_read_input_tokens": 9000,
            "cache_creation_input_tokens": 1500,
        },
        result="secret of the question",
    )
    caplog.set_level(logging.INFO, logger="chat_agent.adapters.agent_sdk")
    await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, FakeQuery(message)).ask(
        DOCS, "question secret", {}, ""
    )
    assert caplog.messages == [
        (
            "result model=claude-haiku-5-5 duration_ms=8200 api_duration_ms=7100"
            " turns=4 cost_usd=0.0312 input_tokens=12 output_tokens=340"
            " cache_read_tokens=9000 cache_creation_tokens=1500 error=False"
        )
    ]


async def test_ask_logs_the_error_result_without_cost_or_usage(
    tmp_path: Path, caplog: pytest.LogCaptureFixture
) -> None:
    caplog.set_level(logging.INFO, logger="chat_agent.adapters.agent_sdk")
    with pytest.raises(AgentError):
        await SdkAgent(
            FixedPlugins(tmp_path),
            AGENT_CLI,
            FakeQuery(result(None, is_error=True, subtype="error_max_turns")),
        ).ask(DOCS, "q", {}, "")
    assert caplog.messages == [
        (
            "result model=claude-haiku-5-5 duration_ms=1 api_duration_ms=1"
            " turns=1 cost_usd=None input_tokens=None output_tokens=None"
            " cache_read_tokens=None cache_creation_tokens=None error=True"
        )
    ]


async def test_ask_returns_result_text_and_loads_every_marketplace_plugin(
    tmp_path: Path,
) -> None:
    fake = FakeQuery(
        SystemMessage(subtype="init", data={}), result("billing is the hub")
    )
    answer = await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake).ask(
        DOCS, "what is billing?", {"CLAUDE_CODE_OAUTH_TOKEN": "sk-ant-oat-ana"}, ""
    )
    assert answer == Answer("billing is the hub")
    prompt, options = fake.calls[0]
    root = tmp_path.resolve()
    assert prompt == "what is billing?"
    assert options.plugins == [
        {"type": "local", "path": str(root / "plugins/team/docs")},
        {"type": "local", "path": str(root / "plugins/team/dev")},
    ]
    assert options.cli_path == AGENT_CLI
    assert options.cwd is None
    assert options.system_prompt == "Answer briefly."
    assert options.tools == ["Skill", "Read"]
    assert options.allowed_tools == ["Skill", "Read"]
    assert options.permission_mode == "dontAsk"
    assert options.setting_sources == ["user", "project"]
    assert options.model == "claude-haiku-5-5"
    assert options.max_turns == 10
    env = dict(options.env)
    assert env.pop("CHAT_AGENT_OUTPUT_DIR").split("/")[-1].startswith("images-")
    env.pop("CHAT_AGENT_INSTRUCTIONS_FILE")
    assert env == {"CLAUDE_CODE_OAUTH_TOKEN": "sk-ant-oat-ana"}
    assert options.extra_args == {"no-session-persistence": None}
    assert options.mcp_servers == {}


async def test_the_marketplace_instructions_file_goes_to_the_agent(
    tmp_path: Path,
) -> None:
    fake = FakeQuery(result())
    await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake).ask(DOCS, "q", {}, "")
    assert dict(fake.calls[0][1].env)["CHAT_AGENT_INSTRUCTIONS_FILE"] == str(
        tmp_path / ".chat-agent" / "instructions.md"
    )


@pytest.mark.parametrize(
    ("message", "reason"),
    [
        (result(None, is_error=True, subtype="error_max_turns"), "estourou turnos"),
        (result("", is_error=True), "success"),
        (result(None), "success"),
    ],
)
async def test_ask_fails_on_error_result(
    tmp_path: Path, message: ResultMessage, reason: str
) -> None:
    with pytest.raises(AgentError, match=reason):
        await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, FakeQuery(message)).ask(
            DOCS, "q", {}, ""
        )


async def test_ask_fails_when_no_result_arrives(tmp_path: Path) -> None:
    with pytest.raises(AgentError, match="without a result"):
        await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, FakeQuery()).ask(
            DOCS, "q", {}, ""
        )


async def test_ask_wraps_sdk_errors(tmp_path: Path) -> None:
    with pytest.raises(AgentError, match="cli crashed"):
        await SdkAgent(
            FixedPlugins(tmp_path),
            AGENT_CLI,
            FakeQuery(error=ClaudeSDKError("cli crashed")),
        ).ask(DOCS, "q", {}, "")


async def test_ask_fails_without_marketplace_file(tmp_path: Path) -> None:
    (tmp_path / ".claude-plugin" / "marketplace.json").unlink()
    with pytest.raises(AgentError, match="invalid marketplace"):
        await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, FakeQuery(result())).ask(
            DOCS, "q", {}, ""
        )


async def test_context_goes_before_the_question(tmp_path: Path) -> None:
    fake = FakeQuery(result())
    await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake).ask(
        DOCS, "q", {}, "Falta: gcp."
    )
    prompt, options = fake.calls[0]
    assert prompt == "Falta: gcp.\n\nq"
    assert options.system_prompt == "Answer briefly."


async def test_attached_files_go_to_a_folder_the_agent_user_can_read(
    tmp_path: Path,
) -> None:
    seen: dict[str, object] = {}

    async def inspecting(
        *, prompt: str, options: ClaudeAgentOptions
    ) -> AsyncIterator[Any]:
        folder = Path(options.env["CHAT_AGENT_ATTACHMENTS"])
        seen["mode"] = stat.S_IMODE(folder.stat().st_mode)
        seen["files"] = {
            path.name: (path.read_bytes(), stat.S_IMODE(path.stat().st_mode))
            for path in folder.iterdir()
        }
        seen["folder"] = folder
        yield result()

    await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, inspecting).ask(
        DOCS, "q", {}, "", {"report.pdf": b"%PDF"}
    )
    assert seen["mode"] == 0o755
    assert seen["files"] == {"report.pdf": (b"%PDF", 0o644)}
    assert not Path(str(seen["folder"])).exists()


async def test_without_files_there_is_no_attachments_folder(tmp_path: Path) -> None:
    fake = FakeQuery(result())
    await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake).ask(DOCS, "q", {}, "")
    assert "CHAT_AGENT_ATTACHMENTS" not in fake.calls[0][1].env


async def test_browser_command_becomes_the_browser_mcp(tmp_path: Path) -> None:
    docs = tmp_path / "plugins" / "team" / "docs"
    docs.mkdir(parents=True)
    (docs / "SKILL.md").write_text("Read https://docs.acme.example/erp.")
    fake = FakeQuery(result())
    browser = Path("/usr/local/bin/browser-mcp")
    await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake, browser).ask(
        DOCS, "open the site", {"CLAUDE_CODE_OAUTH_TOKEN": "sk-ana"}, ""
    )
    options = fake.calls[0][1]
    assert options.mcp_servers == {
        "browser": {
            "type": "stdio",
            "command": "/usr/local/bin/browser-mcp",
            "args": [
                "--allowed-origins",
                "acme.example;*.acme.example;https://docs.acme.example",
            ],
        }
    }
    assert options.allowed_tools == ["Skill", "Read", "mcp__browser"]


async def test_the_tenant_sites_open_even_when_the_plugins_mention_no_site(
    tmp_path: Path,
) -> None:
    fake = FakeQuery(result())
    browser = Path("/usr/local/bin/browser-mcp")
    await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake, browser).ask(
        DOCS, "open the site", {}, ""
    )
    assert mcp_server(fake.calls[0][1], "browser")["args"] == [
        "--allowed-origins",
        "acme.example;*.acme.example",
    ]


class AgentSide:
    """What the agent user's side does with the handoff folder during a question."""

    def __init__(self, transcript: bytes | None = b"conversation") -> None:
        self.transcript = transcript
        self.folder: Path | None = None
        self.mode = 0
        self.received: bytes | None = None
        self.received_mode = 0

    def __call__(self, options: ClaudeAgentOptions) -> None:
        self.folder = Path(options.env["CHAT_AGENT_SESSION_DIR"])
        self.mode = stat.S_IMODE(self.folder.stat().st_mode)
        entrada = self.folder / "incoming.jsonl"
        if entrada.exists():
            self.received = entrada.read_bytes()
            self.received_mode = stat.S_IMODE(entrada.stat().st_mode)
        if self.transcript is not None:
            (self.folder / "outgoing.jsonl").write_bytes(self.transcript)


async def test_a_new_session_gets_its_id_and_brings_the_transcript_back(
    tmp_path: Path,
) -> None:
    side = AgentSide()
    fake = FakeQuery(result("hi"), cli=side)
    answer = await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake).ask(
        DOCS, "q", {"CLAUDE_CODE_OAUTH_TOKEN": "sk"}, "", session=Session("new-id")
    )
    assert answer == Answer("hi", Session("s", b"conversation"))
    options = fake.calls[0][1]
    assert options.session_id == "new-id"
    assert options.resume is None
    assert options.extra_args == {}
    assert options.env["CHAT_AGENT_SESSION_ID"] == "new-id"
    assert options.env["CLAUDE_CODE_OAUTH_TOKEN"] == "sk"
    assert side.received is None
    assert side.mode == 0o1733
    assert side.folder is not None
    assert not side.folder.exists()


async def test_a_saved_session_is_handed_to_the_agent_and_resumed(
    tmp_path: Path,
) -> None:
    side = AgentSide(b"before+now")
    fake = FakeQuery(result("hi"), cli=side)
    answer = await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake).ask(
        DOCS, "q", {}, "", session=Session("s", b"before", ia="gemini")
    )
    assert answer == Answer("hi", Session("s", b"before+now", ia="gemini"))
    options = fake.calls[0][1]
    assert options.resume == "s"
    assert options.session_id is None
    assert side.received == b"before"
    assert side.received_mode == 0o644


async def test_a_resumed_session_gets_this_questions_context_in_the_prompt(
    tmp_path: Path,
) -> None:
    """The CLI keeps the system prompt of a session's first question when resuming,
    so the context of each question (credentials saved since) goes with the question."""
    fake = FakeQuery(result("hi"), cli=AgentSide(b"before+now"))
    await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake).ask(
        DOCS, "q", {}, "Credenciais: jira.", session=Session("s", b"before")
    )
    prompt, options = fake.calls[0]
    assert options.resume == "s"
    assert options.system_prompt == "Answer briefly."
    assert prompt == "Credenciais: jira.\n\nq"


async def test_no_transcript_back_means_nothing_to_keep(tmp_path: Path) -> None:
    fake = FakeQuery(result("hi"), cli=AgentSide(None))
    answer = await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake).ask(
        DOCS, "q", {}, "", session=Session("new-id")
    )
    assert answer == Answer("hi")


async def test_issues_become_the_learn_mcp_and_the_requester_leaves_the_env(
    tmp_path: Path,
) -> None:
    fake = FakeQuery(result())
    issues = GitLabIssues(
        "https://gitlab.example.com", "acme/ai/marketplace", "glpat-bot"
    )
    await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake, issues=issues).ask(
        DOCS,
        "learn that billing changed",
        {"CLAUDE_CODE_OAUTH_TOKEN": "sk-ana", "CHAT_AGENT_REQUESTER": "ana@x.com"},
        "",
    )
    options = fake.calls[0][1]
    assert mcp_server(options, "learn")["type"] == "sdk"
    assert "mcp__learn" in options.allowed_tools
    assert "CHAT_AGENT_REQUESTER" not in options.env
    assert "glpat-bot" not in json.dumps(options.env)


def drawing(*names: str, size: int = 4) -> Callable[[ClaudeAgentOptions], None]:
    """A CLI that leaves `names` in the output folder, as the agent user would."""

    def cli(options: ClaudeAgentOptions) -> None:
        folder = Path(options.env["CHAT_AGENT_OUTPUT_DIR"])
        for name in names:
            (folder / name).write_bytes(name.encode().ljust(size, b"."))

    return cli


async def test_the_agent_gets_an_output_folder_it_can_write_and_not_list(
    tmp_path: Path,
) -> None:
    seen: dict[str, object] = {}

    def cli(options: ClaudeAgentOptions) -> None:
        folder = Path(options.env["CHAT_AGENT_OUTPUT_DIR"])
        seen["mode"] = stat.S_IMODE(folder.stat().st_mode)
        seen["folder"] = folder

    await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, FakeQuery(result(), cli=cli)).ask(
        DOCS, "q", {}, ""
    )
    assert seen["mode"] == 0o1733
    assert not Path(str(seen["folder"])).exists()


async def test_png_images_left_by_the_agent_come_back_in_name_order(
    tmp_path: Path,
) -> None:
    fake = FakeQuery(result(), cli=drawing("b.png", "a.png", "notas.txt"))
    answer = await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake).ask(
        DOCS, "q", {}, ""
    )
    assert answer.images == (b"a.png", b"b.png")


async def test_at_most_four_images_and_none_too_big(tmp_path: Path) -> None:
    names = [f"{index}.png" for index in range(6)]
    fake = FakeQuery(result(), cli=drawing(*names))
    answer = await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake).ask(
        DOCS, "q", {}, ""
    )
    assert answer.images == tuple(name.encode() for name in names[:4])
    big = FakeQuery(result(), cli=drawing("grande.png", size=5 * 1024 * 1024 + 1))
    answer = await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, big).ask(
        DOCS, "q", {}, ""
    )
    assert answer.images == ()


async def test_images_come_back_with_the_session_too(tmp_path: Path) -> None:
    fake = FakeQuery(result(), cli=drawing("a.png"))
    answer = await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake).ask(
        DOCS, "q", {}, "", session=Session("s1")
    )
    assert answer.images == (b"a.png",)


async def test_other_files_left_by_the_agent_come_back_by_name(tmp_path: Path) -> None:
    fake = FakeQuery(result(), cli=drawing("price.pdf", "a.png"))
    answer = await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake).ask(
        DOCS, "q", {}, ""
    )
    assert answer.files == {"price.pdf": b"price.pdf"}
    assert answer.images == (b"a.png",)


async def test_links_folders_and_too_big_files_stay_behind(tmp_path: Path) -> None:
    secret = tmp_path / "secret.pdf"
    secret.write_bytes(b"token")

    def cli(options: ClaudeAgentOptions) -> None:
        folder = Path(options.env["CHAT_AGENT_OUTPUT_DIR"])
        (folder / "link.pdf").symlink_to(secret)
        (folder / "pasta").mkdir()
        (folder / "grande.pdf").write_bytes(b"." * (20 * 1024 * 1024 + 1))

    answer = await SdkAgent(
        FixedPlugins(tmp_path), AGENT_CLI, FakeQuery(result(), cli=cli)
    ).ask(DOCS, "q", {}, "")
    assert answer.files == {}


async def test_the_docs_index_becomes_the_docs_mcp(tmp_path: Path) -> None:
    fake = FakeQuery(result())
    index = DocsIndex(Named(lambda texts, task: []), tmp_path / "v.db", Path("docs"))
    await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake, docs=index).ask(
        DOCS, "what is billing?", {}, ""
    )
    options = fake.calls[0][1]
    assert mcp_server(options, "docs")["type"] == "sdk"
    assert "mcp__docs" in options.allowed_tools


async def test_mcp_servers_of_the_plugins_are_allowed(tmp_path: Path) -> None:
    plugin = tmp_path / "plugins/team/docs"
    (plugin / ".claude-plugin").mkdir(parents=True)
    (plugin / ".claude-plugin/plugin.json").write_text(
        json.dumps({"name": "bus-stock"})
    )
    servers = {"bus-stock": {"type": "http", "url": "http://gw/mcp/bus-stock"}}
    (plugin / ".mcp.json").write_text(json.dumps({"mcpServers": servers}))
    fake = FakeQuery(result())
    await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake).ask(
        DOCS, "estoque?", {}, ""
    )
    _, options = fake.calls[0]
    assert options.allowed_tools == [
        "Skill",
        "Read",
        "mcp__plugin_bus-stock_bus-stock",
    ]


async def test_an_unreadable_plugin_mcp_file_fails_the_question(tmp_path: Path) -> None:
    plugin = tmp_path / "plugins/team/docs"
    plugin.mkdir(parents=True)
    (plugin / ".mcp.json").write_text("{")
    with pytest.raises(PluginError):
        await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, FakeQuery(result())).ask(
            DOCS, "estoque?", {}, ""
        )


async def test_chat_becomes_the_chat_mcp_of_the_question(tmp_path: Path) -> None:
    fake = FakeQuery(result())
    hook = Webhook(MemoryCredentials(), FakeReplier())
    await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake, chat=hook).ask(
        DOCS, "avisa o jean", {"CHAT_AGENT_REQUESTER": "ana@x.com"}, ""
    )
    options = fake.calls[0][1]
    assert mcp_server(options, "chat")["type"] == "sdk"
    assert "mcp__chat" in options.allowed_tools


async def test_an_oauth_token_becomes_its_mcp_server_and_leaves_the_env(
    tmp_path: Path,
) -> None:
    fake = FakeQuery(result())
    command = dataclasses.replace(DOCS, tokens={"metrics": METRICS})
    env = {"CLAUDE_CODE_OAUTH_TOKEN": "sk-ana", "CHAT_AGENT_OAUTH_METRICS": "at-ana"}
    await SdkAgent(FixedPlugins(tmp_path), AGENT_CLI, fake).ask(command, "q", env, "")
    options = fake.calls[0][1]
    assert mcp_server(options, "metrics") == {
        "type": "http",
        "url": "https://mcp.example.com/mcp",
        "headers": {"Authorization": "Bearer at-ana"},
    }
    assert "at-ana" not in json.dumps(options.env)
