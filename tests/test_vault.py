import hashlib
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

import pytest

from chat_agent.adapters.vault import VaultCredentials, open_store
from chat_agent.config import ConfigError
from chat_agent.domain.ports import CredentialError
from tests.conftest import USER

ADDRESS = "https://vault.example.com:8200"
DIGEST = hashlib.sha256(USER.encode()).hexdigest()[:32]
ENTRY = f"{ADDRESS}/v1/secret/data/chat-agent/acme/user/claude/{DIGEST}"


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


def token_file(tmp_path: Path, token: str = "hvs.bot") -> Path:
    path = tmp_path / "vault-token"
    path.write_text(f"{token}\n", encoding="utf-8")
    return path


def vault(session: FakeSession, tmp_path: Path, **extra: Any) -> VaultCredentials:
    return VaultCredentials(
        session, f"{ADDRESS}/", token_file(tmp_path), "acme", 5.0, **extra
    )


async def test_get_reads_the_user_entry_with_the_token_of_the_file(
    tmp_path: Path,
) -> None:
    session = FakeSession([FakeResponse(200, {"data": {"data": {"token": "sk-ana"}}})])
    assert await vault(session, tmp_path).get(USER.upper(), "claude") == "sk-ana"
    assert session.calls == [
        (
            "GET",
            ENTRY,
            {"headers": {"X-Vault-Token": "hvs.bot"}, "timeout": 5.0, "verify": True},
        )
    ]


async def test_the_token_file_is_read_again_on_each_call(tmp_path: Path) -> None:
    session = FakeSession([FakeResponse(404), FakeResponse(404)])
    store = vault(session, tmp_path)
    await store.get(USER, "claude")
    token_file(tmp_path, "hvs.renewed")
    await store.get(USER, "claude")
    assert session.calls[1][2]["headers"] == {"X-Vault-Token": "hvs.renewed"}


async def test_get_returns_none_when_the_user_has_no_entry(tmp_path: Path) -> None:
    session = FakeSession([FakeResponse(404)])
    assert await vault(session, tmp_path).get(USER, "claude") is None


async def test_get_raises_on_other_http_errors(tmp_path: Path) -> None:
    session = FakeSession([FakeResponse(403)])
    with pytest.raises(CredentialError, match="Vault: HTTP 403"):
        await vault(session, tmp_path).get(USER, "claude")


async def test_an_unreadable_token_file_is_a_credential_error(tmp_path: Path) -> None:
    store = VaultCredentials(
        FakeSession([]), ADDRESS, tmp_path / "missing", "acme", 5.0
    )
    with pytest.raises(CredentialError, match="Vault: cannot read the token file"):
        await store.get(USER, "claude")


async def test_save_writes_the_token_as_a_new_version(tmp_path: Path) -> None:
    session = FakeSession([FakeResponse(200)])
    await vault(
        session,
        tmp_path,
        mount="kv",
        namespace="team",
        ca_file=Path("/etc/vault/ca.crt"),
    ).save(USER, "claude", "sk-new")
    assert session.calls == [
        (
            "POST",
            ENTRY.replace("/v1/secret/", "/v1/kv/"),
            {
                "headers": {"X-Vault-Token": "hvs.bot", "X-Vault-Namespace": "team"},
                "json": {"data": {"token": "sk-new"}},
                "timeout": 5.0,
                "verify": "/etc/vault/ca.crt",
            },
        )
    ]


async def test_save_raises_on_http_errors(tmp_path: Path) -> None:
    session = FakeSession([FakeResponse(500)])
    with pytest.raises(CredentialError, match="Vault: HTTP 500"):
        await vault(session, tmp_path).save(USER, "claude", "sk-new")


async def test_open_store_reads_its_settings(tmp_path: Path) -> None:
    session = FakeSession([FakeResponse(200)])
    store = open_store(
        {
            "CHAT_AGENT_VAULT_ADDR": ADDRESS,
            "CHAT_AGENT_VAULT_TOKEN_FILE": str(token_file(tmp_path)),
            "CHAT_AGENT_VAULT_MOUNT": "kv",
            "CHAT_AGENT_VAULT_NAMESPACE": "team",
            "CHAT_AGENT_VAULT_CA_FILE": "/etc/vault/ca.crt",
        },
        "acme",
        5.0,
        session_factory=lambda: session,
    )
    await store.save(USER, "claude", "sk-new")
    url, kwargs = session.calls[0][1], session.calls[0][2]
    assert url == ENTRY.replace("/v1/secret/", "/v1/kv/")
    assert kwargs["headers"]["X-Vault-Namespace"] == "team"
    assert kwargs["verify"] == "/etc/vault/ca.crt"


async def test_open_store_defaults_to_the_secret_mount(tmp_path: Path) -> None:
    session = FakeSession([FakeResponse(404)])
    store = open_store(
        {
            "CHAT_AGENT_VAULT_ADDR": ADDRESS,
            "CHAT_AGENT_VAULT_TOKEN_FILE": str(token_file(tmp_path)),
        },
        "acme",
        5.0,
        session_factory=lambda: session,
    )
    await store.get(USER, "claude")
    assert session.calls[0][1] == ENTRY
    assert session.calls[0][2]["verify"] is True


@pytest.mark.parametrize(
    "missing", ["CHAT_AGENT_VAULT_ADDR", "CHAT_AGENT_VAULT_TOKEN_FILE"]
)
def test_open_store_requires_address_and_token_file(missing: str) -> None:
    env = {
        "CHAT_AGENT_VAULT_ADDR": ADDRESS,
        "CHAT_AGENT_VAULT_TOKEN_FILE": "/vault/token",
    }
    del env[missing]
    with pytest.raises(ConfigError, match=f"{missing} is required"):
        open_store(env, "acme", 5.0, session_factory=lambda: FakeSession([]))
