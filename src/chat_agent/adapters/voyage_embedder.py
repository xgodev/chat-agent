"""The Voyage AI embeddings API (`CHAT_AGENT_DOCS_EMBEDDER=voyage`).

`CHAT_AGENT_VOYAGE_API_KEY` is the API key and `CHAT_AGENT_DOCS_MODEL` the Voyage model.
The docs' text leaves the deployment to Voyage.
"""

from collections.abc import Mapping, Sequence
from pathlib import Path
from typing import Any

import requests

from chat_agent.adapters.docs_index import EmbedError
from chat_agent.config import DOCS_MODEL_ENV, embedder_env

NAME = "voyage"
URL = "https://api.voyageai.com/v1/embeddings"
KEY_ENV = "CHAT_AGENT_VOYAGE_API_KEY"
TIMEOUT = 120.0


class VoyageEmbedder:
    """One call per batch; `task` is Voyage's `input_type` (`document`, `query`)."""

    def __init__(
        self, session: Any, key: str, model: str, timeout: float = TIMEOUT
    ) -> None:
        self._session = session
        self._key = key
        self._model = model
        self._timeout = timeout

    @property
    def name(self) -> str:
        return f"{NAME}/{self._model}"

    def __call__(self, texts: Sequence[str], task: str) -> list[list[float]]:
        try:
            response = self._session.post(
                URL,
                json={"input": list(texts), "model": self._model, "input_type": task},
                headers={"Authorization": f"Bearer {self._key}"},
                timeout=self._timeout,
            )
        except requests.RequestException as error:
            raise EmbedError(f"Voyage: {error}") from error
        if response.status_code != 200:
            raise EmbedError(f"Voyage: {response.status_code} {response.text[:200]}")
        data = sorted(response.json()["data"], key=lambda item: item["index"])
        return [list(item["embedding"]) for item in data]


def open_embedder(
    env: Mapping[str, str], folder: Path, session: Any = None
) -> VoyageEmbedder:
    """From `CHAT_AGENT_VOYAGE_API_KEY` and `CHAT_AGENT_DOCS_MODEL`; `folder` keeps
    only the vectors."""
    return VoyageEmbedder(
        session if session is not None else requests.Session(),
        embedder_env(env, KEY_ENV, NAME),
        embedder_env(env, DOCS_MODEL_ENV, NAME),
    )
