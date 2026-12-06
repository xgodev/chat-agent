"""`search_docs` across pods: the indexer answers the searches, the chat instances ask.

The indexer holds the model and the vectors and serves `GET /docs/search`; each chat
instance asks it and points every hit at the file in its own marketplace copy, since
the indexer's folders do not exist in the chat pod.
"""

import asyncio
from collections.abc import Callable
from pathlib import Path
from typing import Any

import requests
from fastapi import APIRouter
from fastapi.responses import JSONResponse

from chat_agent.adapters.docs_index import EmbedError, Hit, NotReady, Searcher
from chat_agent.domain.ports import PluginError

SEARCH_PATH = "/docs/search"
DEFAULT_LIMIT = 5
TIMEOUT = 30.0
"""Seconds a chat instance waits for the indexer: it embeds the question on CPU."""


def search_api(index: Searcher) -> APIRouter:
    """`GET /docs/search?question=...&limit=...` of the indexer.

    200 `{"hits": [{"file", "trail", "snippet", "score"}]}`, `file` relative to the
    docs folder; 503 until the first index is built; 500 when the model fails.
    """
    router = APIRouter()

    @router.get(SEARCH_PATH)
    async def search(question: str, limit: int = DEFAULT_LIMIT) -> JSONResponse:
        try:
            hits = await index.search(question, limit)
        except NotReady as error:
            return JSONResponse({"detail": str(error)}, status_code=503)
        except EmbedError as error:
            return JSONResponse({"detail": str(error)}, status_code=500)
        return JSONResponse(
            {
                "hits": [
                    {
                        "file": hit.file,
                        "trail": hit.trail,
                        "snippet": hit.snippet,
                        "score": hit.score,
                    }
                    for hit in hits
                ]
            }
        )

    return router


class RemoteDocs:
    """The indexer at `url`, seen by a chat instance as its own index.

    `root` is the chat instance's marketplace copy and `docs` the tenant's `docs_path`:
    each hit's path is the file in that copy.
    """

    def __init__(
        self,
        url: str,
        session: Any,
        root: Callable[[], Path],
        docs: Path,
        timeout: float = TIMEOUT,
    ) -> None:
        self._url = url.rstrip("/") + SEARCH_PATH
        self._session = session
        self._root = root
        self._docs = docs
        self._timeout = timeout

    async def search(self, question: str, limit: int) -> list[Hit]:
        """The indexer's hits; `NotReady` while it builds, `EmbedError` otherwise."""
        try:
            response = await asyncio.to_thread(
                self._session.get,
                self._url,
                params={"question": question, "limit": limit},
                timeout=self._timeout,
            )
        except requests.RequestException as error:
            raise EmbedError(f"the docs index cannot be reached: {error}") from error
        if response.status_code == 503:
            raise NotReady(_detail(response))
        if response.status_code != 200:
            raise EmbedError(
                f"the docs index failed ({response.status_code}): {_detail(response)}"
            )
        try:
            folder = self._root() / self._docs
        except PluginError as error:
            raise NotReady(str(error)) from error
        return [
            Hit(
                folder / hit["file"],
                hit["file"],
                hit["trail"],
                hit["snippet"],
                float(hit["score"]),
            )
            for hit in response.json()["hits"]
        ]


def _detail(response: Any) -> str:
    try:
        return str(response.json()["detail"])
    except (ValueError, KeyError, TypeError):
        return str(response.text)[:200]
