"""The bot's MCP servers (`learn`, `docs`, `chat`) over HTTP, for agents that run
outside the bot's process (Gemini).

Each question gets a random token that carries the asking user's email; the agent
sends it as `Authorization: Bearer <token>`. The token exists only while its question
runs, so `record` signs with the right email and the GitLab token stays in the bot.
"""

import json
import secrets
from collections.abc import AsyncIterator, Callable
from contextlib import asynccontextmanager
from typing import Any

from claude_agent_sdk import McpSdkServerConfig
from mcp.server.streamable_http_manager import StreamableHTTPSessionManager
from starlette.types import Receive, Scope, Send

from chat_agent.adapters.chat_tools import chat_server
from chat_agent.adapters.docs_index import DocsIndex, docs_server
from chat_agent.adapters.gitlab_issues import GitLabIssues, learning_server
from chat_agent.domain.webhook import Webhook

DENIED = json.dumps({"detail": "invalid token"}).encode()


class McpDoor:
    """ASGI app mounted on the bot's server; `url` is how the agent reaches it and
    `server` makes the MCP server of a question from the asking user's email."""

    def __init__(self, url: str, server: Callable[[str], McpSdkServerConfig]) -> None:
        self._server = server
        self._url = url
        self._open: dict[str, StreamableHTTPSessionManager] = {}

    @asynccontextmanager
    async def question(self, requester: str) -> AsyncIterator[dict[str, Any]]:
        """The MCP server of one question, as the Gemini CLI's settings name it."""
        token = secrets.token_urlsafe(32)
        server = self._server(requester)["instance"]
        manager = StreamableHTTPSessionManager(
            app=server, stateless=True, json_response=True
        )
        async with manager.run():
            self._open[token] = manager
            try:
                yield {
                    "httpUrl": self._url,
                    "headers": {"Authorization": f"Bearer {token}"},
                }
            finally:
                del self._open[token]

    async def __call__(self, scope: Scope, receive: Receive, send: Send) -> None:
        headers = dict(scope.get("headers") or [])
        scheme, _, token = headers.get(b"authorization", b"").decode().partition(" ")
        manager = self._open.get(token) if scheme == "Bearer" else None
        if manager is None:
            await send(
                {
                    "type": "http.response.start",
                    "status": 401,
                    "headers": [(b"content-type", b"application/json")],
                }
            )
            await send({"type": "http.response.body", "body": DENIED})
            return
        await manager.handle_request(scope, receive, send)


class LearningDoor(McpDoor):
    """`learn`: what is saved is signed with the question's email."""

    def __init__(self, issues: GitLabIssues, url: str) -> None:
        super().__init__(url, lambda requester: learning_server(issues, requester))


class DocsDoor(McpDoor):
    """`docs`: the same server for every question."""

    def __init__(self, index: DocsIndex, url: str) -> None:
        super().__init__(url, lambda _: docs_server(index))


class ChatDoor(McpDoor):
    """`chat`: what is sent is signed with the question's email."""

    def __init__(self, webhook: Webhook, url: str) -> None:
        super().__init__(url, lambda requester: chat_server(webhook, requester))
