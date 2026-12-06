import json
from pathlib import Path

import pytest

from chat_agent.adapters.marketplace import (
    Dependency,
    dependencies,
    plugin_origins,
    plugin_paths,
)
from chat_agent.domain.ports import PluginError


def write_plugin(root: Path, source: str, deps: list[object] | None) -> None:
    folder = root / source / ".claude-plugin"
    folder.mkdir(parents=True)
    manifest: dict[str, object] = {"name": source}
    if deps is not None:
        manifest["dependencies"] = deps
    (folder / "plugin.json").write_text(json.dumps(manifest))


def write_marketplace(root: Path, plugins: dict[str, list[object] | None]) -> None:
    for source, deps in plugins.items():
        write_plugin(root, source, deps)
    folder = root / ".claude-plugin"
    folder.mkdir(parents=True, exist_ok=True)
    listed = [{"name": source, "source": f"./{source}"} for source in plugins]
    (folder / "marketplace.json").write_text(
        json.dumps({"name": "acme", "plugins": listed})
    )


def test_plugin_paths_lists_every_plugin_in_order(tmp_path: Path) -> None:
    write_marketplace(tmp_path, {"b": None, "a": None})
    assert plugin_paths(tmp_path) == [
        (tmp_path / "b").resolve(),
        (tmp_path / "a").resolve(),
    ]


def test_plugin_paths_fails_without_marketplace_file(tmp_path: Path) -> None:
    with pytest.raises(PluginError, match="invalid marketplace"):
        plugin_paths(tmp_path)


def test_dependencies_of_other_marketplaces_once_each_in_order(tmp_path: Path) -> None:
    superpowers = {"name": "superpowers", "marketplace": "claude-plugins-official"}
    xgodev = {"name": "dev", "marketplace": "xgodev"}
    write_marketplace(
        tmp_path,
        {
            "dev": [superpowers, xgodev],
            "docs": [superpowers, {"name": "dev"}],
            "util": [{"name": "dev", "marketplace": "acme"}],
            "billing": None,
        },
    )
    assert dependencies(tmp_path) == [
        Dependency("superpowers", "claude-plugins-official"),
        Dependency("dev", "xgodev"),
    ]
    assert dependencies(tmp_path)[1].ref == "dev@xgodev"


@pytest.mark.parametrize("bad", [["superpowers"], [{"marketplace": "x"}], "x"])
def test_dependencies_fail_on_an_unreadable_entry(tmp_path: Path, bad: object) -> None:
    write_marketplace(tmp_path, {"dev": bad})  # type: ignore[dict-item]  # reason: the malformed manifest under test
    with pytest.raises(PluginError, match="invalid plugin.json"):
        dependencies(tmp_path)


def test_dependencies_fail_on_a_missing_manifest(tmp_path: Path) -> None:
    write_marketplace(tmp_path, {"dev": None})
    (tmp_path / "dev/.claude-plugin/plugin.json").unlink()
    with pytest.raises(PluginError, match="invalid plugin.json"):
        dependencies(tmp_path)


def test_plugin_origins_are_the_sites_the_plugins_mention_once_each(
    tmp_path: Path,
) -> None:
    write_marketplace(tmp_path, {"a": None, "b": None})
    skill = tmp_path / "a" / "skills" / "x"
    skill.mkdir(parents=True)
    (skill / "SKILL.md").write_text(
        "See https://GitLab.com/group/repo and http://proxy.corp.example:8080/x."
        " Placeholder https://<host>/ and https://*.example.org stay out."
    )
    (tmp_path / "b" / "ref.yaml").write_text("url: https://gitlab.com/other")
    (tmp_path / "b" / "logo.png").write_bytes(b"\x89PNG\x00 https://binary.example")
    assert plugin_origins(plugin_paths(tmp_path)) == [
        "http://proxy.corp.example:8080",
        "https://gitlab.com",
    ]
