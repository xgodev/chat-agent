from pathlib import Path
from typing import Any

import pytest
import requests
from fastapi import FastAPI
from fastapi.testclient import TestClient

from chat_agent.adapters.docs_index import (
    NOT_READY,
    DocsIndex,
    EmbedError,
    Hit,
    NotReady,
    docs_tools,
)
from chat_agent.adapters.remote_docs import RemoteDocs, search_api
from chat_agent.domain.ports import PluginError
from tests.conftest import Named


class Failing:
    def __init__(self, error: Exception) -> None:
        self.error = error

    async def search(self, question: str, limit: int) -> list[Hit]:
        raise self.error


def indexer_client(index: Any) -> TestClient:
    app = FastAPI()
    app.include_router(search_api(index))
    return TestClient(app)


class ThroughApi:
    """A `requests` session that reaches the indexer's API in this process."""

    def __init__(self, client: TestClient) -> None:
        self.client = client
        self.calls: list[tuple[str, dict[str, Any], float]] = []

    def get(self, url: str, params: dict[str, Any], timeout: float) -> Any:
        self.calls.append((url, params, timeout))
        return self.client.get(url.removeprefix("http://indexer:8080"), params=params)


async def built_index(tmp_path: Path) -> DocsIndex:
    file = tmp_path / "indexer" / "docs" / "billing.md"
    file.parent.mkdir(parents=True)
    file.write_text("# Billing\nprice\n")
    index = DocsIndex(
        Named(lambda texts, task: [[1.0] for _ in texts]),
        tmp_path / "v.db",
        Path("docs"),
    )
    await index.update(tmp_path / "indexer")
    return index


async def test_the_hits_point_at_the_chat_instances_own_copy(tmp_path: Path) -> None:
    session = ThroughApi(indexer_client(await built_index(tmp_path)))
    remote = RemoteDocs(
        "http://indexer:8080/", session, lambda: tmp_path / "chat", Path("docs")
    )
    [hit] = await remote.search("price?", 3)
    assert hit == Hit(
        tmp_path / "chat" / "docs" / "billing.md", "billing.md", "Billing", "price", 1.0
    )
    assert session.calls == [
        ("http://indexer:8080/docs/search", {"question": "price?", "limit": 3}, 30.0)
    ]


async def test_search_docs_through_the_indexer_names_the_local_file(
    tmp_path: Path,
) -> None:
    session = ThroughApi(indexer_client(await built_index(tmp_path)))
    remote = RemoteDocs(
        "http://indexer:8080", session, lambda: tmp_path / "chat", Path("docs")
    )
    [search] = docs_tools(remote)
    result = await search.handler({"question": "price?"})
    text = result["content"][0]["text"]
    assert str(tmp_path / "chat" / "docs" / "billing.md") in text
    assert str(tmp_path / "indexer") not in text


async def test_before_the_first_index_the_agent_is_told_to_grep(
    tmp_path: Path,
) -> None:
    index = DocsIndex(Named(lambda texts, task: []), tmp_path / "v.db", Path("docs"))
    session = ThroughApi(indexer_client(index))
    remote = RemoteDocs("http://indexer:8080", session, lambda: tmp_path, Path("docs"))
    with pytest.raises(NotReady, match="grep"):
        await remote.search("x", 5)
    assert indexer_client(index).get("/docs/search?question=x").json() == {
        "detail": NOT_READY
    }


async def test_a_model_failure_in_the_indexer_is_an_embed_error(
    tmp_path: Path,
) -> None:
    session = ThroughApi(indexer_client(Failing(EmbedError("model broken"))))
    remote = RemoteDocs("http://indexer:8080", session, lambda: tmp_path, Path("docs"))
    with pytest.raises(EmbedError, match=r"failed \(500\): model broken"):
        await remote.search("x", 5)


async def test_an_answer_without_detail_keeps_its_text(tmp_path: Path) -> None:
    class Gateway:
        def get(self, url: str, params: dict[str, Any], timeout: float) -> Any:
            response = requests.Response()
            response.status_code = 502
            response._content = b"<html>bad gateway</html>"
            return response

    remote = RemoteDocs("http://indexer:8080", Gateway(), lambda: tmp_path, Path("d"))
    with pytest.raises(EmbedError, match="bad gateway"):
        await remote.search("x", 5)


async def test_an_unreachable_indexer_is_an_embed_error(tmp_path: Path) -> None:
    class Down:
        def get(self, url: str, params: dict[str, Any], timeout: float) -> Any:
            raise requests.ConnectionError("connection refused")

    remote = RemoteDocs("http://indexer:8080", Down(), lambda: tmp_path, Path("d"))
    with pytest.raises(EmbedError, match="cannot be reached: connection refused"):
        await remote.search("x", 5)


async def test_before_the_chat_has_its_marketplace_the_index_is_not_ready(
    tmp_path: Path,
) -> None:
    def no_copy() -> Path:
        raise PluginError("the marketplace is not downloaded yet")

    session = ThroughApi(indexer_client(await built_index(tmp_path)))
    remote = RemoteDocs("http://indexer:8080", session, no_copy, Path("docs"))
    with pytest.raises(NotReady, match="not downloaded"):
        await remote.search("x", 5)
