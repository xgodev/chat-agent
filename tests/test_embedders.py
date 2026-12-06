from pathlib import Path
from typing import Any

import pytest
import requests

from chat_agent.adapters.docs_index import DOCUMENT, QUERY, REPO, EmbedError
from chat_agent.adapters.embedders import DEFAULT_EMBEDDER, EMBEDDERS, open_onnx
from chat_agent.adapters.vertex_embedder import VertexEmbedder
from chat_agent.adapters.voyage_embedder import URL, VoyageEmbedder
from chat_agent.config import ConfigError


class Answer:
    def __init__(self, status: int, body: Any) -> None:
        self.status_code = status
        self.body = body
        self.text = str(body)

    def json(self) -> Any:
        return self.body


class Api:
    """Records each POST and answers from `answers`, in order."""

    def __init__(self, *answers: Answer | Exception) -> None:
        self.answers = list(answers)
        self.posts: list[tuple[str, dict[str, Any]]] = []

    def post(self, url: str, **kwargs: Any) -> Answer:
        self.posts.append((url, kwargs))
        answer = self.answers.pop(0)
        if isinstance(answer, Exception):
            raise answer
        return answer


def test_the_local_model_is_the_default() -> None:
    assert DEFAULT_EMBEDDER == "onnx"
    assert set(EMBEDDERS) == {"onnx", "voyage", "vertex"}


def test_the_local_model_reads_its_threads(tmp_path: Path) -> None:
    model = open_onnx({"CHAT_AGENT_DOCS_THREADS": "3"}, tmp_path)
    assert model.name.startswith(REPO)
    assert model._threads == 3


def test_voyage_embeds_a_batch_in_order() -> None:
    api = Api(
        Answer(
            200,
            {
                "data": [
                    {"index": 1, "embedding": [2.0]},
                    {"index": 0, "embedding": [1.0]},
                ]
            },
        )
    )
    model = VoyageEmbedder(api, "key", "voyage-3.5")
    assert model(["a", "b"], DOCUMENT) == [[1.0], [2.0]]
    assert model.name == "voyage/voyage-3.5"
    url, call = api.posts[0]
    assert url == URL
    assert call["json"] == {
        "input": ["a", "b"],
        "model": "voyage-3.5",
        "input_type": "document",
    }
    assert call["headers"] == {"Authorization": "Bearer key"}


@pytest.mark.parametrize(
    ("answer", "message"),
    [
        (Answer(429, "slow down"), "Voyage: 429 slow down"),
        (requests.ConnectionError("down"), "Voyage: down"),
    ],
)
def test_a_voyage_failure_is_an_embed_error(
    answer: Answer | Exception, message: str
) -> None:
    with pytest.raises(EmbedError, match=message):
        VoyageEmbedder(Api(answer), "key", "m")(["a"], QUERY)


def test_voyage_needs_its_key_and_model(tmp_path: Path) -> None:
    voyage = EMBEDDERS["voyage"]
    with pytest.raises(ConfigError, match="CHAT_AGENT_VOYAGE_API_KEY is required"):
        voyage({"CHAT_AGENT_DOCS_MODEL": "m"}, tmp_path)
    with pytest.raises(ConfigError, match="CHAT_AGENT_DOCS_MODEL is required"):
        voyage({"CHAT_AGENT_VOYAGE_API_KEY": "k"}, tmp_path)
    model = voyage(
        {"CHAT_AGENT_VOYAGE_API_KEY": "k", "CHAT_AGENT_DOCS_MODEL": "m"}, tmp_path
    )
    assert model.name == "voyage/m"


def vertex_answer(*values: float) -> Answer:
    return Answer(200, {"predictions": [{"embeddings": {"values": list(values)}}]})


def test_vertex_embeds_one_text_per_call() -> None:
    api = Api(vertex_answer(1.0), vertex_answer(2.0), vertex_answer(3.0))
    model = VertexEmbedder(api, "proj", "europe-west1", "text-embedding-005")
    assert model(["a", "b"], DOCUMENT) == [[1.0], [2.0]]
    assert model(["q"], QUERY) == [[3.0]]
    assert model.name == "vertex/text-embedding-005"
    url, call = api.posts[0]
    assert url == (
        "https://europe-west1-aiplatform.googleapis.com/v1/projects/proj/locations"
        "/europe-west1/publishers/google/models/text-embedding-005:predict"
    )
    assert call["json"] == {
        "instances": [{"content": "a", "task_type": "RETRIEVAL_DOCUMENT"}]
    }
    assert api.posts[2][1]["json"]["instances"][0]["task_type"] == "RETRIEVAL_QUERY"


def test_vertex_in_the_global_location_has_no_region_in_the_host() -> None:
    api = Api(vertex_answer(1.0))
    VertexEmbedder(api, "proj", "global", "m")(["a"], QUERY)
    assert api.posts[0][0].startswith("https://aiplatform.googleapis.com/v1/")


@pytest.mark.parametrize(
    ("answer", "message"),
    [
        (Answer(403, "denied"), "Vertex AI: 403 denied"),
        (requests.ConnectionError("down"), "Vertex AI: down"),
    ],
)
def test_a_vertex_failure_is_an_embed_error(
    answer: Answer | Exception, message: str
) -> None:
    with pytest.raises(EmbedError, match=message):
        VertexEmbedder(Api(answer), "p", "us-central1", "m")(["a"], QUERY)


def test_vertex_needs_a_project_and_a_model(tmp_path: Path) -> None:
    from chat_agent.adapters.vertex_embedder import open_embedder

    with pytest.raises(ConfigError, match="CHAT_AGENT_VERTEX_PROJECT is required"):
        open_embedder({"CHAT_AGENT_DOCS_MODEL": "m"}, tmp_path, Api())
    with pytest.raises(ConfigError, match="CHAT_AGENT_DOCS_MODEL is required"):
        open_embedder({"CHAT_AGENT_VERTEX_PROJECT": "p"}, tmp_path, Api())
    api = Api(vertex_answer(1.0))
    model = open_embedder(
        {"CHAT_AGENT_VERTEX_PROJECT": "p", "CHAT_AGENT_DOCS_MODEL": "m"}, tmp_path, api
    )
    model(["a"], QUERY)
    assert "/locations/us-central1/" in api.posts[0][0]
