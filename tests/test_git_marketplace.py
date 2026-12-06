import json
import logging
import subprocess
from pathlib import Path
from typing import Any

import pytest

from chat_agent.adapters.git_marketplace import GitMarketplace, auth_header
from chat_agent.domain.ports import PluginError


def git(cwd: Path, *args: str) -> str:
    return subprocess.run(
        ["git", *args], cwd=cwd, check=True, capture_output=True, text=True
    ).stdout.strip()


class Remote:
    """A local repository the marketplace clones from, through a file:// URL."""

    def __init__(self, tmp_path: Path) -> None:
        self.work = tmp_path / "work"
        self.work.mkdir()
        git(self.work, "init", "-q", "-b", "feature/x")
        git(self.work, "config", "user.email", "bot@example.com")
        git(self.work, "config", "user.name", "bot")
        self.url = self.work.as_uri()

    def push(self, text: str) -> str:
        return self.push_files({"plugins/docs/SKILL.md": text})

    def push_files(self, files: dict[str, str]) -> str:
        for name, content in files.items():
            path = self.work / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(content)
        git(self.work, "add", "-A")
        git(self.work, "commit", "-q", "-m", "push")
        return git(self.work, "rev-parse", "HEAD")


def marketplace_files(text: str) -> dict[str, str]:
    """A marketplace with one plugin that depends on a plugin of another marketplace."""
    return {
        "plugins/docs/SKILL.md": text,
        ".claude-plugin/marketplace.json": json.dumps(
            {"name": "acme", "plugins": [{"source": "./plugins/docs"}]}
        ),
        "plugins/docs/.claude-plugin/plugin.json": json.dumps(
            {
                "dependencies": [
                    {"name": "superpowers", "marketplace": "claude-plugins-official"}
                ]
            }
        ),
    }


def store(tmp_path: Path, remote: Remote, token: str | None = None) -> GitMarketplace:
    return GitMarketplace(tmp_path / "marketplace", remote.url, "feature/x", token)


def skill(root: Path) -> str:
    return (root / "plugins/docs/SKILL.md").read_text()


async def test_refresh_clones_the_head_of_the_ref(tmp_path: Path) -> None:
    remote = Remote(tmp_path)
    commit = remote.push("v1")
    marketplace = store(tmp_path, remote)
    assert await marketplace.refresh() == commit
    assert marketplace.root() == tmp_path / "marketplace" / commit
    assert skill(marketplace.root()) == "v1"
    assert not (marketplace.root() / ".git").exists()


async def test_refresh_without_change_keeps_the_folder(tmp_path: Path) -> None:
    remote = Remote(tmp_path)
    commit = remote.push("v1")
    marketplace = store(tmp_path, remote)
    await marketplace.refresh()
    (marketplace.root() / "marker").write_text("kept")
    assert await marketplace.refresh() == commit
    assert (marketplace.root() / "marker").read_text() == "kept"


async def test_new_commit_gets_new_folder_and_old_one_stays_intact(
    tmp_path: Path,
) -> None:
    remote = Remote(tmp_path)
    remote.push("v1")
    marketplace = store(tmp_path, remote)
    await marketplace.refresh()
    in_use = marketplace.root()
    commit = remote.push("v2")
    assert await marketplace.refresh() == commit
    assert skill(marketplace.root()) == "v2"
    assert skill(in_use) == "v1"


async def test_only_current_and_previous_versions_are_kept(tmp_path: Path) -> None:
    remote = Remote(tmp_path)
    (tmp_path / "marketplace").mkdir()
    (tmp_path / "marketplace" / "leftover").mkdir()
    marketplace = store(tmp_path, remote)
    commits = []
    for text in ("v1", "v2", "v3"):
        commits.append(remote.push(text))
        await marketplace.refresh()
    folders = sorted(path.name for path in (tmp_path / "marketplace").iterdir())
    assert folders == sorted(commits[1:])


async def test_back_to_a_kept_commit_reuses_its_folder(tmp_path: Path) -> None:
    remote = Remote(tmp_path)
    first = remote.push("v1")
    marketplace = store(tmp_path, remote)
    await marketplace.refresh()
    remote.push("v2")
    await marketplace.refresh()
    git(remote.work, "reset", "-q", "--hard", first)
    assert await marketplace.refresh() == first
    assert skill(marketplace.root()) == "v1"


async def test_failure_keeps_the_current_version(tmp_path: Path) -> None:
    remote = Remote(tmp_path)
    remote.push("v1")
    marketplace = store(tmp_path, remote)
    await marketplace.refresh()
    git(remote.work, "branch", "-q", "-m", "feature/x", "other")
    with pytest.raises(PluginError, match="ref feature/x not found"):
        await marketplace.refresh()
    assert skill(marketplace.root()) == "v1"


async def test_git_error_is_a_plugin_error_without_the_token(
    tmp_path: Path, caplog: pytest.LogCaptureFixture
) -> None:
    caplog.set_level(logging.DEBUG)
    marketplace = GitMarketplace(
        tmp_path / "marketplace",
        (tmp_path / "missing").as_uri(),
        "main",
        "secret-token",
    )
    with pytest.raises(PluginError, match="git ls-remote failed") as error:
        await marketplace.refresh()
    assert "secret-token" not in str(error.value)
    assert auth_header("secret-token") not in str(error.value)
    assert "secret-token" not in caplog.text


async def test_the_token_goes_in_a_header_never_in_the_url(tmp_path: Path) -> None:
    remote = Remote(tmp_path)
    commit = remote.push("v1")
    marketplace = store(tmp_path, remote, token="secret-token")
    assert await marketplace.refresh() == commit
    assert "secret-token" not in remote.url
    assert (
        "secret-token" not in (marketplace.root() / "plugins/docs/SKILL.md").read_text()
    )


def test_auth_header_is_basic_with_the_token() -> None:
    assert auth_header("t") == "Authorization: Basic eC1hY2Nlc3MtdG9rZW46dA=="


def test_root_before_first_download_fails(tmp_path: Path) -> None:
    remote = Remote(tmp_path)
    with pytest.raises(PluginError, match="not downloaded yet"):
        store(tmp_path, remote).root()


async def test_head_moving_to_a_kept_commit_during_the_clone_reuses_it(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    remote = Remote(tmp_path)
    first = remote.push("v1")
    marketplace = store(tmp_path, remote)
    await marketplace.refresh()
    remote.push("v2")
    await marketplace.refresh()
    git(remote.work, "reset", "-q", "--hard", first)
    monkeypatch.setattr(marketplace, "_head", lambda: "f" * 40)
    assert await marketplace.refresh() == first
    assert skill(marketplace.root()) == "v1"
    assert not (tmp_path / "marketplace" / ".clone.tmp").exists()


async def test_the_token_never_goes_on_a_command_line(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    remote = Remote(tmp_path)
    remote.push("v1")
    argv: list[list[str]] = []
    real = subprocess.run

    def spy(args: list[str], **kwargs: Any) -> Any:
        argv.append(args)
        return real(args, **kwargs)

    monkeypatch.setattr(subprocess, "run", spy)
    await store(tmp_path, remote, token="secret-token").refresh()
    assert argv
    assert not any(auth_header("secret-token") in " ".join(args) for args in argv)
