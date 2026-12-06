import asyncio
from collections.abc import Sequence
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

import numpy as np
import pytest
import requests

from chat_agent.adapters.docs_index import (
    CACHE,
    DOCUMENT,
    MAX_CHARS,
    MODEL_FILES,
    NOT_READY,
    PROMPTS,
    QUERY,
    REPO,
    REVISION,
    DocsIndex,
    EmbedError,
    NotReady,
    OnnxEmbedder,
    Section,
    docs_server,
    docs_tools,
    keep_indexed,
    sections,
)
from chat_agent.domain.ports import PluginError
from tests.conftest import Named

DOCS = Path("docs/references")
"""The tenant's docs folder inside the marketplace (`docs_path`)."""

WORDS = {
    "price": 0,
    "value": 0,
    "costs": 0,
    "stock": 1,
    "balance": 1,
    "order": 2,
    "purchase": 2,
}
"""Words of the same meaning share a dimension: the fake model's 'meaning'."""


@dataclass
class FakeModel:
    calls: list[tuple[list[str], str]] = field(default_factory=list)
    down: bool = False
    name: str = "fake"

    def __call__(self, texts: Sequence[str], task: str) -> list[list[float]]:
        self.calls.append((list(texts), task))
        if self.down:
            raise EmbedError("modelo fora")
        vectors = []
        for text in texts:
            vector = [0.0, 0.0, 0.0, 0.0]
            for word in text.lower().replace("\n", " ").split():
                vector[WORDS.get(word, 3)] += 1 if word in WORDS else 0.01
            vectors.append(vector)
        return vectors


def write(root: Path, name: str, text: str) -> Path:
    file = root / DOCS / name
    file.parent.mkdir(parents=True, exist_ok=True)
    file.write_text(text)
    return file


def marketplace(root: Path) -> Path:
    write(root, "billing/prices.md", "# Prices\n\n## Rule\nprice price of the item\n")
    write(root, "inventory/stock.md", "# Stock\nstock of the store\n\n## More\nstock\n")
    write(root, "sales/orders.md", "# Orders\norder of the customer\n")
    return root


def test_sections_cut_at_titles_outside_code_and_keep_the_trail(
    tmp_path: Path,
) -> None:
    write(
        tmp_path,
        "a/b.md",
        "intro\n# One\ntext\n```\n# not a title\n```\n## Two\nmore\n### Three\n"
        "\n# Four\nend\n",
    )
    found = sections(tmp_path / DOCS)
    assert [(s.file, s.trail) for s in found] == [
        ("a/b.md", ""),
        ("a/b.md", "One"),
        ("a/b.md", "One > Two"),
        ("a/b.md", "Four"),
    ]
    assert "# not a title" in found[1].text


def test_a_section_is_embedded_with_its_path_and_titles_up_to_the_limit() -> None:
    section = Section("a.md", "One > Two", "x" * MAX_CHARS)
    assert section.content.startswith("a.md\nOne > Two\nxx")
    assert len(section.content) == MAX_CHARS
    assert section.digest != Section("a.md", "One", "x").digest


async def test_before_any_index_the_search_says_to_use_grep(tmp_path: Path) -> None:
    with pytest.raises(NotReady, match="grep"):
        await DocsIndex(FakeModel(), tmp_path / CACHE, DOCS).search("price", 5)


async def test_finds_the_file_by_meaning_one_hit_per_file(tmp_path: Path) -> None:
    model = FakeModel()
    index = DocsIndex(model, tmp_path / CACHE, DOCS)
    await index.update(marketplace(tmp_path / "mp"))
    assert {task for _, task in model.calls} == {DOCUMENT}
    hits = await index.search("quanto costs o value", 2)
    assert hits[0].path == tmp_path / "mp" / DOCS / "billing/prices.md"
    assert hits[0].trail == "Prices > Rule"
    assert hits[0].snippet == "price price of the item"
    assert len(hits) == 2
    assert len({hit.path for hit in hits}) == 2
    assert model.calls[-1] == (["quanto costs o value"], QUERY)
    every = await index.search("balance", 10)
    assert every[0].path.name == "stock.md"
    assert len(every) == 3


async def test_a_new_commit_embeds_only_what_changed(tmp_path: Path) -> None:
    model = FakeModel()
    index = DocsIndex(model, tmp_path / CACHE, DOCS)
    old = marketplace(tmp_path / "old")
    await index.update(old)
    await index.update(old)
    before = sum(len(texts) for texts, _ in model.calls)
    new = marketplace(tmp_path / "new")
    write(new, "sales/orders.md", "# Orders\npurchase of the customer\n")
    await index.update(new)
    added = [texts for texts, _ in model.calls][1:]
    assert sum(len(texts) for texts in added) == 1
    assert before == 4
    hits = await index.search("order", 1)
    assert hits[0].path == new / DOCS / "sales/orders.md"


async def test_vectors_survive_a_restart_in_the_cache(tmp_path: Path) -> None:
    root = marketplace(tmp_path / "mp")
    await DocsIndex(FakeModel(), tmp_path / CACHE, DOCS).update(root)
    model = FakeModel()
    index = DocsIndex(model, tmp_path / CACHE, DOCS)
    await index.update(root)
    assert model.calls == []
    assert (await index.search("price", 1))[0].path.name == "prices.md"


async def test_a_build_cut_in_the_middle_keeps_what_was_embedded(
    tmp_path: Path,
) -> None:
    root = marketplace(tmp_path / "mp")
    model = FakeModel()
    calls = 0

    def falls(texts: Sequence[str], task: str) -> list[list[float]]:
        nonlocal calls
        calls += 1
        if calls == 2:
            raise EmbedError("pod reiniciou")
        return model(texts, task)

    with pytest.raises(EmbedError):
        await DocsIndex(Named(falls), tmp_path / CACHE, DOCS, checkpoint=2).update(root)
    again = FakeModel()
    await DocsIndex(again, tmp_path / CACHE, DOCS, checkpoint=2).update(root)
    assert [len(texts) for texts, _ in again.calls] == [2]


async def test_an_empty_doc_folder_finds_nothing(tmp_path: Path) -> None:
    (tmp_path / DOCS).mkdir(parents=True)
    model = FakeModel()
    index = DocsIndex(model, tmp_path / CACHE, DOCS)
    await index.update(tmp_path)
    assert await index.search("price", 5) == []
    assert model.calls == []


async def test_a_section_without_meaning_does_not_break_the_index(
    tmp_path: Path,
) -> None:
    write(tmp_path, "a.md", "# A\nprice\n")

    def zero(texts: Sequence[str], task: str) -> Any:
        return [[0.0, 0.0] for _ in texts]

    index = DocsIndex(Named(zero), tmp_path / "cache" / CACHE, DOCS)
    await index.update(tmp_path)
    hits = await index.search("price", 1)
    assert hits[0].score == 0.0


@dataclass
class Response:
    status_code: int
    body: bytes = b""
    closed: bool = False

    def iter_content(self, size: int) -> list[bytes]:
        return [self.body[:2], self.body[2:]]

    def close(self) -> None:
        self.closed = True


@dataclass
class FakeSession:
    responses: list[Response | Exception]
    gets: list[str] = field(default_factory=list)

    def get(self, url: str, stream: bool, timeout: float) -> Response:
        assert stream
        self.gets.append(url)
        response = self.responses.pop(0)
        if isinstance(response, Exception):
            raise response
        return response


@dataclass
class Opened:
    folders: list[Path] = field(default_factory=list)

    def __call__(self, folder: Path, threads: int) -> Any:
        self.folders.append(folder)
        assert threads == 2

        def encode(text: str) -> list[float]:
            return [float(len(text)), 0.0]

        return encode


def test_the_model_is_downloaded_once_pinned_and_then_used(tmp_path: Path) -> None:
    files = [Response(200, f"bytes {n}".encode()) for n in MODEL_FILES]
    session = FakeSession(list(files))
    opened = Opened()
    embed = OnnxEmbedder(tmp_path / "m", session, threads=2, opener=opened)
    assert embed(["a", "bb"], DOCUMENT) == [
        [len(PROMPTS[DOCUMENT]) + 1.0, 0.0],
        [len(PROMPTS[DOCUMENT]) + 2.0, 0.0],
    ]
    assert embed(["a"], QUERY) == [[len(PROMPTS[QUERY]) + 1.0, 0.0]]
    assert session.gets == [
        f"https://huggingface.co/{REPO}/resolve/{REVISION}/{name}"
        for name in MODEL_FILES
    ]
    assert (
        tmp_path / "m" / MODEL_FILES[1]
    ).read_bytes() == f"bytes {MODEL_FILES[1]}".encode()
    assert all(response.closed for response in files)
    assert opened.folders == [tmp_path / "m"]
    again = Opened()
    OnnxEmbedder(tmp_path / "m", FakeSession([]), threads=2, opener=again)(["a"], QUERY)
    assert again.folders == [tmp_path / "m"]


def test_a_failed_download_raises_embed_error_and_leaves_no_model(
    tmp_path: Path,
) -> None:
    refused = OnnxEmbedder(tmp_path / "m", FakeSession([Response(404)]), 2, Opened())
    with pytest.raises(EmbedError, match="404"):
        refused(["a"], QUERY)
    down = OnnxEmbedder(
        tmp_path / "m", FakeSession([requests.ConnectionError("sem rede")]), 2, Opened()
    )
    with pytest.raises(EmbedError, match="sem rede"):
        down(["a"], QUERY)
    assert not (tmp_path / "m" / ".ready").exists()


@dataclass
class Plugins:
    roots: list[Path | None]

    def root(self) -> Path:
        root = self.roots.pop(0) if len(self.roots) > 1 else self.roots[0]
        if root is None:
            raise PluginError("ainda baixando")
        return root


async def test_keep_indexed_waits_for_the_marketplace_and_survives_failures(
    tmp_path: Path,
) -> None:
    root = marketplace(tmp_path)
    model = FakeModel(down=True)
    index = DocsIndex(model, tmp_path / CACHE, DOCS)
    waits: list[float] = []

    async def sleep(seconds: float) -> None:
        waits.append(seconds)
        model.down = False
        if len(waits) == 3:
            raise asyncio.CancelledError

    with pytest.raises(asyncio.CancelledError):
        await keep_indexed(index, Plugins([None, root, root]).root, 60, sleep)
    assert waits == [60, 60, 60]
    assert (await index.search("price", 1))[0].path.name == "prices.md"


async def call(index: DocsIndex, args: dict[str, Any]) -> dict[str, Any]:
    [tool] = docs_tools(index)
    result: dict[str, Any] = await tool.handler(args)
    return result


async def test_search_docs_gives_path_titles_and_snippet(tmp_path: Path) -> None:
    index = DocsIndex(FakeModel(), tmp_path / CACHE, DOCS)
    await index.update(marketplace(tmp_path / "mp"))
    result = await call(index, {"question": "value"})
    text = result["content"][0]["text"]
    assert text.startswith(
        f"{tmp_path / 'mp' / DOCS / 'billing/prices.md'}\nPrices > Rule\n"
    )
    assert text.count(str(tmp_path)) == 3
    one = await call(index, {"question": "value", "limit": 1})
    assert one["content"][0]["text"].count(str(tmp_path)) == 1
    assert "is_error" not in result


async def test_search_docs_errors_and_nothing_found(tmp_path: Path) -> None:
    model = FakeModel()
    index = DocsIndex(model, tmp_path / CACHE, DOCS)
    early = await call(index, {"question": "x"})
    assert early["is_error"] and early["content"][0]["text"] == NOT_READY
    (tmp_path / "empty" / DOCS).mkdir(parents=True)
    await index.update(tmp_path / "empty")
    empty = await call(index, {"question": "x"})
    assert empty["content"][0]["text"] == "Nothing found."
    await index.update(marketplace(tmp_path / "new"))
    model.down = True
    failed = await call(index, {"question": "x"})
    assert failed["is_error"] and "modelo fora" in failed["content"][0]["text"]


def test_docs_server_runs_in_process(tmp_path: Path) -> None:
    server = docs_server(DocsIndex(FakeModel(), tmp_path / CACHE, DOCS))
    assert server["type"] == "sdk" and server["name"] == "docs"


def test_vectors_are_kept_normalized(tmp_path: Path) -> None:
    root = marketplace(tmp_path / "mp")
    asyncio.run(DocsIndex(FakeModel(), tmp_path / CACHE, DOCS).update(root))
    import sqlite3

    with sqlite3.connect(tmp_path / CACHE) as db:
        blobs = [row[0] for row in db.execute("select vector from embeddings")]
    db.close()
    norms = [float(np.linalg.norm(np.frombuffer(b, np.float32))) for b in blobs]
    assert norms == pytest.approx([1.0] * len(blobs))


async def test_another_model_embeds_everything_again(tmp_path: Path) -> None:
    root = marketplace(tmp_path / "mp")
    first = FakeModel()
    await DocsIndex(first, tmp_path / CACHE, DOCS).update(root)
    same = FakeModel()
    await DocsIndex(same, tmp_path / CACHE, DOCS).update(root)
    other = FakeModel(name="other")
    await DocsIndex(other, tmp_path / CACHE, DOCS).update(root)
    assert [texts for texts, task in same.calls if task == DOCUMENT] == []
    assert other.calls == first.calls != []


async def test_the_vectors_of_the_old_layout_are_dropped(tmp_path: Path) -> None:
    import sqlite3

    with sqlite3.connect(tmp_path / CACHE) as db:
        db.execute("create table vectors (hash text primary key, vector blob)")
    db.close()
    root = marketplace(tmp_path / "mp")
    await DocsIndex(FakeModel(), tmp_path / CACHE, DOCS).update(root)
    with sqlite3.connect(tmp_path / CACHE) as db:
        tables = {row[0] for row in db.execute("select name from sqlite_master")}
    db.close()
    assert "vectors" not in tables
