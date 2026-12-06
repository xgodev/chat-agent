"""`Plugins` cloned from the marketplace git repository, on any git host."""

import asyncio
import base64
import os
import shutil
import subprocess
import threading
from pathlib import Path

from chat_agent.domain.ports import PluginError


def auth_header(token: str) -> str:
    """HTTP header that hands `token` to the git host (GitHub, GitLab and others).

    The user name is ignored by hosts that take an access token as the password.
    """
    pair = base64.b64encode(f"x-access-token:{token}".encode()).decode()
    return f"Authorization: Basic {pair}"


class GitMarketplace:
    """Keeps one folder per commit under `base_dir` and points `root()` at the newest.

    A refresh clones the new commit into its own folder and only then swaps the pointer,
    so a question that already resolved `root()` keeps reading an untouched folder. Folders
    older than the previous version are deleted. The token travels in an HTTP header set
    through git's environment, never in the URL, a command line, the folder or an error.
    """

    def __init__(
        self, base_dir: Path, url: str, ref: str, token: str | None = None
    ) -> None:
        self._base = base_dir
        self._url = url
        self._ref = ref
        self._token = token
        self._lock = threading.Lock()
        self._loaded: list[str] = []

    def root(self) -> Path:
        """Folder of the loaded commit; raise `PluginError` before the first refresh."""
        if not self._loaded:
            raise PluginError("the marketplace is not downloaded yet")
        return self._base / self._loaded[-1]

    async def refresh(self) -> str:
        """Clone the head of `ref` when it changed; return the loaded commit."""
        return await asyncio.to_thread(self._sync)

    def _sync(self) -> str:
        with self._lock:
            commit = self._head()
            if self._loaded and self._loaded[-1] == commit:
                return commit
            if not (self._base / commit).is_dir():
                commit = self._clone()
            self._loaded = [*self._loaded, commit][-2:]
            self._prune()
            return commit

    def _git(self, action: str, *args: str) -> str:
        env = {**os.environ, "GIT_TERMINAL_PROMPT": "0"}
        if self._token is not None:
            # In the environment, not in `-c`: other users read command lines, not this.
            env |= {
                "GIT_CONFIG_COUNT": "1",
                "GIT_CONFIG_KEY_0": "http.extraHeader",
                "GIT_CONFIG_VALUE_0": auth_header(self._token),
            }
        result = subprocess.run(
            ["git", action, *args], capture_output=True, text=True, env=env, check=False
        )
        if result.returncode != 0:
            raise PluginError(f"git {action} failed: {result.stderr.strip()}")
        return result.stdout

    def _head(self) -> str:
        output = self._git("ls-remote", self._url, f"refs/heads/{self._ref}")
        if not output.strip():
            raise PluginError(f"ref {self._ref} not found in the marketplace")
        return output.split()[0]

    def _clone(self) -> str:
        self._base.mkdir(parents=True, exist_ok=True)
        staging = self._base / ".clone.tmp"
        shutil.rmtree(staging, ignore_errors=True)
        self._git(
            "clone",
            "-q",
            "--depth",
            "1",
            "--branch",
            self._ref,
            self._url,
            str(staging),
        )
        commit = self._git("-C", str(staging), "rev-parse", "HEAD").strip()
        shutil.rmtree(staging / ".git")
        target = self._base / commit
        if target.is_dir():
            shutil.rmtree(staging)
        else:
            staging.rename(target)
        return commit

    def _prune(self) -> None:
        for folder in self._base.iterdir():
            if folder.name not in self._loaded:
                shutil.rmtree(folder)
