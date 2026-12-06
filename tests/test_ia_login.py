import base64
import hashlib
import json
from dataclasses import dataclass, field
from typing import Any
from urllib.parse import parse_qs, urlsplit

import pytest

from chat_agent.adapters.ia_login import (
    CLAUDE_AUTHORIZE,
    CLAUDE_CLIENT,
    CLAUDE_EXPIRES,
    CLAUDE_REDIRECT,
    CLAUDE_TOKEN,
    GEMINI_CLIENT,
    GEMINI_REDIRECT,
    GEMINI_SCOPE,
    GOOGLE_AUTHORIZE,
    GOOGLE_TOKEN,
    ClaudeLogin,
    GeminiLogin,
    _Login,
)
from chat_agent.adapters.local import MemoryCredentials
from chat_agent.domain.ports import CredentialError, LoginError
from tests.conftest import USER

NOW = 1_800_000_000.0


@dataclass
class FakeResponse:
    status_code: int
    body: Any = None  # reason: JSON body of any shape

    def json(self) -> Any:  # reason: JSON body of any shape
        return self.body


@dataclass
class FakeSession:
    responses: list[FakeResponse] = field(default_factory=list)
    calls: list[tuple[str, dict[str, Any]]] = field(default_factory=list)

    def post(self, url: str, **kwargs: Any) -> FakeResponse:  # reason: requests kwargs
        self.calls.append((url, kwargs))
        return self.responses.pop(0)


@dataclass
class Clock:
    now: float = NOW

    def __call__(self) -> float:
        return self.now


def query(link: str) -> dict[str, str]:
    return {key: values[0] for key, values in parse_qs(urlsplit(link).query).items()}


def challenge(verifier: str) -> str:
    digest = hashlib.sha256(verifier.encode()).digest()
    return base64.urlsafe_b64encode(digest).rstrip(b"=").decode()


async def pending(store: MemoryCredentials, name: str) -> dict[str, Any]:
    raw = await store.get(USER, f"login-{name}")
    assert raw is not None
    data: dict[str, Any] = json.loads(raw)
    return data


async def test_claude_link_is_the_setup_token_login_with_pkce() -> None:
    store = MemoryCredentials()
    link = await ClaudeLogin(FakeSession(), store, 2.0, Clock()).link(USER)
    saved = await pending(store, "claude")
    assert link.startswith(CLAUDE_AUTHORIZE + "?")
    assert query(link) == {
        "code": "true",
        "client_id": CLAUDE_CLIENT,
        "response_type": "code",
        "redirect_uri": CLAUDE_REDIRECT,
        "scope": "user:inference",
        "code_challenge": challenge(saved["v"]),
        "code_challenge_method": "S256",
        "state": saved["s"],
    }
    assert saved["e"] == NOW + 3600
    assert len(saved["s"]) == len(saved["v"]) == 43  # 32 bytes, as the CLI does


async def test_a_live_link_is_handed_again_and_an_old_one_is_replaced() -> None:
    store, clock = MemoryCredentials(), Clock()
    login = ClaudeLogin(FakeSession(), store, 2.0, clock)
    first = await login.link(USER)
    clock.now += 600
    assert await login.link(USER) == first
    clock.now += 2500
    assert await login.link(USER) != first


async def test_claude_code_is_traded_for_the_long_lived_token() -> None:
    store = MemoryCredentials()
    session = FakeSession([FakeResponse(200, {"access_token": "sk-ant-oat01-ana"})])
    login = ClaudeLogin(session, store, 2.0, Clock())
    await login.link(USER)
    saved = await pending(store, "claude")
    token = await login.exchange(USER, f" abc123#{saved['s']} ")
    assert token == "sk-ant-oat01-ana"
    assert session.calls == [
        (
            CLAUDE_TOKEN,
            {
                "timeout": 2.0,
                "json": {
                    "grant_type": "authorization_code",
                    "code": "abc123",
                    "redirect_uri": CLAUDE_REDIRECT,
                    "client_id": CLAUDE_CLIENT,
                    "code_verifier": saved["v"],
                    "state": saved["s"],
                    "expires_in": CLAUDE_EXPIRES,
                },
            },
        )
    ]


async def test_claude_code_of_another_link_is_refused() -> None:
    session = FakeSession()
    login = ClaudeLogin(session, MemoryCredentials(), 2.0, Clock())
    await login.link(USER)
    with pytest.raises(LoginError, match="latest link"):
        await login.exchange(USER, "abc123#other")
    assert session.calls == []


async def test_code_without_a_link_or_after_it_expires_is_refused() -> None:
    clock = Clock()
    login = ClaudeLogin(FakeSession(), MemoryCredentials(), 2.0, clock)
    with pytest.raises(LoginError, match="expirou"):
        await login.exchange(USER, "abc#def")
    await login.link(USER)
    clock.now += 3601
    with pytest.raises(LoginError, match="expirou"):
        await login.exchange(USER, "abc#def")


async def test_unreadable_pending_link_counts_as_none() -> None:
    store = MemoryCredentials()
    await store.save(USER, "login-claude", "lixo")
    with pytest.raises(LoginError, match="expirou"):
        await ClaudeLogin(FakeSession(), store, 2.0, Clock()).exchange(USER, "a#b")


@pytest.mark.parametrize(
    ("status", "error", "message"),
    [(400, LoginError, "was not accepted"), (503, CredentialError, "HTTP 503")],
)
async def test_refused_or_failed_trade(
    status: int, error: type[Exception], message: str
) -> None:
    store = MemoryCredentials()
    login = ClaudeLogin(FakeSession([FakeResponse(status)]), store, 2.0, Clock())
    await login.link(USER)
    saved = await pending(store, "claude")
    with pytest.raises(error, match=message):
        await login.exchange(USER, f"abc#{saved['s']}")


async def test_gemini_link_is_the_gemini_cli_login_without_browser() -> None:
    store = MemoryCredentials()
    link = await GeminiLogin(FakeSession(), store, 2.0, Clock()).link(USER)
    saved = await pending(store, "gemini")
    assert link.startswith(GOOGLE_AUTHORIZE + "?")
    assert query(link) == {
        "client_id": GEMINI_CLIENT,
        "redirect_uri": GEMINI_REDIRECT,
        "response_type": "code",
        "access_type": "offline",
        "prompt": "consent",
        "scope": GEMINI_SCOPE,
        "code_challenge": challenge(saved["v"]),
        "code_challenge_method": "S256",
        "state": saved["s"],
    }


async def test_gemini_code_becomes_the_oauth_creds_file() -> None:
    store = MemoryCredentials()
    body = {
        "access_token": "ya29.a",
        "refresh_token": "1//r",
        "expires_in": 3599,
        "scope": "s",
        "token_type": "Bearer",
        "id_token": "eyJ",
    }
    session = FakeSession([FakeResponse(200, body)])
    login = GeminiLogin(session, store, 2.0, Clock())
    await login.link(USER)
    saved = await pending(store, "gemini")
    creds = json.loads(await login.exchange(USER, "4/0Ab"))
    assert creds == {
        "access_token": "ya29.a",
        "refresh_token": "1//r",
        "scope": "s",
        "token_type": "Bearer",
        "expiry_date": int((NOW + 3599) * 1000),
        "id_token": "eyJ",
    }
    url, kwargs = session.calls[0]
    assert url == GOOGLE_TOKEN
    assert kwargs["data"]["code"] == "4/0Ab"
    assert kwargs["data"]["code_verifier"] == saved["v"]
    assert kwargs["data"]["redirect_uri"] == GEMINI_REDIRECT


async def test_gemini_answer_without_refresh_token_is_refused() -> None:
    session = FakeSession([FakeResponse(200, {"access_token": "ya29.a"})])
    login = GeminiLogin(session, MemoryCredentials(), 2.0, Clock())
    await login.link(USER)
    with pytest.raises(LoginError, match="whole login"):
        await login.exchange(USER, "4/0Ab")


async def test_gemini_minimal_answer_gets_defaults() -> None:
    body = {"access_token": "ya29.a", "refresh_token": "1//r"}
    login = GeminiLogin(
        FakeSession([FakeResponse(200, body)]), MemoryCredentials(), 2.0, Clock()
    )
    await login.link(USER)
    creds = json.loads(await login.exchange(USER, "4/0Ab"))
    assert creds["token_type"] == "Bearer"
    assert creds["scope"] == GEMINI_SCOPE
    assert "id_token" not in creds


async def test_base_login_has_no_provider() -> None:
    login = _Login(FakeSession(), MemoryCredentials(), 2.0, Clock())
    with pytest.raises(NotImplementedError):
        await login.link(USER)
    with pytest.raises(NotImplementedError):
        await login._trade("c", "v", "s")
