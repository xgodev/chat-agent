"""What runs on the agent's side: one question's CLI, with the user's credentials.

The bot starts this (script `chat-agent-session`) as the Claude CLI of each question and
of each `claude plugin` command. In the image a wrapper first switches to the `agent`
user, whose traffic to the metadata server the pod's iptables refuses, so nothing here reaches the pod's account. Everything of a question is created
here, by that user, and deleted at the end.
"""

import json
import os
import shutil
import signal
import subprocess
import sys
import tempfile
import threading
from collections.abc import Mapping, Sequence
from pathlib import Path
from types import FrameType
from typing import BinaryIO

import claude_agent_sdk
from claude_agent_sdk import project_key_for_directory

from chat_agent.domain.ports import FILES_FOLDER

BUNDLED_CLI = Path(claude_agent_sdk.__file__).parent / "_bundled" / "claude"
BOT_PREFIX = "CHAT_AGENT_"
INSTRUCTIONS = Path(__file__).with_name("agent_claude.md")
"""The image's copy of the bot's own CLAUDE.md: used when `INSTRUCTIONS_FILE_ENV`
names no readable file."""
INSTRUCTIONS_FILE_ENV = "CHAT_AGENT_INSTRUCTIONS_FILE"
"""The bot's instructions in the downloaded marketplace, copied into each
question's folder as `CLAUDE.md` or `GEMINI.md` (the CLI reads it there)."""

GCP_ENV = "CHAT_AGENT_GCP_CREDENTIALS"
ATTACHMENTS_ENV = "CHAT_AGENT_ATTACHMENTS"
"""Folder, written by the bot, with the files attached to the question's message."""
SESSION_DIR_ENV = "CHAT_AGENT_SESSION_DIR"
SESSION_ID_ENV = "CHAT_AGENT_SESSION_ID"
OUTPUT_ENV = "CHAT_AGENT_OUTPUT_DIR"
"""Folder, created by the bot, where the agent leaves the PNGs drawn for the answer."""
IA_ENV = "CHAT_AGENT_AGENT_IA"
"""`gemini` runs the Gemini CLI (`gemini` in PATH); unset runs the Claude CLI."""
GEMINI_LOGIN_ENV = "CHAT_AGENT_GEMINI_CREDENTIALS"
"""The user's `~/.gemini/oauth_creds.json` (the `/token gemini` they saved)."""
INSTRUCTIONS_ENV = "CHAT_AGENT_INSTRUCTIONS"
"""Gemini: the command's system prompt and context, appended to the bot's `GEMINI.md`."""
SKILLS_ENV = "CHAT_AGENT_SKILLS"
"""Gemini: the plugin folders (`os.pathsep`) whose `skills/*` the question links."""
GEMINI_SETTINGS_ENV = "CHAT_AGENT_GEMINI_SETTINGS"
GEMINI_PROJECT_ENV = "CHAT_AGENT_GEMINI_PROJECT"
"""Gemini: the tenant's Google Cloud project whose Gemini Code Assist answers (unset: none)."""
QUESTION_ENV = "CHAT_AGENT_QUESTION"
"""Gemini: the question, which goes to the CLI's stdin. OneAgent logs every node
process's command line, so it never goes on one."""
"""Gemini: the question folder's `.gemini/settings.json` (its MCP servers)."""
KEPT_BOT_ENV = (
    GCP_ENV,
    SESSION_DIR_ENV,
    SESSION_ID_ENV,
    OUTPUT_ENV,
    IA_ENV,
    GEMINI_LOGIN_ENV,
    INSTRUCTIONS_ENV,
    SKILLS_ENV,
    GEMINI_SETTINGS_ENV,
    GEMINI_PROJECT_ENV,
    INSTRUCTIONS_FILE_ENV,
    QUESTION_ENV,
)
GEMINI = "gemini"
GEMINI_USER_SETTINGS = {"security": {"auth": {"selectedType": "oauth-personal"}}}
INCOMING = "incoming.jsonl"
OUTGOING = "outgoing.jsonl"
OUTGOING_MODE = 0o644
"""The bot (another user) reads the transcript handed back."""
GKE_PLUGIN = "gke-gcloud-auth-plugin"
GIT_LOGINS = (
    ("https://gitlab.com", "oauth2", "GITLAB_TOKEN"),
    ("https://bitbucket.org", "x-bitbucket-api-token-auth", "BITBUCKET_TOKEN"),
)


def session_env(env: Mapping[str, str], secrets: Path) -> dict[str, str]:
    """The env of one question: the user's tokens, with gcloud, kubectl and git set up
    to use them.

    The GCP credential (the JSON `gcloud auth application-default login` writes) goes
    to a file in `secrets`, with a gcloud config and a kubeconfig of their own, so no
    question sees another user's login nor the pod's account in gcloud. The GKE plugin
    only reads that file with `--use_application_default_credentials` (without it, it
    asks gcloud for an active account, which a credential file does not make), so a
    wrapper that adds the flag comes first in PATH. Git gets a credential helper per
    host that answers with the user's token.
    """
    result = dict(env)
    credentials = result.pop(GCP_ENV, None)
    if credentials is not None:
        result.update(_gcp_env(credentials, secrets, result.get("PATH", "")))
    helpers = [
        (f"credential.{host}.helper", _git_helper(user, var))
        for host, user, var in GIT_LOGINS
        if var in result
    ]
    if helpers:
        result["GIT_CONFIG_COUNT"] = str(len(helpers))
        for index, (key, value) in enumerate(helpers):
            result[f"GIT_CONFIG_KEY_{index}"] = key
            result[f"GIT_CONFIG_VALUE_{index}"] = value
        result["GIT_TERMINAL_PROMPT"] = "0"
    return result


def _gcp_env(credentials: str, secrets: Path, path: str) -> dict[str, str]:
    adc = secrets / "application_default_credentials.json"
    adc.write_text(credentials, encoding="utf-8")
    adc.chmod(0o600)
    env = {
        "GOOGLE_APPLICATION_CREDENTIALS": str(adc),
        "CLOUDSDK_AUTH_CREDENTIAL_FILE_OVERRIDE": str(adc),
        "CLOUDSDK_CONFIG": str(secrets / "gcloud"),
        "KUBECONFIG": str(secrets / "kubeconfig"),
    }
    plugin = shutil.which(GKE_PLUGIN)
    if plugin is not None:
        bin_dir = secrets / "bin"
        bin_dir.mkdir()
        wrapper = bin_dir / GKE_PLUGIN
        wrapper.write_text(
            f'#!/bin/sh\nexec "{plugin}" --use_application_default_credentials "$@"\n',
            encoding="utf-8",
        )
        wrapper.chmod(0o755)
        env["PATH"] = f"{bin_dir}{os.pathsep}{path}"
    return env


def _git_helper(user: str, var: str) -> str:
    return (
        f"!f() {{ test \"$1\" = get && printf 'username={user}\\npassword=%s\\n'"
        f' "${var}"; }}; f'
    )


def agent_env(env: Mapping[str, str]) -> dict[str, str]:
    """`env` without the bot's own settings (`CHAT_AGENT_PLUGIN_TOKEN` among them), which
    the bot process passes down; only the user's GCP credential and the session
    handoff stay."""
    return {
        key: value
        for key, value in env.items()
        if not key.startswith(BOT_PREFIX) or key in KEPT_BOT_ENV
    }


def _projects(env: Mapping[str, str]) -> Path:
    """Where the CLI with `env` keeps transcripts, one folder per working directory."""
    config = env.get("CLAUDE_CONFIG_DIR") or str(
        Path(env.get("HOME") or Path.home()) / ".claude"
    )
    return Path(config) / "projects"


def _restore(handoff: Path, project: Path, name: str) -> None:
    """Put the saved transcript where the CLI resumes it from, as `name`."""
    incoming = handoff / INCOMING
    if incoming.exists():
        project.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(incoming, project / name)


def _hand_back(project: Path, handoff: Path) -> None:
    """Copy the newest transcript of the question's folder to the bot.

    The folder is new for each question, so it only holds this session (a resume
    that forks writes a new file, hence the newest)."""
    transcripts = sorted(project.glob("*.jsonl"), key=lambda path: path.stat().st_mtime)
    if transcripts:
        outgoing = handoff / OUTGOING
        shutil.copyfile(transcripts[-1], outgoing)
        outgoing.chmod(OUTGOING_MODE)


def instructions(path: str | None) -> str:
    """The bot's instructions: the file at `path` (the marketplace's copy) when it can be
    read, else the image's `INSTRUCTIONS`. Read on every question, so a new marketplace
    commit changes the next question without a new image."""
    if path:
        try:
            return Path(path).read_text(encoding="utf-8")
        except (OSError, UnicodeDecodeError):
            pass
    return INSTRUCTIONS.read_text(encoding="utf-8")


def _gemini(
    env: dict[str, str], workdir: Path, secrets: Path, instructions: str
) -> tuple[dict[str, str], Path]:
    """Set up one Gemini question; return its env and where its transcripts go.

    The user's login goes to a `HOME` of its own in `secrets` (the agent's `HOME` is
    shared by every question). The question's folder gets `GEMINI.md` (the bot's
    instructions plus `INSTRUCTIONS_ENV`), `.gemini/settings.json` and a link in
    `.gemini/skills` to every skill of the plugins, named `<plugin>-<skill>`.
    """
    home = secrets / "home"
    config = home / ".gemini"
    config.mkdir(parents=True)
    login = config / "oauth_creds.json"
    login.write_text(env.pop(GEMINI_LOGIN_ENV, ""), encoding="utf-8")
    login.chmod(0o600)
    (config / "settings.json").write_text(json.dumps(GEMINI_USER_SETTINGS))
    extra = env.pop(INSTRUCTIONS_ENV, "")
    if extra:
        instructions = f"{instructions.rstrip()}\n\n{extra}\n"
    (workdir / "GEMINI.md").write_text(instructions, encoding="utf-8")
    local = workdir / ".gemini"
    skills = local / "skills"
    skills.mkdir(parents=True)
    (local / "settings.json").write_text(env.pop(GEMINI_SETTINGS_ENV, "{}"))
    for plugin in filter(None, env.pop(SKILLS_ENV, "").split(os.pathsep)):
        folder = Path(plugin, "skills")
        if not folder.is_dir():  # a plugin that only brings MCP servers
            continue
        name = _plugin_name(Path(plugin))
        for skill in sorted(folder.iterdir()):
            (skills / f"{name}-{skill.name}").symlink_to(skill)
    project = env.pop(GEMINI_PROJECT_ENV, "")
    if project:
        env["GOOGLE_CLOUD_PROJECT"] = project
    env.update(
        HOME=str(home),
        GEMINI_CLI_TRUST_WORKSPACE="true",
        # The CLI relaunches itself with a bigger heap: a second node start (~14 s).
        GEMINI_CLI_NO_RELAUNCH="true",
    )
    return env, config / "tmp" / workdir.name / "chats"


def _plugin_name(plugin: Path) -> str:
    """The `name` of the plugin's manifest; else its folder's name. An installed plugin
    sits in a folder named after its version (`cache/xgodev/dev/2.0.0`)."""
    try:
        return str(
            json.loads((plugin / ".claude-plugin" / "plugin.json").read_text("utf-8"))[
                "name"
            ]
        )
    except (OSError, ValueError, KeyError, TypeError):
        return plugin.name


def run(
    args: Sequence[str],
    env: Mapping[str, str],
    cli: Path | None = None,
    stop: BinaryIO | None = None,
) -> int:
    """Run `cli` with `args` in an empty folder of its own and return its exit code.

     The folder gets the bot's `CLAUDE.md` (`instructions`): that it runs on a server,
     not on the asking user's machine, and, in `attachments/`, a copy of the files the bot
     left in the folder named by `ATTACHMENTS_ENV`, so they belong to this user. Stdin and stdout stay the caller's (the Agent SDK
     talks to the CLI through them).
     SIGTERM and SIGINT go to the CLI, so the folders are deleted when the SDK stops it.

     With a session handoff (`CHAT_AGENT_SESSION_DIR` and `CHAT_AGENT_SESSION_ID`), the
     saved transcript goes where the CLI resumes from, and at the end the new one goes
     back to the handoff folder; the CLI's copy is deleted.

     With `IA_ENV` = `gemini`, the Gemini CLI runs instead (`_gemini`), resuming from
     `session-*-<first 8 of the id>.jsonl`, the name it looks for. The bot cannot
     signal this process (it runs as another user), so, when `stop` (the bot's pipe)
     reaches its end, the Gemini CLI gets SIGTERM. Its stdin gets only `QUESTION_ENV`
    : with no `--prompt`, the CLI reads the question from there.
    """
    user_env = agent_env(env)
    handoff = user_env.pop(SESSION_DIR_ENV, None)
    session = user_env.pop(SESSION_ID_ENV, None)
    gemini = user_env.pop(IA_ENV, None) == GEMINI
    text = instructions(user_env.pop(INSTRUCTIONS_FILE_ENV, None))
    question = user_env.pop(QUESTION_ENV, "")
    with (
        tempfile.TemporaryDirectory(prefix="question-") as workdir,
        tempfile.TemporaryDirectory(prefix="credenciais-") as secrets,
    ):
        attachments = env.get(ATTACHMENTS_ENV)
        if attachments:
            shutil.copytree(attachments, Path(workdir) / FILES_FOLDER)
        full_env = session_env(user_env, Path(secrets))
        if gemini:
            full_env, project = _gemini(full_env, Path(workdir), Path(secrets), text)
            program = cli or Path(
                shutil.which(GEMINI, path=full_env.get("PATH")) or GEMINI
            )
            saved = f"session-retomada-{(session or '')[:8]}.jsonl"
        else:
            (Path(workdir) / "CLAUDE.md").write_text(text, encoding="utf-8")
            project = _projects(full_env) / project_key_for_directory(workdir)
            program = cli or BUNDLED_CLI
            saved = f"{session}.jsonl"
        if handoff is not None and session is not None:
            _restore(Path(handoff), project, saved)
        child = subprocess.Popen(
            [str(program), *args],
            cwd=workdir,
            env=full_env,
            stdin=subprocess.PIPE if gemini else None,
        )
        if child.stdin is not None:
            child.stdin.write(question.encode())
            child.stdin.close()
        if gemini and stop is not None:
            threading.Thread(
                target=_stop_on_eof, args=(stop, child), daemon=True
            ).start()

        def forward(signum: int, _: FrameType | None) -> None:
            child.send_signal(signum)

        previous = {sig: signal.signal(sig, forward) for sig in FORWARDED}
        try:
            return child.wait()
        finally:
            for sig, handler in previous.items():
                signal.signal(sig, handler)
            if handoff is not None and project.exists():
                _hand_back(project, Path(handoff))
                shutil.rmtree(project)


FORWARDED = (signal.SIGTERM, signal.SIGINT)


def _stop_on_eof(stop: BinaryIO, child: subprocess.Popen[bytes]) -> None:
    """Wait for the end of `stop`, then SIGTERM `child` if it still runs."""
    while stop.read(4096):
        pass
    if child.poll() is None:
        child.terminate()


def main() -> None:  # pragma: no cover  # reason: process entry point
    """Entry point of the `chat-agent-session` script.

    `stop` reads stdin unbuffered: a daemon thread blocked on the buffered
    `sys.stdin.buffer` holds its lock, and the interpreter aborts on it at exit
    ("Fatal Python error: _enter_buffered_busy", code -6)."""
    stop = open(sys.stdin.fileno(), "rb", buffering=0, closefd=False)  # noqa: SIM115  # reason: lives until exit, the daemon thread reads it
    sys.exit(run(sys.argv[1:], os.environ, stop=stop))
