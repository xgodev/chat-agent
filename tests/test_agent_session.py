import json
import os
import signal
import stat
import subprocess
import sys
import threading
from pathlib import Path

import pytest

from chat_agent.agent_session import agent_env, run, session_env


def fake_cli(tmp_path: Path, exit_code: int = 0) -> Path:
    """A CLI that writes its args, cwd, env and the credential file it got."""
    out = tmp_path / "saida.json"
    cli = tmp_path / "claude"
    cli.write_text(
        "#!/usr/bin/env python3\n"
        "import json, os, sys\n"
        "adc = os.environ.get('GOOGLE_APPLICATION_CREDENTIALS')\n"
        "json.dump({'args': sys.argv[1:], 'cwd': os.getcwd(), 'env': dict(os.environ),"
        " 'claude_md': open('CLAUDE.md').read(),"
        " 'adc': open(adc).read() if adc else None},"
        f" open({str(out)!r}, 'w'))\n"
        f"sys.exit({exit_code})\n"
    )
    cli.chmod(cli.stat().st_mode | stat.S_IEXEC)
    return cli


def test_run_starts_the_cli_in_a_folder_of_its_own_with_the_users_credentials(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setattr("shutil.which", lambda name: None)
    cli = fake_cli(tmp_path)
    env = {
        "PATH": os.environ["PATH"],
        "CLAUDE_CODE_OAUTH_TOKEN": "sk-ant-oat-ana",
        "CHAT_AGENT_GCP_CREDENTIALS": '{"a": 1}',
    }
    assert run(["--print", "-v"], env, cli) == 0
    seen = json.loads((tmp_path / "saida.json").read_text())
    assert seen["args"] == ["--print", "-v"]
    assert Path(seen["cwd"]).name.startswith("question-")
    assert not Path(seen["cwd"]).exists()
    assert "not on the computer of the person who asks" in seen["claude_md"]
    assert seen["adc"] == '{"a": 1}'
    assert not Path(seen["env"]["GOOGLE_APPLICATION_CREDENTIALS"]).exists()
    assert seen["env"]["CLAUDE_CODE_OAUTH_TOKEN"] == "sk-ant-oat-ana"


def test_the_marketplace_instructions_become_the_questions_claude_md(
    tmp_path: Path,
) -> None:
    text = tmp_path / "instructions.md"
    text.write_text("# Marketplace text\n", encoding="utf-8")
    env = {"PATH": os.environ["PATH"], "CHAT_AGENT_INSTRUCTIONS_FILE": str(text)}
    assert run([], env, fake_cli(tmp_path)) == 0
    seen = json.loads((tmp_path / "saida.json").read_text())
    assert seen["claude_md"] == "# Marketplace text\n"
    assert "CHAT_AGENT_INSTRUCTIONS_FILE" not in seen["env"]


def test_without_the_marketplace_file_the_images_instructions_are_used(
    tmp_path: Path,
) -> None:
    env = {
        "PATH": os.environ["PATH"],
        "CHAT_AGENT_INSTRUCTIONS_FILE": str(tmp_path / "missing.md"),
    }
    assert run([], env, fake_cli(tmp_path)) == 0
    seen = json.loads((tmp_path / "saida.json").read_text())
    assert "not on the computer of the person who asks" in seen["claude_md"]


def test_run_returns_the_exit_code_of_the_cli(tmp_path: Path) -> None:
    assert run([], {"PATH": os.environ["PATH"]}, fake_cli(tmp_path, 3)) == 3


def test_run_passes_sigterm_to_the_cli_and_cleans_up(tmp_path: Path) -> None:
    cli = tmp_path / "claude"
    cli.write_text(
        "#!/usr/bin/env python3\n"
        "import os, time\n"
        f"open({str(tmp_path / 'cwd')!r}, 'w').write(os.getcwd())\n"
        "time.sleep(30)\n"
    )
    cli.chmod(cli.stat().st_mode | stat.S_IEXEC)
    timer = threading.Timer(1.0, os.kill, (os.getpid(), signal.SIGTERM))
    timer.start()
    assert run([], {"PATH": os.environ["PATH"]}, cli) == -signal.SIGTERM
    assert not Path((tmp_path / "cwd").read_text()).exists()


def test_agent_env_drops_the_bot_settings_and_keeps_the_gcp_credential() -> None:
    env = agent_env(
        {
            "CHAT_AGENT_PLUGIN_TOKEN": "glpat-do-bot",
            "CHAT_AGENT_TOKEN_PROJECT": "token-project",
            "CHAT_AGENT_GCP_CREDENTIALS": "{}",
            "CHAT_AGENT_OUTPUT_DIR": "/tmp/imagens-1",
            "CLAUDE_CODE_OAUTH_TOKEN": "sk",
            "PATH": "/bin",
        }
    )
    assert env == {
        "CHAT_AGENT_GCP_CREDENTIALS": "{}",
        "CHAT_AGENT_OUTPUT_DIR": "/tmp/imagens-1",
        "CLAUDE_CODE_OAUTH_TOKEN": "sk",
        "PATH": "/bin",
    }


def test_gcp_credential_becomes_a_file_with_gcloud_and_kubectl_of_its_own(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    plugin = tmp_path / "gke-gcloud-auth-plugin"
    plugin.write_text("")
    monkeypatch.setattr("shutil.which", lambda name: str(plugin))
    env = session_env({"CHAT_AGENT_GCP_CREDENTIALS": '{"a": 1}'}, tmp_path)
    adc = tmp_path / "application_default_credentials.json"
    assert adc.read_text() == '{"a": 1}'
    assert "CHAT_AGENT_GCP_CREDENTIALS" not in env
    assert env["GOOGLE_APPLICATION_CREDENTIALS"] == str(adc)
    assert env["CLOUDSDK_AUTH_CREDENTIAL_FILE_OVERRIDE"] == str(adc)
    assert env["CLOUDSDK_CONFIG"] == str(tmp_path / "gcloud")
    assert env["KUBECONFIG"] == str(tmp_path / "kubeconfig")
    assert env["PATH"].startswith(str(tmp_path / "bin"))
    wrapper = (tmp_path / "bin" / "gke-gcloud-auth-plugin").read_text()
    assert f'exec "{plugin}" --use_application_default_credentials "$@"' in wrapper


def test_git_answers_with_the_users_token_per_host(tmp_path: Path) -> None:
    env = session_env(
        {"GITLAB_TOKEN": "glpat-a", "BITBUCKET_TOKEN": "ATATT-b"}, tmp_path
    )
    assert env["GIT_CONFIG_COUNT"] == "2"
    assert env["GIT_CONFIG_KEY_0"] == "credential.https://gitlab.com.helper"
    assert "username=oauth2" in env["GIT_CONFIG_VALUE_0"]
    assert '"$GITLAB_TOKEN"' in env["GIT_CONFIG_VALUE_0"]
    assert env["GIT_CONFIG_KEY_1"] == "credential.https://bitbucket.org.helper"
    assert "username=x-bitbucket-api-token-auth" in env["GIT_CONFIG_VALUE_1"]
    assert env["GIT_TERMINAL_PROMPT"] == "0"


def test_without_tokens_env_is_kept_as_is(tmp_path: Path) -> None:
    assert session_env({"CLAUDE_CODE_OAUTH_TOKEN": "sk"}, tmp_path) == {
        "CLAUDE_CODE_OAUTH_TOKEN": "sk"
    }


def test_attached_files_are_copied_to_the_question_folder(tmp_path: Path) -> None:
    shared = tmp_path / "attachments-of-the-agent"
    shared.mkdir()
    (shared / "report.pdf").write_bytes(b"%PDF sales")
    out = tmp_path / "attachments.json"
    cli = tmp_path / "claude"
    cli.write_text(
        "#!/usr/bin/env python3\n"
        "import json, os\n"
        "json.dump({n: open(os.path.join('attachments', n)).read()"
        " for n in os.listdir('attachments')},"
        f" open({str(out)!r}, 'w'))\n"
    )
    cli.chmod(cli.stat().st_mode | stat.S_IEXEC)
    env = {"PATH": os.environ["PATH"], "CHAT_AGENT_ATTACHMENTS": str(shared)}
    assert run([], env, cli) == 0
    assert json.loads(out.read_text()) == {"report.pdf": "%PDF sales"}


def test_without_attached_files_there_is_no_attachments_folder(
    tmp_path: Path,
) -> None:
    out = tmp_path / "tem.txt"
    cli = tmp_path / "claude"
    cli.write_text(
        "#!/usr/bin/env python3\n"
        "import os\n"
        f"open({str(out)!r}, 'w').write(str(os.path.exists('attachments')))\n"
    )
    cli.chmod(cli.stat().st_mode | stat.S_IEXEC)
    assert run([], {"PATH": os.environ["PATH"]}, cli) == 0
    assert out.read_text() == "False"


def session_cli(tmp_path: Path) -> Path:
    """A CLI that, like the real one, keeps the transcript of the session it is told
    (`--resume` or `--session-id`) under the config dir, keyed by its cwd; it records
    what it found there and the env it got."""
    cli = tmp_path / "claude"
    cli.write_text(
        f"#!{sys.executable}\n"
        "import json, os, pathlib, sys\n"
        "from claude_agent_sdk import project_key_for_directory\n"
        "args = dict(arg.split('=', 1) for arg in sys.argv[1:])\n"
        "session = args.get('--resume') or args['--session-id']\n"
        "config = os.environ.get('CLAUDE_CONFIG_DIR') or os.environ['HOME'] + '/.claude'\n"
        "project = pathlib.Path(config, 'projects', project_key_for_directory('.'))\n"
        "transcript = project / f'{session}.jsonl'\n"
        "before = transcript.read_text() if transcript.exists() else None\n"
        "project.mkdir(parents=True, exist_ok=True)\n"
        "transcript.write_text((before or '') + 'now\\n')\n"
        f"json.dump({{'before': before, 'project': str(project),"
        f" 'env': dict(os.environ)}}, open({str(tmp_path / 'visto.json')!r}, 'w'))\n"
    )
    cli.chmod(cli.stat().st_mode | stat.S_IEXEC)
    return cli


def handoff(tmp_path: Path, session: str, transcript: str | None) -> dict[str, str]:
    folder = tmp_path / "assunto"
    folder.mkdir()
    if transcript is not None:
        (folder / "incoming.jsonl").write_text(transcript)
    return {
        "PATH": os.environ["PATH"],
        "HOME": str(tmp_path / "home"),
        "CHAT_AGENT_SESSION_DIR": str(folder),
        "CHAT_AGENT_SESSION_ID": session,
    }


def test_a_saved_transcript_is_resumed_and_the_new_one_handed_back(
    tmp_path: Path,
) -> None:
    env = handoff(tmp_path, "s1", "before\n")
    assert run(["--resume=s1"], env, session_cli(tmp_path)) == 0
    seen = json.loads((tmp_path / "visto.json").read_text())
    assert seen["before"] == "before\n"
    assert seen["project"].startswith(str(tmp_path / "home" / ".claude" / "projects"))
    assert not Path(seen["project"]).exists()
    assert not any(key.startswith("CHAT_AGENT_SESSION") for key in seen["env"])
    saida = tmp_path / "assunto" / "outgoing.jsonl"
    assert saida.read_text() == "before\nnow\n"
    assert stat.S_IMODE(saida.stat().st_mode) == 0o644


def test_a_new_session_lives_in_the_config_dir_and_comes_back(tmp_path: Path) -> None:
    env = {**handoff(tmp_path, "new", None), "CLAUDE_CONFIG_DIR": str(tmp_path / "c")}
    assert run(["--session-id=new"], env, session_cli(tmp_path)) == 0
    seen = json.loads((tmp_path / "visto.json").read_text())
    assert seen["before"] is None
    assert seen["project"].startswith(str(tmp_path / "c" / "projects"))
    assert (tmp_path / "assunto" / "outgoing.jsonl").read_text() == "now\n"


def test_a_cli_that_saved_nothing_hands_nothing_back(tmp_path: Path) -> None:
    env = handoff(tmp_path, "new", None)
    assert run([], env, fake_cli(tmp_path)) == 0
    assert not (tmp_path / "assunto" / "outgoing.jsonl").exists()


def gemini_cli(tmp_path: Path) -> Path:
    """A Gemini CLI that records what the question gave it and, like the real one,
    resumes `--resume <id>` from `~/.gemini/tmp/<folder>/chats/session-*-<id8>.jsonl`
    and writes the session there."""
    cli = tmp_path / "gemini"
    cli.write_text(
        f"#!{sys.executable}\n"
        "import json, os, pathlib, sys\n"
        "home = pathlib.Path(os.environ['HOME'], '.gemini')\n"
        "skills = pathlib.Path('.gemini', 'skills')\n"
        "chats = home / 'tmp' / pathlib.Path.cwd().name / 'chats'\n"
        "args = sys.argv[1:]\n"
        "session = args[args.index('--resume') + 1] if '--resume' in args else None\n"
        "found = sorted(chats.glob(f'session-*-{session[:8]}.jsonl')) if session else []\n"
        "before = found[0].read_text() if found else None\n"
        "chats.mkdir(parents=True, exist_ok=True)\n"
        "(chats / 'session-2026-11-29T10-00-abcdefgh.jsonl').write_text("
        "(before or '') + 'now\\n')\n"
        "json.dump({'args': args, 'cwd': os.getcwd(), 'env': dict(os.environ),"
        " 'before': before, 'stdin': sys.stdin.read(),"
        " 'login': (home / 'oauth_creds.json').read_text(),"
        " 'login_mode': oct((home / 'oauth_creds.json').stat().st_mode & 0o777),"
        " 'user_settings': json.loads((home / 'settings.json').read_text()),"
        " 'gemini_md': open('GEMINI.md').read(),"
        " 'settings': json.loads(pathlib.Path('.gemini', 'settings.json').read_text()),"
        " 'skills': {p.name: os.readlink(p) for p in sorted(skills.iterdir())}},"
        f" open({str(tmp_path / 'visto.json')!r}, 'w'))\n"
    )
    cli.chmod(cli.stat().st_mode | stat.S_IEXEC)
    return cli


def gemini_env(tmp_path: Path) -> dict[str, str]:
    plugin = tmp_path / "marketplace" / "plugins" / "docs"
    (plugin / "skills" / "docs").mkdir(parents=True)
    (plugin / "skills" / "billing").mkdir()
    return {
        "PATH": os.environ["PATH"],
        "HOME": str(tmp_path / "home"),
        "CHAT_AGENT_AGENT_IA": "gemini",
        "CHAT_AGENT_GEMINI_CREDENTIALS": '{"refresh_token": "r-ana"}',
        "CHAT_AGENT_INSTRUCTIONS": "Answer briefly.",
        "CHAT_AGENT_GEMINI_PROJECT": "acme-ai",
        "CHAT_AGENT_SKILLS": str(plugin),
        "CHAT_AGENT_GEMINI_SETTINGS": '{"mcpServers": {"browser": {"command": "b"}}}',
    }


def test_a_gemini_question_runs_with_the_users_login_in_a_home_of_its_own(
    tmp_path: Path,
) -> None:
    env = gemini_env(tmp_path)
    assert run(["-p", "hi"], env, gemini_cli(tmp_path)) == 0
    seen = json.loads((tmp_path / "visto.json").read_text())
    assert seen["args"] == ["-p", "hi"]
    assert seen["env"]["HOME"] != env["HOME"]
    assert not Path(seen["env"]["HOME"]).exists()
    assert seen["login"] == '{"refresh_token": "r-ana"}'
    assert seen["login_mode"] == "0o600"
    assert seen["user_settings"] == {
        "security": {"auth": {"selectedType": "oauth-personal"}}
    }
    assert seen["env"]["GOOGLE_CLOUD_PROJECT"] == "acme-ai"
    assert seen["env"]["GEMINI_CLI_TRUST_WORKSPACE"] == "true"
    assert seen["env"]["GEMINI_CLI_NO_RELAUNCH"] == "true"
    assert not any(key.startswith("CHAT_AGENT_") for key in seen["env"])
    assert "not on the computer of the person who asks" in seen["gemini_md"]
    assert seen["gemini_md"].endswith("Answer briefly.\n")
    assert seen["settings"] == {"mcpServers": {"browser": {"command": "b"}}}
    skills = tmp_path / "marketplace" / "plugins" / "docs" / "skills"
    assert seen["skills"] == {
        "docs-billing": str(skills / "billing"),
        "docs-docs": str(skills / "docs"),
    }


def test_a_gemini_question_without_a_tenant_project_sets_none(tmp_path: Path) -> None:
    env = gemini_env(tmp_path)
    del env["CHAT_AGENT_GEMINI_PROJECT"]
    assert run(["-p", "hi"], env, gemini_cli(tmp_path)) == 0
    seen = json.loads((tmp_path / "visto.json").read_text())
    assert "GOOGLE_CLOUD_PROJECT" not in seen["env"]


def test_the_question_reaches_gemini_on_stdin_and_never_on_its_command_line(
    tmp_path: Path,
) -> None:
    """OneAgent logs every node command line: the question goes on stdin."""
    env = {**gemini_env(tmp_path), "CHAT_AGENT_QUESTION": "what is billing?"}
    assert run(["--model=flash"], env, gemini_cli(tmp_path)) == 0
    seen = json.loads((tmp_path / "visto.json").read_text())
    assert seen["stdin"] == "what is billing?"
    assert all("billing" not in arg for arg in seen["args"])
    assert "what is billing?" not in seen["env"].values()


def test_a_gemini_session_is_resumed_and_handed_back(tmp_path: Path) -> None:
    env = {**gemini_env(tmp_path), **handoff(tmp_path, "1234567890-ab", "before\n")}
    env["HOME"] = str(tmp_path / "home")
    assert run(["--resume", "1234567890-ab"], env, gemini_cli(tmp_path)) == 0
    seen = json.loads((tmp_path / "visto.json").read_text())
    assert seen["before"] == "before\n"
    assert (tmp_path / "assunto" / "outgoing.jsonl").read_text() == "before\nnow\n"


def test_a_new_gemini_session_comes_back(tmp_path: Path) -> None:
    env = {**gemini_env(tmp_path), **handoff(tmp_path, "new", None)}
    env["HOME"] = str(tmp_path / "home")
    assert run(["--session-id", "new"], env, gemini_cli(tmp_path)) == 0
    assert (tmp_path / "assunto" / "outgoing.jsonl").read_text() == "now\n"


def test_a_gemini_question_without_skills_nor_settings_still_runs(
    tmp_path: Path,
) -> None:
    env = gemini_env(tmp_path)
    del env["CHAT_AGENT_SKILLS"], env["CHAT_AGENT_INSTRUCTIONS"]
    env["CHAT_AGENT_GEMINI_SETTINGS"] = "{}"
    assert run([], env, gemini_cli(tmp_path)) == 0
    seen = json.loads((tmp_path / "visto.json").read_text())
    assert seen["skills"] == {}
    assert seen["settings"] == {}


def test_a_plugin_without_a_skills_folder_is_skipped(tmp_path: Path) -> None:
    """A marketplace plugin that only brings MCP servers has no `skills/`."""
    env = gemini_env(tmp_path)
    mcp_only = tmp_path / "marketplace" / "plugins" / "mcp-only"
    mcp_only.mkdir(parents=True)
    env["CHAT_AGENT_SKILLS"] += os.pathsep + str(mcp_only)
    assert run([], env, gemini_cli(tmp_path)) == 0
    seen = json.loads((tmp_path / "visto.json").read_text())
    assert set(seen["skills"]) == {"docs-billing", "docs-docs"}


def test_the_gemini_cli_is_found_in_path(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    gemini_cli(tmp_path)
    env = {
        **gemini_env(tmp_path),
        "PATH": f"{tmp_path}{os.pathsep}{os.environ['PATH']}",
    }
    monkeypatch.setenv("PATH", env["PATH"])
    assert run([], env) == 0
    assert (tmp_path / "visto.json").exists()


def test_an_installed_plugin_names_its_skills_after_its_manifest(
    tmp_path: Path,
) -> None:
    env = gemini_env(tmp_path)
    installed = tmp_path / "cache" / "xgodev" / "dev" / "2.0.0"
    (installed / "skills" / "dev").mkdir(parents=True)
    (installed / ".claude-plugin").mkdir()
    (installed / ".claude-plugin" / "plugin.json").write_text('{"name": "dev"}')
    env["CHAT_AGENT_SKILLS"] += os.pathsep + str(installed)
    assert run([], env, gemini_cli(tmp_path)) == 0
    seen = json.loads((tmp_path / "visto.json").read_text())
    assert seen["skills"]["dev-dev"] == str(installed / "skills" / "dev")
    assert "docs-docs" in seen["skills"]


def test_a_gemini_question_gets_the_marketplace_instructions(tmp_path: Path) -> None:
    text = tmp_path / "instructions.md"
    text.write_text("# Marketplace text\n", encoding="utf-8")
    env = {**gemini_env(tmp_path), "CHAT_AGENT_INSTRUCTIONS_FILE": str(text)}
    assert run(["-p", "hi"], env, gemini_cli(tmp_path)) == 0
    seen = json.loads((tmp_path / "visto.json").read_text())
    assert seen["gemini_md"] == "# Marketplace text\n\nAnswer briefly.\n"


def test_a_gemini_question_stops_when_the_bot_closes_its_stdin(tmp_path: Path) -> None:
    """The bot cannot signal the `agent` user: closing the pipe stops the CLI."""
    cli = tmp_path / "gemini"
    cli.write_text(
        f"#!{sys.executable}\n"
        "import os, time\n"
        f"open({str(tmp_path / 'cwd')!r}, 'w').write(os.getcwd())\n"
        "time.sleep(30)\n"
    )
    cli.chmod(cli.stat().st_mode | stat.S_IEXEC)
    read, write = os.pipe()
    os.write(write, b"anything the bot sends is ignored")
    timer = threading.Timer(1.0, os.close, (write,))
    timer.start()
    with os.fdopen(read, "rb") as stop:
        code = run([], gemini_env(tmp_path), cli, stop)
    assert code == -signal.SIGTERM
    assert not Path((tmp_path / "cwd").read_text()).exists()


def test_the_wrapper_exits_with_the_gemini_code_while_the_bot_keeps_its_stdin(
    tmp_path: Path,
) -> None:
    """The bot keeps the wrapper's stdin open; its exit must not abort on the
    thread still reading it (#45: "Fatal Python error: _enter_buffered_busy", -6)."""
    gemini_cli(tmp_path)
    env = {
        **gemini_env(tmp_path),
        "PATH": f"{tmp_path}{os.pathsep}{os.environ['PATH']}",
    }
    wrapper = subprocess.Popen(
        [sys.executable, "-c", "from chat_agent.agent_session import main; main()"],
        stdin=subprocess.PIPE,
        stderr=subprocess.PIPE,
        env=env,
    )
    try:
        code = wrapper.wait(timeout=30)
    finally:
        assert wrapper.stdin is not None and wrapper.stderr is not None
        wrapper.stdin.close()
        errors = wrapper.stderr.read().decode()
        wrapper.stderr.close()
    assert "Fatal Python error" not in errors
    assert code == 0


def test_the_atlassian_credential_reaches_the_cli(tmp_path: Path) -> None:
    env = {
        "PATH": os.environ["PATH"],
        "ATLASSIAN_API_TOKEN": "ATATT0a1b",
        "ATLASSIAN_EMAIL": "ana@acme.example",
    }
    assert run([], env, fake_cli(tmp_path)) == 0
    seen = json.loads((tmp_path / "saida.json").read_text())
    assert seen["env"]["ATLASSIAN_API_TOKEN"] == "ATATT0a1b"
    assert seen["env"]["ATLASSIAN_EMAIL"] == "ana@acme.example"
