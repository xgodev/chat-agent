import base64
import hashlib
import hmac
import json
from dataclasses import dataclass, field
from typing import Any
from urllib.parse import parse_qs, urlsplit

import pytest

from chat_agent.adapters.local import MemoryCredentials
from chat_agent.adapters.mcp_oauth import (
    InvalidState,
    McpOAuth,
    OAuthCredentials,
    oauth_tokens,
)
from chat_agent.domain.credential import CredentialKind, OAuthServer
from chat_agent.domain.ports import CredentialError
from tests.conftest import USER

CALLBACK = "https://bot.example.com/oauth/callback"
REGISTER = "https://mcp.example.com/oauth/register"
TOKEN = "https://mcp.example.com/oauth/token"
NOW = 1_800_000_000.0
SERVER = OAuthServer(
    mcp_url="https://mcp.example.com/mcp",
    authorize="https://mcp.example.com/oauth/authorize",
    token=TOKEN,
    register=REGISTER,
    scope="metrics:read",
    resource="https://mcp.example.com/mcp",
    params={"stack_url": "https://acme.metrics.example"},
)
BARE = OAuthServer(
    mcp_url="https://other.example.com/mcp",
    authorize="https://other.example.com/authorize",
    token="https://other.example.com/token",
    register="https://other.example.com/register",
)


@dataclass
class FakeResponse:
    status_code: int
    body: Any = None  # reason: JSON body of any shape

    def json(self) -> Any:  # reason: JSON body of any shape
        return self.body


@dataclass
class FakeSession:
    """Answers each registration and then each queued token response, in order."""

    tokens: list[FakeResponse] = field(default_factory=list)
    register: FakeResponse = field(
        default_factory=lambda: FakeResponse(200, {"client_id": "client-1"})
    )
    calls: list[tuple[str, dict[str, Any]]] = field(default_factory=list)

    def post(self, url: str, **kwargs: Any) -> FakeResponse:  # reason: requests kwargs
        self.calls.append((url, kwargs))
        if url.endswith("register"):
            return self.register
        return self.tokens.pop(0)


@dataclass
class Clock:
    now: float = NOW

    def __call__(self) -> float:
        return self.now


def token_response(
    access: str = "at-1", refresh: str | None = "rt-1", expires: bool = True
) -> FakeResponse:
    body: dict[str, Any] = {"access_token": access}
    if expires:
        body["expires_in"] = 3600
    if refresh is not None:
        body["refresh_token"] = refresh
    return FakeResponse(200, body)


def oauth(
    session: FakeSession,
    store: MemoryCredentials | None = None,
    clock: Clock | None = None,
) -> tuple[McpOAuth, MemoryCredentials, Clock]:
    memory = store or MemoryCredentials()
    now = clock or Clock()
    servers = {"metrics": SERVER, "other": BARE}
    return McpOAuth(session, memory, servers, CALLBACK, 2.0, now), memory, now


def query(link: str) -> dict[str, str]:
    return {key: values[0] for key, values in parse_qs(urlsplit(link).query).items()}


async def test_link_asks_consent_with_pkce_scope_resource_and_extra_params() -> None:
    session = FakeSession()
    login, _, _ = oauth(session)
    link = await login.link(USER, "metrics")
    assert link.startswith("https://mcp.example.com/oauth/authorize?")
    params = query(link)
    assert params["stack_url"] == "https://acme.metrics.example"
    assert params["client_id"] == "client-1"
    assert params["redirect_uri"] == CALLBACK
    assert params["scope"] == "metrics:read"
    assert params["code_challenge_method"] == "S256"
    assert params["resource"] == "https://mcp.example.com/mcp"
    registration = session.calls[0][1]["json"]
    assert registration["redirect_uris"] == [CALLBACK]
    assert registration["token_endpoint_auth_method"] == "none"
    assert registration["scope"] == "metrics:read"
    await login.link(USER, "metrics")
    assert [url for url, _ in session.calls] == [REGISTER]


async def test_server_without_scope_nor_resource_leaves_them_out() -> None:
    session = FakeSession(tokens=[token_response()])
    login, _, _ = oauth(session)
    params = query(await login.link(USER, "other"))
    assert "scope" not in params
    assert "resource" not in params
    assert "scope" not in session.calls[0][1]["json"]
    assert await login.complete("code", params["state"]) == (USER, "other")
    assert "resource" not in session.calls[-1][1]["data"]


async def test_callback_trades_the_code_with_the_matching_verifier_and_saves() -> None:
    session = FakeSession(tokens=[token_response()])
    login, store, _ = oauth(session)
    params = query(await login.link(USER, "metrics"))
    assert await login.complete("code", params["state"]) == (USER, "metrics")
    url, kwargs = session.calls[-1]
    form = kwargs["data"]
    assert url == TOKEN
    assert form["grant_type"] == "authorization_code"
    assert form["code"] == "code"
    assert form["client_id"] == "client-1"
    assert form["redirect_uri"] == CALLBACK
    assert form["resource"] == "https://mcp.example.com/mcp"
    digest = hashlib.sha256(form["code_verifier"].encode()).digest()
    challenge = base64.urlsafe_b64encode(digest).rstrip(b"=").decode()
    assert challenge == params["code_challenge"]
    assert form["code_verifier"] not in await login.link(USER, "metrics")
    saved = json.loads(await store.get(USER, "metrics") or "")
    assert saved == {
        "access_token": "at-1",
        "refresh_token": "rt-1",
        "expires_at": int(NOW) + 3600,
        "client_id": "client-1",
    }


async def test_another_replica_takes_the_callback_with_the_shared_key() -> None:
    store = MemoryCredentials()
    first, _, _ = oauth(FakeSession(), store)
    state = query(await first.link(USER, "metrics"))["state"]
    second, _, _ = oauth(FakeSession(tokens=[token_response()]), store)
    assert await second.complete("code", state) == (USER, "metrics")


@pytest.mark.parametrize("tamper", ["signature", "payload", "empty"])
async def test_forged_state_is_refused(tamper: str) -> None:
    login, _, _ = oauth(FakeSession())
    state = query(await login.link(USER, "metrics"))["state"]
    payload, signature = state.split(".")
    forged = {
        "signature": f"{payload}.x{signature}",
        "payload": f"{payload}x.{signature}",
        "empty": "",
    }[tamper]
    with pytest.raises(InvalidState):
        await login.complete("code", forged)


async def signed(login: McpOAuth, store: MemoryCredentials, payload: str) -> str:
    await login.link(USER, "metrics")
    key = (await store.get("chat-agent-bot", "oauth-state-key") or "").encode()
    signature = base64.urlsafe_b64encode(
        hmac.new(key, payload.encode(), hashlib.sha256).digest()
    ).rstrip(b"=")
    return f"{payload}.{signature.decode()}"


async def test_unreadable_but_signed_state_is_refused() -> None:
    login, store, _ = oauth(FakeSession())
    with pytest.raises(InvalidState, match="unreadable"):
        await login.complete("code", await signed(login, store, "!!!"))


async def test_signed_state_of_a_kind_no_longer_declared_is_refused() -> None:
    login, store, _ = oauth(FakeSession())
    data = {"u": USER, "k": "gone", "n": "n", "e": int(NOW) + 60}
    payload = base64.urlsafe_b64encode(json.dumps(data).encode()).rstrip(b"=")
    with pytest.raises(InvalidState, match="unknown credential"):
        await login.complete("code", await signed(login, store, payload.decode()))


async def test_expired_link_is_refused() -> None:
    login, _, clock = oauth(FakeSession())
    state = query(await login.link(USER, "metrics"))["state"]
    clock.now += 3601
    with pytest.raises(InvalidState, match="expired"):
        await login.complete("code", state)


async def test_refused_code_is_a_credential_error() -> None:
    login, store, _ = oauth(FakeSession(tokens=[FakeResponse(400, {})]))
    state = query(await login.link(USER, "metrics"))["state"]
    with pytest.raises(CredentialError, match="metrics refused the authorization"):
        await login.complete("code", state)
    assert await store.get(USER, "metrics") is None


async def test_token_endpoint_down_is_a_credential_error() -> None:
    login, _, _ = oauth(FakeSession(tokens=[FakeResponse(503)]))
    state = query(await login.link(USER, "metrics"))["state"]
    with pytest.raises(CredentialError, match="HTTP 503"):
        await login.complete("code", state)


async def test_registration_failure_is_a_credential_error() -> None:
    login, _, _ = oauth(FakeSession(register=FakeResponse(429)))
    with pytest.raises(CredentialError, match="registration: HTTP 429"):
        await login.link(USER, "metrics")


async def test_state_key_that_does_not_stick_is_a_credential_error() -> None:
    class Forgetful(MemoryCredentials):
        async def save(self, user: str, kind: str, token: str) -> None:
            """Drops everything."""

    login, _, _ = oauth(FakeSession(), Forgetful())
    with pytest.raises(CredentialError, match="state key"):
        await login.link(USER, "metrics")


async def saved_user(
    session: FakeSession, first: FakeResponse | None = None
) -> tuple[McpOAuth, MemoryCredentials, Clock]:
    session.tokens.insert(0, first or token_response())
    login, store, clock = oauth(session)
    await login.complete("code", query(await login.link(USER, "metrics"))["state"])
    return login, store, clock


async def test_fresh_access_token_is_used_as_is() -> None:
    session = FakeSession()
    login, _, clock = await saved_user(session)
    clock.now += 3000
    assert await login.access_token(USER, "metrics") == "at-1"
    assert session.calls[-1][1]["data"]["grant_type"] == "authorization_code"


async def test_expiring_token_is_refreshed_and_saved() -> None:
    session = FakeSession(tokens=[token_response("at-2", "rt-2")])
    login, store, clock = await saved_user(session)
    clock.now += 3400
    assert await login.access_token(USER, "metrics") == "at-2"
    form = session.calls[-1][1]["data"]
    assert form["grant_type"] == "refresh_token"
    assert form["refresh_token"] == "rt-1"
    assert form["client_id"] == "client-1"
    assert form["resource"] == "https://mcp.example.com/mcp"
    saved = json.loads(await store.get(USER, "metrics") or "")
    assert saved["refresh_token"] == "rt-2"
    assert saved["expires_at"] == int(clock.now) + 3600


async def test_refresh_without_a_new_refresh_token_keeps_the_old_one() -> None:
    session = FakeSession(tokens=[token_response("at-2", None)])
    login, store, clock = await saved_user(session)
    clock.now += 3400
    assert await login.access_token(USER, "metrics") == "at-2"
    saved = json.loads(await store.get(USER, "metrics") or "")
    assert saved["refresh_token"] == "rt-1"


async def test_token_without_expiry_lasts_the_default_hour() -> None:
    _, store, _ = await saved_user(FakeSession(), token_response(expires=False))
    saved = json.loads(await store.get(USER, "metrics") or "")
    assert saved["expires_at"] == int(NOW) + 3600


async def test_expired_token_without_a_refresh_token_means_authorize_again() -> None:
    session = FakeSession()
    login, _, clock = await saved_user(session, token_response(refresh=None))
    clock.now += 3400
    assert await login.access_token(USER, "metrics") is None
    assert len(session.calls) == 2


async def test_refused_refresh_means_authorize_again() -> None:
    session = FakeSession(tokens=[FakeResponse(400, {"error": "invalid_grant"})])
    login, _, clock = await saved_user(session)
    clock.now += 31 * 86400
    assert await login.access_token(USER, "metrics") is None


async def test_never_authorized_has_no_token() -> None:
    login, _, _ = oauth(FakeSession())
    assert await login.access_token(USER, "metrics") is None


async def test_credentials_hand_the_access_token_only_for_oauth_kinds() -> None:
    login, store, _ = await saved_user(FakeSession())
    credentials = OAuthCredentials(store, login)
    await credentials.save(USER, "gitlab", "glpat-ana")
    assert await credentials.get(USER, "gitlab") == "glpat-ana"
    assert await credentials.get(USER, "metrics") == "at-1"


def test_oauth_tokens_leave_the_env_and_name_their_server() -> None:
    kinds = {
        "metrics": CredentialKind("metrics", "M_TOKEN", "t", (), "", oauth=SERVER),
        "other": CredentialKind("other", "O_TOKEN", "t", (), "", oauth=BARE),
        "gitlab": CredentialKind("gitlab", "GITLAB_TOKEN", "t", (), ""),
    }
    env = {"M_TOKEN": "at-1", "GITLAB_TOKEN": "glpat"}
    assert oauth_tokens(kinds, env) == {
        "metrics": ("https://mcp.example.com/mcp", "at-1")
    }
    assert env == {"GITLAB_TOKEN": "glpat"}
