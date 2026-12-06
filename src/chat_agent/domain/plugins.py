"""Keeps the marketplace copy fresh while the bot runs."""

import asyncio
import logging
from collections.abc import Awaitable, Callable

from chat_agent.domain.ports import PluginError, Plugins

logger = logging.getLogger(__name__)

Sleep = Callable[[float], Awaitable[None]]


async def refresh_every(
    plugins: Plugins, seconds: float, sleep: Sleep = asyncio.sleep
) -> None:
    """Refresh forever, every `seconds`; a failed refresh is logged and the old copy stays."""
    while True:
        await sleep(seconds)
        try:
            commit = await plugins.refresh()
        except PluginError:
            logger.exception("marketplace refresh failed")
        else:
            logger.info("marketplace at %s", commit)
