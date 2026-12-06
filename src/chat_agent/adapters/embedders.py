"""The embedding models the indexer can use, by the name `CHAT_AGENT_DOCS_EMBEDDER` gives
(default `onnx`).

Another model is one adapter module with an `open_embedder` and one line here.
"""

from collections.abc import Callable, Mapping
from pathlib import Path
from typing import Any

import requests

from chat_agent.adapters import vertex_embedder, voyage_embedder
from chat_agent.adapters.docs_index import Embedder, OnnxEmbedder

ONNX = "onnx"
DEFAULT_EMBEDDER = ONNX

EmbedderFactory = Callable[[Mapping[str, str], Path], Embedder]
"""Opens a model from the environment and the indexer's folder (`CHAT_AGENT_DOCS_MODEL_DIR`);
raises `ConfigError` when a setting it needs is missing."""


def open_onnx(
    env: Mapping[str, str], folder: Path, session: Any = None
) -> OnnxEmbedder:
    """voyage-4-nano on the indexer's CPU, with `CHAT_AGENT_DOCS_THREADS` threads
    (default 1); the model is downloaded into `folder`."""
    return OnnxEmbedder(
        folder,
        session if session is not None else requests.Session(),
        int(env.get("CHAT_AGENT_DOCS_THREADS") or 1),
    )


EMBEDDERS: Mapping[str, EmbedderFactory] = {
    ONNX: open_onnx,
    voyage_embedder.NAME: voyage_embedder.open_embedder,
    vertex_embedder.NAME: vertex_embedder.open_embedder,
}
