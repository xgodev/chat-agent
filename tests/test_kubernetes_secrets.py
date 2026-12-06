import base64
import hashlib
import json
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

import pytest

from chat_agent.adapters.kubernetes_secrets import KubernetesCredentials, open_store
from chat_agent.config import ConfigError
from chat_agent.domain.ports import CredentialError
from tests.conftest import USER

API = "https://10.0.0.1:443"
NAME = "chat-agent-" + hashlib.sha256(f"acme/claude/{USER}".encode()).hexdigest()[:40]
SECRETS = f"{API}/api/v1/namespaces/bots/secrets"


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

    def patch(self, url: str, **kwargs: Any) -> FakeResponse:
        self.calls.append(("PATCH", url, kwargs))
        return self.responses.pop(0)


def account(tmp_path: Path, token: str = "sa-token") -> Path:
    folder = tmp_path / "serviceaccount"
    folder.mkdir(exist_ok=True)
    (folder / "token").write_text(token, encoding="utf-8")
    (folder / "namespace").write_text("bots\n", encoding="utf-8")
    (folder / "ca.crt").write_text("ca", encoding="utf-8")
    return folder


def store(session: FakeSession, tmp_path: Path) -> KubernetesCredentials:
    folder = account(tmp_path)
    return KubernetesCredentials(
        session, API, "bots", folder / "token", folder / "ca.crt", "acme", 5.0
    )


def b64(text: str) -> str:
    return base64.b64encode(text.encode()).decode()


def sent(tmp_path: Path, token: str = "sa-token") -> dict[str, Any]:
    return {
        "headers": {"Authorization": f"Bearer {token}"},
        "timeout": 5.0,
        "verify": str(tmp_path / "serviceaccount" / "ca.crt"),
    }


async def test_get_reads_the_user_secret(tmp_path: Path) -> None:
    session = FakeSession([FakeResponse(200, {"data": {"token": b64("sk-ana")}})])
    assert await store(session, tmp_path).get(USER.upper(), "claude") == "sk-ana"
    assert session.calls == [("GET", f"{SECRETS}/{NAME}", sent(tmp_path))]


async def test_the_service_account_token_is_read_again_on_each_call(
    tmp_path: Path,
) -> None:
    session = FakeSession([FakeResponse(404), FakeResponse(404)])
    credentials = store(session, tmp_path)
    await credentials.get(USER, "claude")
    account(tmp_path, "rotated")
    await credentials.get(USER, "claude")
    assert session.calls[1][2] == sent(tmp_path, "rotated")


async def test_get_returns_none_when_the_user_has_no_secret(tmp_path: Path) -> None:
    session = FakeSession([FakeResponse(404)])
    assert await store(session, tmp_path).get(USER, "claude") is None


async def test_get_raises_on_other_http_errors(tmp_path: Path) -> None:
    session = FakeSession([FakeResponse(403)])
    with pytest.raises(CredentialError, match="Kubernetes: HTTP 403"):
        await store(session, tmp_path).get(USER, "claude")


async def test_an_unreadable_account_token_is_a_credential_error(
    tmp_path: Path,
) -> None:
    credentials = KubernetesCredentials(
        FakeSession([]), API, "bots", tmp_path / "none", tmp_path / "ca", "acme", 5.0
    )
    with pytest.raises(CredentialError, match="cannot read the service account"):
        await credentials.get(USER, "claude")


async def test_save_creates_the_secret(tmp_path: Path) -> None:
    session = FakeSession([FakeResponse(201)])
    await store(session, tmp_path).save(USER, "claude", "sk-new")
    assert session.calls == [
        (
            "POST",
            SECRETS,
            {
                **sent(tmp_path),
                "json": {
                    "apiVersion": "v1",
                    "kind": "Secret",
                    "type": "Opaque",
                    "metadata": {
                        "name": NAME,
                        "labels": {"app.kubernetes.io/managed-by": "chat-agent"},
                        "annotations": {
                            "chat-agent/tenant": "acme",
                            "chat-agent/kind": "claude",
                        },
                    },
                    "data": {"token": b64("sk-new")},
                },
            },
        )
    ]


async def test_save_replaces_the_token_of_an_existing_secret(tmp_path: Path) -> None:
    session = FakeSession([FakeResponse(409), FakeResponse(200)])
    await store(session, tmp_path).save(USER, "claude", "sk-new")
    patched = sent(tmp_path)
    patched["headers"] = {
        **patched["headers"],
        "Content-Type": "application/merge-patch+json",
    }
    assert session.calls[1] == (
        "PATCH",
        f"{SECRETS}/{NAME}",
        {**patched, "data": json.dumps({"data": {"token": b64("sk-new")}})},
    )


@pytest.mark.parametrize(
    "responses",
    [[FakeResponse(403)], [FakeResponse(409), FakeResponse(500)]],
)
async def test_save_raises_on_http_errors(
    tmp_path: Path, responses: list[FakeResponse]
) -> None:
    with pytest.raises(CredentialError, match="Kubernetes: HTTP"):
        await store(FakeSession(responses), tmp_path).save(USER, "claude", "sk-new")


async def test_open_store_uses_the_pod_account_and_its_namespace(
    tmp_path: Path,
) -> None:
    session = FakeSession([FakeResponse(404)])
    credentials = open_store(
        {"KUBERNETES_SERVICE_HOST": "10.0.0.1", "KUBERNETES_SERVICE_PORT": "443"},
        "acme",
        5.0,
        session_factory=lambda: session,
        account=account(tmp_path),
    )
    await credentials.get(USER, "claude")
    assert session.calls == [("GET", f"{SECRETS}/{NAME}", sent(tmp_path))]


async def test_open_store_takes_the_namespace_from_the_config(tmp_path: Path) -> None:
    session = FakeSession([FakeResponse(404)])
    credentials = open_store(
        {
            "KUBERNETES_SERVICE_HOST": "fd00::1",
            "CHAT_AGENT_TOKEN_NAMESPACE": "tokens",
        },
        "acme",
        5.0,
        session_factory=lambda: session,
        account=account(tmp_path),
    )
    await credentials.get(USER, "claude")
    assert session.calls[0][1] == (
        f"https://[fd00::1]:443/api/v1/namespaces/tokens/secrets/{NAME}"
    )


def test_open_store_outside_a_cluster_is_a_config_error(tmp_path: Path) -> None:
    with pytest.raises(ConfigError, match="KUBERNETES_SERVICE_HOST is required"):
        open_store({}, "acme", 5.0, account=tmp_path)


def test_open_store_without_a_namespace_is_a_config_error(tmp_path: Path) -> None:
    with pytest.raises(ConfigError, match="CHAT_AGENT_TOKEN_NAMESPACE"):
        open_store(
            {"KUBERNETES_SERVICE_HOST": "10.0.0.1"},
            "acme",
            5.0,
            session_factory=lambda: FakeSession([]),
            account=tmp_path / "none",
        )
