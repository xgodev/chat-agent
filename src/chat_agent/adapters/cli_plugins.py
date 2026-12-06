"""Plugins of other marketplaces, installed in the config of the Claude CLI itself."""

import asyncio
import json
import logging
import subprocess
from collections.abc import Callable, Collection, Mapping
from pathlib import Path
from typing import Any

from chat_agent.adapters.marketplace import dependencies
from chat_agent.domain.ports import PluginError, Plugins

logger = logging.getLogger(__name__)

Cli = Callable[[list[str]], str]
"""Runs `claude <args>` and returns what it printed; raises `PluginError` on failure."""


def cli_runner(cli: Path) -> Cli:
    """A `Cli` that runs the `claude` commands through `cli` (the agent's CLI, see
    `SdkAgent`), so the plugins land in the config that the questions' CLI reads."""

    def run(
        args: list[str],
    ) -> str:  # pragma: no cover  # reason: runs the real CLI, which reaches GitHub
        try:
            done = subprocess.run(
                [str(cli), *args],
                capture_output=True,
                text=True,
                timeout=300,
                check=False,
            )
        except (OSError, subprocess.TimeoutExpired) as error:
            raise PluginError(f"claude {' '.join(args)}: {error}") from error
        if done.returncode != 0:
            output = (done.stderr or done.stdout).strip()
            raise PluginError(f"claude {' '.join(args)}: {output[-500:]}")
        return done.stdout

    return run


class CliPlugins:
    """The tenant's marketplace plus the plugins its plugins depend on.

    Each tenant plugin declares, in the `dependencies` of its `plugin.json`, plugins of
    other marketplaces (superpowers, dev@xgodev); the CLI turns off a plugin whose
    dependency is not installed in its config. On every refresh the declared list is
    read again from the loaded copy, so a new plugin brings its dependencies with it,
    and each one is installed (user scope) and updated. `sources` maps a marketplace name
    to what `claude plugin marketplace add` takes. Of each marketplace in `whole`, every
    plugin it lists is installed, declared or not (a new one comes on the next refresh).
    A failure there is logged and the plugins already installed stay.
    """

    def __init__(
        self,
        inner: Plugins,
        sources: Mapping[str, str],
        cli: Cli,
        whole: Collection[str] = (),
    ) -> None:
        self._inner = inner
        self._sources = sources
        self._cli = cli
        self._whole = [name for name in sources if name in whole]
        self._installed: list[Path] = []
        # `/sync` may land while the periodic refresh runs the CLI.
        self._lock = asyncio.Lock()

    def root(self) -> Path:
        """Folder of the tenant's marketplace loaded now."""
        return self._inner.root()

    def installed(self) -> list[Path]:
        """Folders of the plugins of the `whole` marketplaces installed by the last
        refresh (in the agent's config): the Gemini questions link their skills."""
        return list(self._installed)

    async def download(self) -> str:
        """Only the tenant's marketplace, without the dependency plugins.

        Installing the dependencies runs the CLI a dozen times (each one a git fetch from
        GitHub) and takes minutes: at startup it would hold the server past the liveness
        probe, so the bot serves after this and `refresh` installs them in the background.
        """
        return await self._inner.refresh()

    async def refresh(self) -> str:
        """Refresh the marketplace, then install and update every declared dependency.

        One refresh at a time: two would run the CLI on the same config at once.
        """
        async with self._lock:
            commit = await self._inner.refresh()
            try:
                await asyncio.to_thread(self._install, self._inner.root())
            except PluginError:
                logger.exception("dependency plugins refresh failed")
            return commit

    def _install(self, root: Path) -> None:
        declared = dependencies(root)
        known = [dep for dep in declared if dep.marketplace in self._sources]
        marketplaces = dict.fromkeys(
            [*(dep.marketplace for dep in known), *self._whole]
        )
        if marketplaces:
            self._replace_moved(marketplaces)
        for marketplace in marketplaces:
            self._cli(["plugin", "marketplace", "add", self._sources[marketplace]])
        if marketplaces:
            self._cli(["plugin", "marketplace", "update"])
        whole = self._whole_plugins()
        refs = [dep.ref for dep in known if dep.marketplace not in self._whole]
        missing = [
            dep.ref
            for dep in known
            if dep.marketplace in self._whole and dep.ref not in whole
        ]
        if missing:
            logger.warning(
                "dependency outside the marketplace (all of its plugins are installed): %s",
                ", ".join(missing),
            )
        for ref in [*refs, *whole]:
            self._cli(["plugin", "install", ref])
            self._cli(["plugin", "update", ref])
        if self._whole:
            self._installed = [
                Path(plugin["installPath"])
                for plugin in self._listing()["installed"]
                if plugin["scope"] == "user"
                and _marketplace(plugin["id"]) in self._whole
            ]
        unknown = [dep.ref for dep in declared if dep not in known]
        if unknown:
            raise PluginError(
                f"marketplace without a known source: {', '.join(unknown)}"
            )

    def _replace_moved(self, marketplaces: Collection[str]) -> None:
        """Remove each marketplace the config has from another source: the CLI refuses to
        add it again from the new one (xgodev moved to `xgodev/marketplace`)."""
        args = ["plugin", "marketplace", "list", "--json"]
        try:
            added = {
                str(entry["name"]): entry.get("repo")
                for entry in json.loads(self._cli(args))
            }
        except (ValueError, KeyError, TypeError, AttributeError) as error:
            raise PluginError(f"claude {' '.join(args)}: {error}") from error
        for name in marketplaces:
            if name in added and added[name] != self._sources[name]:
                self._cli(["plugin", "marketplace", "remove", name])

    def _whole_plugins(self) -> list[str]:
        """`name@marketplace` of every plugin the `whole` marketplaces list."""
        if not self._whole:
            return []
        listing = self._listing()
        refs = [str(plugin["id"]) for plugin in listing["installed"]]
        refs += [str(plugin["pluginId"]) for plugin in listing["available"]]
        return list(
            dict.fromkeys(ref for ref in refs if _marketplace(ref) in self._whole)
        )

    def _listing(self) -> dict[str, Any]:
        """`{installed, available}`; without `--available` the CLI prints only the
        installed list (seen in the pod on beta.48)."""
        args = ["plugin", "list", "--available", "--json"]
        try:
            listing: dict[str, Any] = json.loads(self._cli(args))
            listing["installed"] = list(listing["installed"])
            listing["available"] = list(listing["available"])
        except (ValueError, KeyError, TypeError) as error:
            raise PluginError(f"claude {' '.join(args)}: {error}") from error
        return listing


def _marketplace(ref: str) -> str:
    return ref.rpartition("@")[2]
