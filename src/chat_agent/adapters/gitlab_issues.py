"""What the bot learns: issues in the marketplace repository, opened by the bot itself
(its own GitLab token, never the asking user's)."""

import asyncio
import json
import urllib.error
import urllib.request
from collections.abc import Awaitable, Callable, Mapping
from dataclasses import dataclass
from typing import Any
from urllib.parse import quote, urlencode

from claude_agent_sdk import (
    McpSdkServerConfig,
    SdkMcpTool,
    create_sdk_mcp_server,
    tool,
)

Send = Callable[[str, str, Mapping[str, str], bytes | None], bytes]
"""(method, url, headers, JSON body or None) -> response body."""

PAGE = 100
"""Issues or notes per GitLab page."""

SERVER = "learn"
QUEUED = "Recorded in the queue."
REQUESTED = "Requested by {requester} in the chat."
"""Signs each request saved in an item; the closed-item notice reads who asked back from it."""


class IssueError(Exception):
    """GitLab refused or could not be reached."""


@dataclass(frozen=True)
class Opened:
    """A new item in the learning queue: what `record` opened and for whom."""

    iid: int
    title: str
    url: str
    requester: str


@dataclass(frozen=True)
class Closed:
    """A closed item of the queue: `closer` is the name of who closed it ("" when
    GitLab does not say) and `moved` is true when it was moved to another project."""

    iid: int
    title: str
    closed_at: str
    description: str
    closer: str
    moved: bool


OnOpen = Callable[[Opened], Awaitable[None]]
"""Told about every item `open` creates; it must not raise (the item already exists)."""


def urllib_send(
    method: str, url: str, headers: Mapping[str, str], body: bytes | None
) -> bytes:  # pragma: no cover  # reason: real network call
    """Call `url` and return the body; HTTP and network errors propagate."""
    request = urllib.request.Request(
        url, data=body, headers=dict(headers), method=method
    )
    with urllib.request.urlopen(request, timeout=30) as response:
        data: bytes = response.read()
        return data


class GitLabIssues:
    """Searches, opens and comments issues in `project` with the bot's token.

    `project` (the tenant's `issues_project`) is where every learning goes: skill
    knowledge, how to answer and problems of the bot.
    """

    def __init__(
        self,
        gitlab_url: str,
        project: str,
        token: str,
        send: Send = urllib_send,
        on_open: OnOpen | None = None,
    ) -> None:
        base = gitlab_url.rstrip("/")
        self._api = f"{base}/api/v4/projects/{quote(project, safe='')}"
        self._web = f"{base}/{project}/-/work_items"
        self._headers = {"PRIVATE-TOKEN": token, "Content-Type": "application/json"}
        self._send = send
        self._on_open = on_open

    def link(self, iid: int) -> str:
        """The page of item `iid`."""
        return f"{self._web}/{iid}"

    async def search(self, terms: str) -> list[dict[str, Any]]:
        """Open and closed issues matching `terms` (iid, state, title)."""
        query = urlencode({"state": "all", "search": terms, "per_page": 20})
        found = await self._call("GET", f"issues?{query}")
        return [
            {"iid": item["iid"], "state": item["state"], "title": item["title"]}
            for item in found
        ]

    async def closed_since(self, after: str) -> list[Closed]:
        """Closed issues updated after `after` (ISO time), oldest update first, every
        page."""
        found: list[Closed] = []
        page = 1
        while True:
            query = urlencode(
                {
                    "state": "closed",
                    "updated_after": after,
                    "order_by": "updated_at",
                    "sort": "asc",
                    "per_page": PAGE,
                    "page": page,
                }
            )
            batch = await self._call("GET", f"issues?{query}")
            found.extend(
                Closed(
                    iid=int(item["iid"]),
                    title=item["title"],
                    closed_at=item["closed_at"],
                    description=item.get("description") or "",
                    closer=(item.get("closed_by") or {}).get("name") or "",
                    moved=item.get("moved_to_id") is not None,
                )
                for item in batch
            )
            if len(batch) < PAGE:
                return found
            page += 1

    async def comments(self, iid: int) -> list[str]:
        """Comment texts of issue `iid`, oldest first, without GitLab's system notes."""
        query = urlencode({"sort": "asc", "order_by": "created_at", "per_page": PAGE})
        notes = await self._call("GET", f"issues/{iid}/notes?{query}")
        return [note["body"] for note in notes if not note.get("system")]

    async def open(self, title: str, description: str, requester: str = "") -> int:
        """Open an issue for `requester`, tell `on_open` and return its iid."""
        body = {"title": title, "description": description}
        created = await self._call("POST", "issues", body)
        iid = int(created["iid"])
        if self._on_open is not None:
            await self._on_open(Opened(iid, title, self.link(iid), requester))
        return iid

    async def comment(self, iid: int, text: str) -> None:
        """Add `text` to issue `iid`."""
        await self._call("POST", f"issues/{iid}/notes", {"body": text})

    async def _call(
        self, method: str, path: str, body: Mapping[str, str] | None = None
    ) -> Any:
        data = json.dumps(body).encode() if body is not None else None
        try:
            raw = await asyncio.to_thread(
                self._send, method, f"{self._api}/{path}", self._headers, data
            )
        except (urllib.error.URLError, OSError) as error:
            raise IssueError(f"GitLab: {error}") from error
        return json.loads(raw)


def learning_server(issues: GitLabIssues, requester: str) -> McpSdkServerConfig:
    """The `learn` MCP of one question: it runs in the bot's process, so the token
    stays out of the agent."""
    return create_sdk_mcp_server(SERVER, tools=learning_tools(issues, requester))


def learning_tools(issues: GitLabIssues, requester: str) -> list[SdkMcpTool[Any]]:
    """`search` and `record`; `requester` (the asking user's email) signs what is
    saved."""

    @tool(
        "search",
        "Searches the learning queue (open and closed) for an item that already covers"
        " the request.",
        {
            "type": "object",
            "properties": {"terms": {"type": "string"}},
            "required": ["terms"],
        },
    )
    async def search(args: dict[str, Any]) -> dict[str, Any]:
        try:
            found = await issues.search(args["terms"])
        except IssueError as error:
            return _text(str(error), error=True)
        return _text(json.dumps(found, ensure_ascii=False))

    @tool(
        "record",
        "Puts the request in the learning queue. With `iid`, adds to the item that"
        " already covers the subject; without it, opens a new one with `title`.",
        {
            "type": "object",
            "properties": {
                "title": {"type": "string"},
                "description": {
                    "type": "string",
                    "description": (
                        "what the person said, what the skill or the agent does today"
                        " and what must change"
                    ),
                },
                "iid": {"type": "integer"},
            },
            "required": ["description"],
        },
    )
    async def register(args: dict[str, Any]) -> dict[str, Any]:
        text = f"{args['description']}\n\n{REQUESTED.format(requester=requester)}"
        try:
            if args.get("iid"):
                await issues.comment(int(args["iid"]), text)
            elif args.get("title"):
                await issues.open(args["title"], text, requester)
            else:
                return _text("missing title (or iid)", error=True)
        except IssueError as error:
            return _text(str(error), error=True)
        return _text(QUEUED)

    return [search, register]


def _text(text: str, error: bool = False) -> dict[str, Any]:
    result: dict[str, Any] = {"content": [{"type": "text", "text": text}]}
    if error:
        result["is_error"] = True
    return result
