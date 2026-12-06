"""`search_docs`: finds the doc file that answers a question even when its words
differ from the doc's.

The docs are the markdown files under the tenant's `docs_path` in the marketplace.
Each section of them (title to the next title) becomes a vector of the indexer's
`Embedder`: voyage-4-nano on the indexer's CPU (`OnnxEmbedder`, here) or an embedding
API (`adapters/embedders.py` lists them). The vectors are kept in `vectors.db` by the
model's name and the hash of the section's text, saved as they are made: a restart or a
new commit embeds only what is missing, and another model embeds everything again.
The search embeds the question and ranks the sections by dot product, one per file.
"""

import asyncio
import hashlib
import logging
import re
import sqlite3
import threading
from collections.abc import Callable, Iterator, Sequence
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Protocol

import numpy as np
import numpy.typing as npt
import requests
from claude_agent_sdk import (
    McpSdkServerConfig,
    SdkMcpTool,
    create_sdk_mcp_server,
    tool,
)

from chat_agent.domain.ports import PluginError

logger = logging.getLogger(__name__)

CACHE = "vectors.db"
SERVER = "docs"
REPO = "onnx-community/voyage-4-nano-ONNX"
REVISION = "fb6f32cceb63b6eac92e1fdc08e00d03c41cdf5a"
"""Pinned: the vectors in the cache only match the model that made them."""
MODEL_FILES = (
    "tokenizer.json",
    "onnx/model_quantized.onnx",
    "onnx/model_quantized.onnx_data",
)
DOCUMENT, QUERY = "document", "query"
PROMPTS = {
    DOCUMENT: "Represent the document for retrieval: ",
    QUERY: "Represent the query for retrieving supporting documents: ",
}
"""voyage-4-nano's prompts (`config_sentence_transformers.json` of the model)."""
MAX_CHARS = 6000
"""A section is cut here (path and titles included)."""
MAX_TOKENS = 2048
CHECKPOINT = 32
"""Sections embedded between two saves of the cache."""
SNIPPET = 400
NOT_READY = "The docs index is still being built. Use grep in the docs folder."

Vector = npt.NDArray[np.float32]
Encode = Callable[[str], Sequence[float]]
Opener = Callable[[Path, int], Encode]


class EmbedError(Exception):
    """The model could not be downloaded or run."""


class NotReady(Exception):
    """No index was built yet."""


@dataclass(frozen=True)
class Section:
    file: str
    """Relative to the docs folder."""
    trail: str
    """Its titles, outermost first."""
    text: str

    @property
    def content(self) -> str:
        """What is embedded."""
        return f"{self.file}\n{self.trail}\n{self.text}"[:MAX_CHARS]

    @property
    def digest(self) -> str:
        return hashlib.sha256(self.content.encode()).hexdigest()


@dataclass(frozen=True)
class Hit:
    path: Path
    """Where the agent reads the file."""
    file: str
    """Relative to the docs folder."""
    trail: str
    snippet: str
    score: float


_TITLE = re.compile(r"^(#{1,6})\s+(.*)")


def sections(folder: Path) -> list[Section]:
    """Every markdown section under `folder`, cut at the titles outside code blocks."""
    found: list[Section] = []
    for file in sorted(folder.rglob("*.md")):
        found.extend(_sections(file.relative_to(folder).as_posix(), file.read_text()))
    return found


def _sections(name: str, text: str) -> Iterator[Section]:
    trail: list[tuple[int, str]] = []
    lines: list[str] = []
    code = False
    for line in text.splitlines():
        if line.startswith("```"):
            code = not code
        title = None if code else _TITLE.match(line)
        if title is None:
            lines.append(line)
            continue
        yield from _section(name, trail, lines)
        lines = []
        level = len(title.group(1))
        trail = [t for t in trail if t[0] < level] + [(level, title.group(2).strip())]
    yield from _section(name, trail, lines)


def _section(
    name: str, trail: list[tuple[int, str]], lines: list[str]
) -> Iterator[Section]:
    text = "\n".join(lines).strip()
    if text:
        yield Section(name, " > ".join(t for _, t in trail), text)


class Embedder(Protocol):
    """An embedding model; `name` tells its vectors apart from another model's."""

    @property
    def name(self) -> str: ...

    def __call__(self, texts: Sequence[str], task: str) -> list[list[float]]:
        """One vector per text; `task` is `DOCUMENT` or `QUERY`. `EmbedError` on
        failure."""
        ...


class OnnxEmbedder:
    """voyage-4-nano in the pod: downloads the pinned files into `folder` once, then
    embeds one text at a time with `threads` CPU threads."""

    def __init__(
        self,
        folder: Path,
        session: Any,
        threads: int = 1,
        opener: Opener | None = None,
        timeout: float = 600,
    ) -> None:
        self._folder = folder
        self._session = session
        self._threads = threads
        self._opener = opener or open_onnx
        self._timeout = timeout
        self._lock = threading.Lock()
        self._encode: Encode | None = None

    @property
    def name(self) -> str:
        return f"{REPO}@{REVISION}"

    def __call__(self, texts: Sequence[str], task: str) -> list[list[float]]:
        encode = self._ready()
        return [list(encode(PROMPTS[task] + text)) for text in texts]

    def _ready(self) -> Encode:
        with self._lock:
            if self._encode is None:
                self._fetch()
                self._encode = self._opener(self._folder, self._threads)
            return self._encode

    def _fetch(self) -> None:
        done = self._folder / ".ready"
        if done.exists():
            return
        for name in MODEL_FILES:
            target = self._folder / name
            target.parent.mkdir(parents=True, exist_ok=True)
            url = f"https://huggingface.co/{REPO}/resolve/{REVISION}/{name}"
            try:
                response = self._session.get(url, stream=True, timeout=self._timeout)
            except requests.RequestException as error:
                raise EmbedError(f"docs model: {error}") from error
            try:
                if response.status_code != 200:
                    raise EmbedError(f"docs model: {response.status_code} at {url}")
                partial = target.with_name(f"{target.name}.tmp")
                with partial.open("wb") as out:
                    for chunk in response.iter_content(1 << 20):
                        out.write(chunk)
                partial.replace(target)
            finally:
                response.close()
        done.touch()
        logger.info("docs model at %s", self._folder)


def open_onnx(folder: Path, threads: int) -> Encode:  # pragma: no cover
    """The real model (onnxruntime + tokenizers); tested in the pod, not here."""
    import onnxruntime as ort  # type: ignore[import-untyped]
    from tokenizers import Tokenizer

    try:
        tokenizer = Tokenizer.from_file(str(folder / MODEL_FILES[0]))
        tokenizer.enable_truncation(MAX_TOKENS)
        options = ort.SessionOptions()
        options.intra_op_num_threads = threads
        options.inter_op_num_threads = 1
        session = ort.InferenceSession(
            str(folder / MODEL_FILES[1]), options, providers=["CPUExecutionProvider"]
        )
    except Exception as error:
        raise EmbedError(f"docs model: {error}") from error

    def encode(text: str) -> Sequence[float]:
        tokens = tokenizer.encode(text)
        try:
            _, pooled = session.run(
                None,
                {
                    "input_ids": np.array([tokens.ids], dtype=np.int64),
                    "attention_mask": np.array([tokens.attention_mask], dtype=np.int64),
                },
            )
        except Exception as error:
            raise EmbedError(f"docs model: {error}") from error
        vector: Sequence[float] = pooled[0].tolist()
        return vector

    return encode


@dataclass(frozen=True)
class _Loaded:
    root: Path
    files: list[str]
    trails: list[str]
    snippets: list[str]
    matrix: Vector


class Searcher(Protocol):
    """What `search_docs` asks: the index itself or the indexer, over HTTP."""

    async def search(self, question: str, limit: int) -> list[Hit]:
        """The `limit` best files; `NotReady` or `EmbedError` when there is no answer."""
        ...


class DocsIndex:
    """The index of the newest marketplace commit (`update`); vectors in `cache`."""

    def __init__(
        self, embed: Embedder, cache: Path, docs: Path, checkpoint: int = CHECKPOINT
    ) -> None:
        """`docs`: the folder, relative to the marketplace root, that is indexed."""
        self._embed = embed
        self._cache = cache
        self._docs = docs
        self._checkpoint = checkpoint
        self._lock = asyncio.Lock()
        self._loaded: _Loaded | None = None

    async def update(self, root: Path) -> None:
        """Embed what `root` has that the cache does not; from then on the search uses
        it (until then, the previous commit's)."""
        async with self._lock:
            if self._loaded is not None and self._loaded.root == root:
                return
            self._loaded = await asyncio.to_thread(self._build, root)
            logger.info("docs index of %s", root)

    async def search(self, question: str, limit: int) -> list[Hit]:
        """The `limit` best files, each with its best section; `NotReady` before any
        index."""
        loaded = self._loaded
        if loaded is None:
            raise NotReady(NOT_READY)
        if not loaded.files:
            return []
        [vector] = await asyncio.to_thread(self._embed, [question], QUERY)
        scores = loaded.matrix @ _normal(np.asarray(vector, dtype=np.float32))
        hits: list[Hit] = []
        seen: set[str] = set()
        for row in np.argsort(-scores):
            file = loaded.files[row]
            if file in seen:
                continue
            seen.add(file)
            hits.append(
                Hit(
                    loaded.root / self._docs / file,
                    file,
                    loaded.trails[row],
                    loaded.snippets[row],
                    float(scores[row]),
                )
            )
            if len(hits) == limit:
                break
        return hits

    def _build(self, root: Path) -> _Loaded:
        found = sections(root / self._docs)
        self._cache.parent.mkdir(parents=True, exist_ok=True)
        with sqlite3.connect(self._cache) as db:
            # The vectors of before, without the model's name: made again.
            db.execute("drop table if exists vectors")
            db.execute(
                "create table if not exists embeddings (model text, hash text,"
                " vector blob, primary key (model, hash))"
            )
            model = self._embed.name
            known: dict[str, Vector] = {}
            for section in found:
                row = db.execute(
                    "select vector from embeddings where model = ? and hash = ?",
                    (model, section.digest),
                ).fetchone()
                if row is not None:
                    known[section.digest] = np.frombuffer(row[0], dtype=np.float32)
            missing = list(
                {s.digest: s for s in found if s.digest not in known}.values()
            )
            logger.info(
                "docs: %s sections, %s without a vector", len(found), len(missing)
            )
            for start in range(0, len(missing), self._checkpoint):
                batch = missing[start : start + self._checkpoint]
                vectors = self._embed([s.content for s in batch], DOCUMENT)
                for section, vector in zip(batch, vectors, strict=True):
                    known[section.digest] = _normal(np.asarray(vector, np.float32))
                db.executemany(
                    "insert or replace into embeddings values (?, ?, ?)",
                    ((model, s.digest, known[s.digest].tobytes()) for s in batch),
                )
                db.commit()
                logger.info("docs: %s of %s", start + len(batch), len(missing))
        db.close()
        return _Loaded(
            root,
            [s.file for s in found],
            [s.trail for s in found],
            [s.text[:SNIPPET] for s in found],
            np.vstack([known[s.digest] for s in found])
            if found
            else np.zeros((0, 0), dtype=np.float32),
        )


def _normal(vector: Vector) -> Vector:
    norm = float(np.linalg.norm(vector))
    return vector / norm if norm else vector


async def keep_indexed(
    index: DocsIndex,
    root: Callable[[], Path],
    seconds: float,
    sleep: Callable[[float], Any] = asyncio.sleep,
) -> None:
    """Index the marketplace loaded now, then check for a new commit every `seconds`."""
    while True:
        try:
            await index.update(root())
        except (PluginError, EmbedError, OSError, sqlite3.Error):
            logger.exception("docs index failed")
        await sleep(seconds)


def docs_server(index: Searcher) -> McpSdkServerConfig:
    """The `docs` MCP, in the bot's process; the search itself runs where `index` is."""
    return create_sdk_mcp_server(SERVER, tools=docs_tools(index))


def docs_tools(index: Searcher) -> list[SdkMcpTool[Any]]:
    """`search_docs`."""

    @tool(
        "search_docs",
        "Finds the company docs files that answer the question, even in other words."
        " Returns each file's path (read it with Read), the section titles and a"
        " snippet.",
        {
            "type": "object",
            "properties": {
                "question": {"type": "string"},
                "limit": {"type": "integer", "minimum": 1, "maximum": 20},
            },
            "required": ["question"],
        },
    )
    async def search(args: dict[str, Any]) -> dict[str, Any]:
        try:
            hits = await index.search(args["question"], int(args.get("limit") or 5))
        except (NotReady, EmbedError) as error:
            return _text(str(error), error=True)
        return _text(
            "\n\n".join(f"{hit.path}\n{hit.trail}\n{hit.snippet}" for hit in hits)
            or "Nothing found."
        )

    return [search]


def _text(text: str, error: bool = False) -> dict[str, Any]:
    result: dict[str, Any] = {"content": [{"type": "text", "text": text}]}
    if error:
        result["is_error"] = True
    return result
