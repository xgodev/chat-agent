"""Reads a copy of the tenant's marketplace: its plugins and what they depend on."""

import json
import re
from pathlib import Path
from typing import Any, NamedTuple

from chat_agent.domain.ports import PluginError


class Dependency(NamedTuple):
    """A plugin of another marketplace that a tenant plugin declares it needs."""

    name: str
    marketplace: str

    @property
    def ref(self) -> str:
        """`name@marketplace`, how the CLI names an installed plugin."""
        return f"{self.name}@{self.marketplace}"


def plugin_paths(root: Path) -> list[Path]:
    """Folders of every plugin the marketplace at `root` lists, in its order.

    Raise `PluginError` when the marketplace file is missing or unreadable.
    """
    return _listed(root)[1]


def plugin_mcp_tools(paths: list[Path]) -> list[str]:
    """`mcp__plugin_<plugin>_<server>` of every server in the plugins' `.mcp.json`.

    That is how the CLI names a plugin's MCP server in a tool name; a plugin without
    `.mcp.json` adds nothing. Raise `PluginError` when one is unreadable.
    """
    found: list[str] = []
    for path in paths:
        servers = path / ".mcp.json"
        if not servers.is_file():
            continue
        try:
            name = json.loads(
                (path / ".claude-plugin" / "plugin.json").read_text("utf-8")
            )["name"]
            declared = json.loads(servers.read_text("utf-8"))["mcpServers"]
        except (OSError, ValueError, KeyError, TypeError) as error:
            raise PluginError(f"invalid .mcp.json in {path}: {error}") from error
        found.extend(f"mcp__plugin_{name}_{server}" for server in declared)
    return found


_URL = re.compile(rb"(https?)://([A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+(?::[0-9]+)?)")


def plugin_origins(paths: list[Path]) -> list[str]:
    """Origins (`scheme://host[:port]`) of every URL written in the plugins' text files.

    These are the sites the plugins talk about, the only ones the browser may open.
    Binary files (with a NUL byte) are skipped; hosts are lowercased; sorted, once each.
    """
    found: set[str] = set()
    for path in paths:
        for file in path.rglob("*"):
            if not file.is_file():
                continue
            data = file.read_bytes()
            if b"\0" in data:
                continue
            for scheme, host in _URL.findall(data):
                found.add(f"{scheme.decode()}://{host.decode().lower()}")
    return sorted(found)


def dependencies(root: Path) -> list[Dependency]:
    """Every dependency on another marketplace the listed plugins declare, once each.

    A dependency inside the tenant's marketplace itself is left out: those plugins are
    loaded from `root` already. Raise `PluginError` when a manifest is missing or one
    entry of its `dependencies` is not `{name, marketplace?}`.
    """
    own, paths = _listed(root)
    found: list[Dependency] = []
    for path in paths:
        for dependency in _declared(path / ".claude-plugin" / "plugin.json", own):
            if dependency not in found:
                found.append(dependency)
    return found


def _listed(root: Path) -> tuple[str, list[Path]]:
    try:
        raw = json.loads(
            (root / ".claude-plugin" / "marketplace.json").read_text("utf-8")
        )
        paths = [(root / str(plugin["source"])).resolve() for plugin in raw["plugins"]]
        return str(raw.get("name", "")), paths
    except (OSError, ValueError, KeyError, TypeError, AttributeError) as error:
        raise PluginError(f"invalid marketplace in {root}: {error}") from error


def _declared(manifest: Path, own: str) -> list[Dependency]:
    try:
        entries: list[Any] = json.loads(manifest.read_text("utf-8")).get(
            "dependencies", []
        )
        declared = [
            Dependency(str(entry["name"]), str(entry.get("marketplace", own)))
            for entry in entries
        ]
    except (OSError, ValueError, KeyError, TypeError, AttributeError) as error:
        raise PluginError(f"invalid plugin.json in {manifest}: {error}") from error
    return [dependency for dependency in declared if dependency.marketplace != own]
