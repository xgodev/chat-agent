import json
import urllib.error
from collections.abc import Mapping
from dataclasses import dataclass, field
from typing import Any

import pytest

from chat_agent.adapters.gitlab_issues import (
    QUEUED,
    Closed,
    GitLabIssues,
    IssueError,
    Opened,
    learning_tools,
)

API = "https://gitlab.example.com/api/v4/projects"
MARKETPLACE = f"{API}/acme%2Fai%2Fmarketplace"


@dataclass
class FakeGitLab:
    down: bool = False
    calls: list[tuple[str, str, dict[str, str], Any]] = field(default_factory=list)

    def __call__(
        self, method: str, url: str, headers: Mapping[str, str], body: bytes | None
    ) -> bytes:
        self.calls.append(
            (method, url, dict(headers), json.loads(body) if body else None)
        )
        if self.down:
            raise urllib.error.URLError("timed out")
        if method == "GET":
            return json.dumps(
                [{"iid": 3, "state": "closed", "title": "billing", "web_url": "u"}]
            ).encode()
        return json.dumps({"iid": 7}).encode()


def issues(fake: FakeGitLab, told: list[Opened] | None = None) -> GitLabIssues:
    async def on_open(opened: Opened) -> None:
        assert told is not None
        told.append(opened)

    return GitLabIssues(
        "https://gitlab.example.com/",
        "acme/ai/marketplace",
        "glpat-bot",
        fake,
        on_open if told is not None else None,
    )


async def test_search_looks_at_open_and_closed_issues_with_the_bots_token() -> None:
    fake = FakeGitLab()
    found = await issues(fake).search("billing price")
    assert found == [{"iid": 3, "state": "closed", "title": "billing"}]
    method, url, headers, body = fake.calls[0]
    assert (method, body) == ("GET", None)
    assert url == f"{MARKETPLACE}/issues?state=all&search=billing+price&per_page=20"
    assert headers["PRIVATE-TOKEN"] == "glpat-bot"


async def test_open_and_comment_go_to_the_marketplace() -> None:
    fake = FakeGitLab()
    assert await issues(fake).open("title", "text") == 7
    await issues(fake).comment(3, "more")
    assert fake.calls[0][:2] == ("POST", f"{MARKETPLACE}/issues")
    assert fake.calls[0][3] == {"title": "title", "description": "text"}
    assert fake.calls[1][:2] == ("POST", f"{MARKETPLACE}/issues/3/notes")
    assert fake.calls[1][3] == {"body": "more"}


async def test_gitlab_down_raises_issue_error() -> None:
    with pytest.raises(IssueError, match="GitLab"):
        await issues(FakeGitLab(down=True)).search("x")


async def call(
    fake: FakeGitLab,
    name: str,
    args: dict[str, Any],
    told: list[Opened] | None = None,
) -> dict[str, Any]:
    tools = learning_tools(issues(fake, told), "ana@acme.example")
    handlers = {t.name: t.handler for t in tools}
    result: dict[str, Any] = await handlers[name](args)
    return result


def text(result: dict[str, Any]) -> str:
    return str(result["content"][0]["text"])


async def test_search_returns_what_gitlab_found() -> None:
    result = await call(FakeGitLab(), "search", {"terms": "billing"})
    assert json.loads(text(result)) == [
        {"iid": 3, "state": "closed", "title": "billing"}
    ]


async def test_record_opens_a_new_issue_signed_by_who_asked() -> None:
    fake = FakeGitLab()
    args = {"title": "Billing changed", "description": "it works like this now"}
    result = await call(fake, "record", args)
    assert text(result) == QUEUED
    assert fake.calls[0][3] == {
        "title": "Billing changed",
        "description": "it works like this now\n\nRequested by ana@acme.example in the chat.",
    }


async def test_record_with_iid_adds_to_the_issue_that_covers_it() -> None:
    fake = FakeGitLab()
    await call(fake, "record", {"iid": 3, "description": "de new"})
    assert fake.calls[0][1] == f"{MARKETPLACE}/issues/3/notes"


async def test_record_without_title_or_iid_is_an_error() -> None:
    result = await call(FakeGitLab(), "record", {"description": "x"})
    assert result["is_error"] is True
    assert FakeGitLab().calls == []


async def test_gitlab_failure_comes_back_as_a_tool_error() -> None:
    fake = FakeGitLab(down=True)
    found = await call(fake, "search", {"terms": "x"})
    saved = await call(fake, "record", {"title": "t", "description": "d"})
    assert found["is_error"] is True
    assert saved["is_error"] is True
    assert "GitLab" in text(saved)


async def test_tools_have_no_destination_field() -> None:
    for each in learning_tools(issues(FakeGitLab()), "ana@acme.example"):
        assert "onde" not in each.input_schema["properties"]


def test_link_is_the_work_item_page() -> None:
    assert issues(FakeGitLab()).link(7) == (
        "https://gitlab.example.com/acme/ai/marketplace/-/work_items/7"
    )


async def test_record_tells_on_open_about_the_new_item() -> None:
    told: list[Opened] = []
    await call(FakeGitLab(), "record", {"title": "Billing", "description": "d"}, told)
    assert told == [
        Opened(
            iid=7,
            title="Billing",
            url=issues(FakeGitLab()).link(7),
            requester="ana@acme.example",
        )
    ]


async def test_a_comment_on_an_existing_item_tells_no_one() -> None:
    told: list[Opened] = []
    await call(FakeGitLab(), "record", {"iid": 3, "description": "d"}, told)
    assert told == []


@dataclass
class PagedGitLab:
    """Answers each GET with the next of `pages`."""

    pages: list[list[dict[str, Any]]]
    urls: list[str] = field(default_factory=list)

    def __call__(
        self, method: str, url: str, headers: Mapping[str, str], body: bytes | None
    ) -> bytes:
        self.urls.append(url)
        return json.dumps(self.pages.pop(0)).encode()


def gitlab_issue(iid: int, **extra: Any) -> dict[str, Any]:
    return {
        "iid": iid,
        "title": f"item {iid}",
        "closed_at": "2026-12-05T11:00:00.000Z",
        "description": "text",
        "closed_by": {"name": "Joao Faria"},
        "moved_to_id": None,
        **extra,
    }


async def test_closed_since_reads_every_page_of_closed_issues() -> None:
    full = [gitlab_issue(n) for n in range(100)]
    fake = PagedGitLab([full, [gitlab_issue(100, closed_by=None, moved_to_id=9)]])
    found = await GitLabIssues(
        "https://gitlab.example.com", "acme/ai/marketplace", "t", fake
    ).closed_since("2026-12-05T10:00:00Z")
    assert [item.iid for item in found] == list(range(101))
    assert found[0] == Closed(
        iid=0,
        title="item 0",
        closed_at="2026-12-05T11:00:00.000Z",
        description="text",
        closer="Joao Faria",
        moved=False,
    )
    assert (found[100].closer, found[100].moved) == ("", True)
    query = (
        "state=closed&updated_after=2026-12-05T10%3A00%3A00Z&order_by=updated_at"
        "&sort=asc&per_page=100"
    )
    assert fake.urls == [
        f"{MARKETPLACE}/issues?{query}&page=1",
        f"{MARKETPLACE}/issues?{query}&page=2",
    ]


async def test_comments_are_oldest_first_without_system_notes() -> None:
    fake = PagedGitLab(
        [
            [
                {"body": "set status to Done", "system": True},
                {"body": "done", "system": False},
            ]
        ]
    )
    found = await GitLabIssues(
        "https://gitlab.example.com", "acme/ai/marketplace", "t", fake
    ).comments(8)
    assert found == ["done"]
    assert fake.urls == [
        f"{MARKETPLACE}/issues/8/notes?sort=asc&order_by=created_at&per_page=100"
    ]
