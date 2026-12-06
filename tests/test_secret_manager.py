import base64
import hashlib
from dataclasses import dataclass, field
from typing import Any

import pytest

from chat_agent.adapters.secret_manager import SecretManagerCredentials, open_store
from chat_agent.config import ConfigError
from chat_agent.domain.ports import CredentialError
from tests.conftest import USER

API = "https://secretmanager.googleapis.com/v1/projects/p"
SECRET = "chat-agent-acme-user-claude-" + hashlib.sha256(USER.encode()).hexdigest()[:32]


@dataclass
class FakeResponse:
    status_code: int
    body: dict[str, Any] = field(default_factory=dict)

    def json(self) -> dict[str, Any]:
        return self.body


@dataclass
class FakeSession:
    responses: list[FakeResponse]
    calls: list[tuple[str, str, dict[str, Any]]] = field(default_factory=list)

    def get(self, url: str, **kwargs: Any) -> FakeResponse:
        self.calls.append(("GET", url, kwargs))
        return self.responses.pop(0)

    def post(self, url: str, **kwargs: Any) -> FakeResponse:
        self.calls.append(("POST", url, kwargs))
        return self.responses.pop(0)


def b64(text: str) -> str:
    return base64.b64encode(text.encode()).decode()


async def test_get_reads_latest_version_of_the_user_secret() -> None:
    session = FakeSession([FakeResponse(200, {"payload": {"data": b64("sk-ana")}})])
    token = await SecretManagerCredentials(session, "p", "acme", 5.0).get(
        USER.upper(), "claude"
    )
    assert token == "sk-ana"
    assert session.calls == [
        ("GET", f"{API}/secrets/{SECRET}/versions/latest:access", {"timeout": 5.0})
    ]


async def test_get_returns_none_when_user_has_no_secret() -> None:
    session = FakeSession([FakeResponse(404)])
    assert (
        await SecretManagerCredentials(session, "p", "acme", 5.0).get(USER, "claude")
        is None
    )


async def test_get_raises_on_other_http_errors() -> None:
    session = FakeSession([FakeResponse(403)])
    with pytest.raises(CredentialError, match="HTTP 403"):
        await SecretManagerCredentials(session, "p", "acme", 5.0).get(USER, "claude")


@pytest.mark.parametrize("created", [200, 409])
async def test_save_creates_secret_if_needed_and_adds_version(created: int) -> None:
    session = FakeSession([FakeResponse(created), FakeResponse(200)])
    await SecretManagerCredentials(session, "p", "acme", 5.0).save(
        USER, "claude", "sk-new"
    )
    assert session.calls == [
        (
            "POST",
            f"{API}/secrets",
            {
                "params": {"secretId": SECRET},
                "json": {
                    "replication": {"automatic": {}},
                    "labels": {"app": "chat-agent", "tenant": "acme"},
                },
                "timeout": 5.0,
            },
        ),
        (
            "POST",
            f"{API}/secrets/{SECRET}:addVersion",
            {"json": {"payload": {"data": b64("sk-new")}}, "timeout": 5.0},
        ),
    ]


@pytest.mark.parametrize(
    "responses",
    [[FakeResponse(403)], [FakeResponse(200), FakeResponse(500)]],
)
async def test_save_raises_on_http_errors(responses: list[FakeResponse]) -> None:
    session = FakeSession(responses)
    with pytest.raises(CredentialError, match="HTTP"):
        await SecretManagerCredentials(session, "p", "acme", 5.0).save(
            USER, "claude", "sk-new"
        )


async def test_open_store_reads_the_project_from_the_config() -> None:
    session = FakeSession([FakeResponse(404)])
    store = open_store(
        {"CHAT_AGENT_TOKEN_PROJECT": "p"}, "acme", 5.0, session_factory=lambda: session
    )
    assert await store.get(USER, "claude") is None
    assert session.calls[0][1] == f"{API}/secrets/{SECRET}/versions/latest:access"


def test_open_store_requires_the_project() -> None:
    with pytest.raises(ConfigError, match="CHAT_AGENT_TOKEN_PROJECT is required"):
        open_store({}, "acme", 5.0, session_factory=lambda: FakeSession([]))
