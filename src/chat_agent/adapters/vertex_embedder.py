"""Vertex AI text embeddings (`CHAT_AGENT_DOCS_EMBEDDER=vertex`).

`CHAT_AGENT_VERTEX_PROJECT` is the Google Cloud project, `CHAT_AGENT_VERTEX_LOCATION`
its region (default `us-central1`) and `CHAT_AGENT_DOCS_MODEL` the model. The indexer
calls it with its own Google identity (Workload Identity). The docs' text leaves the
deployment to Vertex AI.
"""

from collections.abc import Mapping, Sequence
from pathlib import Path
from typing import Any

import requests

from chat_agent.adapters.docs_index import DOCUMENT, EmbedError
from chat_agent.config import DOCS_MODEL_ENV, embedder_env

NAME = "vertex"
PROJECT_ENV = "CHAT_AGENT_VERTEX_PROJECT"
LOCATION_ENV = "CHAT_AGENT_VERTEX_LOCATION"
DEFAULT_LOCATION = "us-central1"
TIMEOUT = 120.0
TASKS = {DOCUMENT: "RETRIEVAL_DOCUMENT"}
QUERY_TASK = "RETRIEVAL_QUERY"


class VertexEmbedder:
    """One text per call: some Vertex models take a single instance per request."""

    def __init__(
        self,
        session: Any,
        project: str,
        location: str,
        model: str,
        timeout: float = TIMEOUT,
    ) -> None:
        host = (
            "aiplatform.googleapis.com"
            if location == "global"
            else f"{location}-aiplatform.googleapis.com"
        )
        self._url = (
            f"https://{host}/v1/projects/{project}/locations/{location}"
            f"/publishers/google/models/{model}:predict"
        )
        self._session = session
        self._model = model
        self._timeout = timeout

    @property
    def name(self) -> str:
        return f"{NAME}/{self._model}"

    def __call__(self, texts: Sequence[str], task: str) -> list[list[float]]:
        kind = TASKS.get(task, QUERY_TASK)
        return [self._one(text, kind) for text in texts]

    def _one(self, text: str, kind: str) -> list[float]:
        try:
            response = self._session.post(
                self._url,
                json={"instances": [{"content": text, "task_type": kind}]},
                timeout=self._timeout,
            )
        except requests.RequestException as error:
            raise EmbedError(f"Vertex AI: {error}") from error
        if response.status_code != 200:
            raise EmbedError(f"Vertex AI: {response.status_code} {response.text[:200]}")
        [prediction] = response.json()["predictions"]
        return list(prediction["embeddings"]["values"])


def default_session() -> Any:  # pragma: no cover  # reason: needs real credentials
    """Session with the indexer pod's own Google credentials."""
    from chat_agent.adapters.secret_manager import default_secrets_session

    return default_secrets_session()


def open_embedder(
    env: Mapping[str, str], folder: Path, session: Any = None
) -> VertexEmbedder:
    """From `CHAT_AGENT_VERTEX_PROJECT`, `CHAT_AGENT_VERTEX_LOCATION` and
    `CHAT_AGENT_DOCS_MODEL`; `folder` keeps only the vectors."""
    project = embedder_env(env, PROJECT_ENV, NAME)
    model = embedder_env(env, DOCS_MODEL_ENV, NAME)
    return VertexEmbedder(
        session if session is not None else default_session(),
        project,
        env.get(LOCATION_ENV) or DEFAULT_LOCATION,
        model,
    )
