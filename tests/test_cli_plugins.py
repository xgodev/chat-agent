import asyncio
import json
from pathlib import Path

import pytest

from chat_agent.adapters.cli_plugins import CliPlugins
from chat_agent.adapters.local import FixedPlugins
from chat_agent.domain.ports import PluginError
from tests.test_marketplace import write_marketplace

SOURCES = {
    "claude-plugins-official": "anthropics/claude-plugins-official",
    "xgodev": "xgodev/marketplace",
}
SUPERPOWERS = {"name": "superpowers", "marketplace": "claude-plugins-official"}
XGODEV = {"name": "dev", "marketplace": "xgodev"}
CACHE = Path("/data/agent/.claude/plugins/cache")


class FakeCli:
    """As the real CLI (2.1.x): `claude plugin list --json` prints the list of installed
    plugins; with `--available`, `{installed, available}`, leaving the installed out of
    `available`."""

    def __init__(
        self,
        fail_on: str | None = None,
        installed: list[dict[str, str]] | None = None,
        available: list[str] | None = None,
        marketplaces: dict[str, str] | None = None,
    ) -> None:
        self.calls: list[list[str]] = []
        self.fail_on = fail_on
        self.installed = installed or []
        self.available = available or []
        self.marketplaces = marketplaces or {}

    def __call__(self, args: list[str]) -> str:
        self.calls.append(args)
        if self.fail_on is not None and self.fail_on in args:
            raise PluginError(f"claude {' '.join(args)}: failed")
        if args[:3] == ["plugin", "marketplace", "list"]:
            return json.dumps(
                [
                    {"name": name, "source": "github", "repo": repo}
                    for name, repo in self.marketplaces.items()
                ]
            )
        if args[:2] != ["plugin", "list"]:
            return ""
        if "--available" not in args:
            return json.dumps(self.installed)
        available = [
            {"pluginId": ref, "marketplaceName": ref.split("@")[1]}
            for ref in self.available
        ]
        return json.dumps({"installed": self.installed, "available": available})


def installed_at(ref: str, scope: str = "user") -> dict[str, str]:
    name, marketplace = ref.split("@")
    return {
        "id": ref,
        "scope": scope,
        "installPath": str(CACHE / marketplace / name / "2.0.0"),
    }


class CountingPlugins(FixedPlugins):
    def __init__(self, root: Path) -> None:
        super().__init__(root)
        self.refreshes = 0

    async def refresh(self) -> str:
        self.refreshes += 1
        return "abc"


def cli_plugins(tmp_path: Path, cli: FakeCli) -> tuple[CliPlugins, CountingPlugins]:
    inner = CountingPlugins(tmp_path)
    return CliPlugins(inner, SOURCES, cli), inner


def whole_xgodev(tmp_path: Path, cli: FakeCli) -> CliPlugins:
    return CliPlugins(CountingPlugins(tmp_path), SOURCES, cli, whole=["xgodev"])


async def test_refresh_installs_and_updates_every_dependency(tmp_path: Path) -> None:
    write_marketplace(tmp_path, {"dev": [SUPERPOWERS, XGODEV], "docs": [SUPERPOWERS]})
    cli = FakeCli()
    store, inner = cli_plugins(tmp_path, cli)
    assert await store.refresh() == "abc"
    assert inner.refreshes == 1
    assert store.root() == tmp_path
    assert cli.calls == [
        ["plugin", "marketplace", "list", "--json"],
        ["plugin", "marketplace", "add", "anthropics/claude-plugins-official"],
        ["plugin", "marketplace", "add", "xgodev/marketplace"],
        ["plugin", "marketplace", "update"],
        ["plugin", "install", "superpowers@claude-plugins-official"],
        ["plugin", "update", "superpowers@claude-plugins-official"],
        ["plugin", "install", "dev@xgodev"],
        ["plugin", "update", "dev@xgodev"],
    ]
    assert store.installed() == []


async def test_every_plugin_of_a_whole_marketplace_is_installed(
    tmp_path: Path,
) -> None:
    write_marketplace(tmp_path, {"dev": [SUPERPOWERS]})
    cli = FakeCli(
        installed=[installed_at("dev@xgodev")],
        available=[
            "ux-ui@xgodev",
            "skill-rules@xgodev",
            "other@claude-plugins-official",
        ],
    )
    store = whole_xgodev(tmp_path, cli)
    await store.refresh()
    assert cli.calls == [
        ["plugin", "marketplace", "list", "--json"],
        ["plugin", "marketplace", "add", "anthropics/claude-plugins-official"],
        ["plugin", "marketplace", "add", "xgodev/marketplace"],
        ["plugin", "marketplace", "update"],
        ["plugin", "list", "--available", "--json"],
        ["plugin", "install", "superpowers@claude-plugins-official"],
        ["plugin", "update", "superpowers@claude-plugins-official"],
        ["plugin", "install", "dev@xgodev"],
        ["plugin", "update", "dev@xgodev"],
        ["plugin", "install", "ux-ui@xgodev"],
        ["plugin", "update", "ux-ui@xgodev"],
        ["plugin", "install", "skill-rules@xgodev"],
        ["plugin", "update", "skill-rules@xgodev"],
        ["plugin", "list", "--available", "--json"],
    ]


async def test_installed_lists_the_folders_of_the_whole_marketplaces_plugins(
    tmp_path: Path,
) -> None:
    write_marketplace(tmp_path, {"dev": None})
    cli = FakeCli(
        installed=[
            installed_at("dev@xgodev"),
            installed_at("dev@xgodev", scope="project"),
            installed_at("ux-ui@xgodev"),
            installed_at("superpowers@claude-plugins-official"),
        ]
    )
    store = whole_xgodev(tmp_path, cli)
    assert store.installed() == []
    await store.refresh()
    assert store.installed() == [
        CACHE / "xgodev" / "dev" / "2.0.0",
        CACHE / "xgodev" / "ux-ui" / "2.0.0",
    ]


async def test_a_dependency_missing_from_a_whole_marketplace_is_only_logged(
    tmp_path: Path, caplog: pytest.LogCaptureFixture
) -> None:
    write_marketplace(
        tmp_path, {"dev": [{"name": "claude-plugin", "marketplace": "xgodev"}]}
    )
    cli = FakeCli(available=["dev@xgodev"])
    store = whole_xgodev(tmp_path, cli)
    await store.refresh()
    assert ["plugin", "install", "claude-plugin@xgodev"] not in cli.calls
    assert ["plugin", "install", "dev@xgodev"] in cli.calls
    assert "claude-plugin@xgodev" in caplog.text
    assert "dependency plugins refresh failed" not in caplog.text


async def test_an_unreadable_plugin_list_fails_the_refresh(
    tmp_path: Path, caplog: pytest.LogCaptureFixture
) -> None:
    write_marketplace(tmp_path, {"dev": None})

    def broken(args: list[str]) -> str:
        return "[]" if "marketplace" in args else "not json"

    store = CliPlugins(CountingPlugins(tmp_path), SOURCES, broken, whole=["xgodev"])
    assert await store.refresh() == "abc"
    assert "claude plugin list" in caplog.text
    assert "dependency plugins refresh failed" in caplog.text


async def test_dependency_failure_is_logged_and_keeps_the_marketplace_commit(
    tmp_path: Path, caplog: pytest.LogCaptureFixture
) -> None:
    write_marketplace(tmp_path, {"dev": [SUPERPOWERS]})
    store, _ = cli_plugins(tmp_path, FakeCli(fail_on="update"))
    assert await store.refresh() == "abc"
    assert "dependency plugins refresh failed" in caplog.text


async def test_a_new_plugin_dependency_is_installed_on_the_next_refresh(
    tmp_path: Path,
) -> None:
    write_marketplace(tmp_path, {"dev": [XGODEV]})
    cli = FakeCli()
    store, _ = cli_plugins(tmp_path, cli)
    await store.refresh()
    assert ["plugin", "install", "superpowers@claude-plugins-official"] not in cli.calls
    write_plugin_deps(tmp_path, "dev", [XGODEV, SUPERPOWERS])
    await store.refresh()
    assert ["plugin", "install", "superpowers@claude-plugins-official"] in cli.calls


async def test_no_dependency_runs_no_cli(tmp_path: Path) -> None:
    write_marketplace(tmp_path, {"dev": None})
    cli = FakeCli()
    store, _ = cli_plugins(tmp_path, cli)
    await store.refresh()
    assert cli.calls == []


async def test_unknown_marketplace_is_logged_after_installing_the_known_ones(
    tmp_path: Path, caplog: pytest.LogCaptureFixture
) -> None:
    write_marketplace(
        tmp_path, {"dev": [SUPERPOWERS, {"name": "x", "marketplace": "other"}]}
    )
    cli = FakeCli()
    store, _ = cli_plugins(tmp_path, cli)
    assert await store.refresh() == "abc"
    assert cli.calls[-1] == ["plugin", "update", "superpowers@claude-plugins-official"]
    assert "x@other" in caplog.text
    assert "dependency plugins refresh failed" in caplog.text


def write_plugin_deps(root: Path, source: str, deps: list[object]) -> None:
    manifest = root / source / ".claude-plugin" / "plugin.json"
    manifest.write_text(json.dumps({"name": source, "dependencies": deps}))


async def test_a_marketplace_added_from_another_source_is_removed_first(
    tmp_path: Path,
) -> None:
    write_marketplace(tmp_path, {"dev": [SUPERPOWERS, XGODEV]})
    cli = FakeCli(
        marketplaces={
            "xgodev": "xgodev/claude-plugin",
            "claude-plugins-official": "anthropics/claude-plugins-official",
        }
    )
    store, _ = cli_plugins(tmp_path, cli)
    await store.refresh()
    assert cli.calls[:4] == [
        ["plugin", "marketplace", "list", "--json"],
        ["plugin", "marketplace", "remove", "xgodev"],
        ["plugin", "marketplace", "add", "anthropics/claude-plugins-official"],
        ["plugin", "marketplace", "add", "xgodev/marketplace"],
    ]


async def test_an_unreadable_marketplace_list_fails_the_refresh(
    tmp_path: Path, caplog: pytest.LogCaptureFixture
) -> None:
    write_marketplace(tmp_path, {"dev": [SUPERPOWERS]})
    store = CliPlugins(CountingPlugins(tmp_path), SOURCES, lambda args: "not json")
    assert await store.refresh() == "abc"
    assert "claude plugin marketplace list" in caplog.text


class GatedPlugins(FixedPlugins):
    """Holds each refresh until `gate` opens, counting how many run at once."""

    def __init__(self, root: Path) -> None:
        super().__init__(root)
        self.entered = asyncio.Event()
        self.gate = asyncio.Event()
        self.active = 0
        self.most = 0

    async def refresh(self) -> str:
        self.active += 1
        self.most = max(self.most, self.active)
        self.entered.set()
        await self.gate.wait()
        self.active -= 1
        return "abc"


async def test_refreshes_run_one_at_a_time(tmp_path: Path) -> None:
    # /sync can land while the periodic refresh is installing plugins.
    write_marketplace(tmp_path, {"dev": [SUPERPOWERS]})
    inner = GatedPlugins(tmp_path)
    store = CliPlugins(inner, SOURCES, FakeCli())

    async def release() -> None:
        await inner.entered.wait()
        inner.gate.set()

    commits = await asyncio.gather(store.refresh(), store.refresh(), release())
    assert list(commits[:2]) == ["abc", "abc"]
    assert inner.most == 1
