import asyncio
import logging
from dataclasses import dataclass, field
from pathlib import Path

import pytest

from chat_agent.domain.plugins import refresh_every
from chat_agent.domain.ports import PluginError


@dataclass
class FakePlugins:
    commit: str = "abc123"
    failures: list[bool] = field(default_factory=list)
    refreshes: int = 0

    def root(self) -> Path:
        return Path("/plugins") / self.commit

    async def refresh(self) -> str:
        self.refreshes += 1
        if self.failures and self.failures.pop(0):
            raise PluginError("GitLab: 401")
        return self.commit


@dataclass
class StopAfter:
    rounds: int
    waits: list[float] = field(default_factory=list)

    async def __call__(self, seconds: float) -> None:
        if len(self.waits) == self.rounds:
            raise asyncio.CancelledError
        self.waits.append(seconds)


async def test_refreshes_every_interval_and_survives_failures(
    caplog: pytest.LogCaptureFixture,
) -> None:
    plugins = FakePlugins(failures=[True, False])
    sleep = StopAfter(rounds=2)
    with caplog.at_level(logging.INFO), pytest.raises(asyncio.CancelledError):
        await refresh_every(plugins, 300, sleep)
    assert sleep.waits == [300, 300]
    assert plugins.refreshes == 2
    assert "marketplace refresh failed" in caplog.text
    assert "marketplace at abc123" in caplog.text
