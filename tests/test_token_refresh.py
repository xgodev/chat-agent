import asyncio
import json
import logging
from dataclasses import dataclass, field
from typing import Any
from urllib.parse import quote

import pytest

from chat_agent.adapters.local import MemoryCredentials
from chat_agent.adapters.token_refresh import RefreshCredentials
from chat_agent.domain.credential import TokenRefresh
from tests.conftest import USER

URL = "https://portal.example.com/auth/refresh"
NOW = 1_800_000_000.0
PORTAL = TokenRefresh(
    url=URL,
    body={"refreshToken": "{refresh_token}"},
    answer="jsonToken",
    margin=3600,
    cookie="portal.token",
    bare=r"[A-Za-z0-9]{20,}",
)


@dataclass
class FakeResponse:
    status_code: int
    body: Any = None  # reason: JSON body of any shape
    text: str = ""

    def json(self) -> Any:  # reason: JSON body of any shape
        if isinstance(self.body, Exception):
            raise self.body
        return self.body


@dataclass
class FakeSession:
    answers: list[FakeResponse | OSError] = field(default_factory=list)
    calls: list[dict[str, Any]] = field(default_factory=list)

    def post(self, url: str, **kwargs: Any) -> FakeResponse:  # reason: requests kwargs
        self.calls.append({"url": url, **kwargs})
        answer = self.answers.pop(0)
        if isinstance(answer, OSError):
            raise answer
        return answer


@dataclass
class Clock:
    now: float = NOW

    def __call__(self) -> float:
        return self.now


def renewed(access: str = "at-2", refresh: str = "rt-2") -> FakeResponse:
    login = {"access_token": access, "refresh_token": refresh, "expires_in": 7200}
    return FakeResponse(200, {"jsonToken": json.dumps(login)})


def make(
    *answers: FakeResponse | OSError,
) -> tuple[RefreshCredentials, MemoryCredentials, FakeSession, Clock]:
    store = MemoryCredentials()
    session = FakeSession(list(answers))
    clock = Clock()
    return (
        RefreshCredentials(store, session, {"portal": PORTAL}, 5.0, clock),
        store,
        session,
        clock,
    )


def pasted(refresh: str = "rt-1") -> str:
    login = {
        "access_token": "at-1",
        "refresh_token": refresh,
        "expires_in": 7200,
        "username": "ana",
    }
    return "portal.token=" + quote(json.dumps(login))


async def stored(store: MemoryCredentials) -> dict[str, Any]:
    raw = await store.get(USER, "portal")
    assert raw is not None
    data: dict[str, Any] = json.loads(raw)
    return data


async def test_save_renews_the_pasted_login_once_and_keeps_the_new_refresh_token() -> (
    None
):
    credentials, store, session, _ = make(renewed())
    await credentials.save(USER, "portal", pasted())
    assert session.calls == [
        {"url": URL, "json": {"refreshToken": "rt-1"}, "timeout": 5.0}
    ]
    assert await stored(store) == {
        "access_token": "at-2",
        "refresh_token": "rt-2",
        "expires_in": 7200,
        "username": "ana",
        "expires_at": int(NOW) + 7200,
    }
    assert await credentials.get(USER, "portal") == "at-2"


@pytest.mark.parametrize(
    "answer", [FakeResponse(400, text="invalid"), FakeResponse(502), OSError("down")]
)
async def test_save_keeps_the_login_as_pasted_when_it_cannot_be_renewed(
    answer: FakeResponse | OSError,
) -> None:
    credentials, store, _, _ = make(answer)
    await credentials.save(USER, "portal", pasted())
    assert (await stored(store))["refresh_token"] == "rt-1"
    assert await credentials.get(USER, "portal") == "at-1"


async def test_save_without_on_save_or_refresh_token_does_not_renew() -> None:
    store = MemoryCredentials()
    session = FakeSession()
    lazy = TokenRefresh(url=URL, body={"t": "{refresh_token}"}, on_save=False)
    credentials = RefreshCredentials(store, session, {"portal": lazy}, 5.0, Clock())
    await credentials.save(USER, "portal", pasted())
    await credentials.save(USER, "bare", "plain")
    assert session.calls == []
    assert await store.get(USER, "bare") == "plain"
    eager, _, eager_session, _ = make()
    await eager.save(USER, "portal", "A" * 24)
    assert eager_session.calls == []
    assert await eager.get(USER, "portal") == "A" * 24


async def test_get_hands_the_saved_token_until_the_margin() -> None:
    credentials, _, session, clock = make(renewed())
    await credentials.save(USER, "portal", pasted())
    clock.now += 7200 - 3601
    assert await credentials.get(USER, "portal") == "at-2"
    assert len(session.calls) == 1


async def test_get_renews_within_the_margin_and_stores_the_new_login() -> None:
    credentials, store, session, clock = make(renewed(), renewed("at-3", "rt-3"))
    await credentials.save(USER, "portal", pasted())
    clock.now += 7200 - 3599
    assert await credentials.get(USER, "portal") == "at-3"
    assert session.calls[-1]["json"] == {"refreshToken": "rt-2"}
    assert (await stored(store))["refresh_token"] == "rt-3"


async def test_a_refused_renewal_keeps_the_token_until_it_expires() -> None:
    credentials, _, _, clock = make(
        renewed(), FakeResponse(400, text="used"), FakeResponse(401)
    )
    await credentials.save(USER, "portal", pasted())
    clock.now += 7000
    assert await credentials.get(USER, "portal") == "at-2"
    clock.now += 300
    assert await credentials.get(USER, "portal") is None


async def test_an_unanswered_renewal_keeps_the_token() -> None:
    credentials, _, _, clock = make(
        renewed(), FakeResponse(503), FakeResponse(200, ValueError("html"))
    )
    await credentials.save(USER, "portal", pasted())
    clock.now += 9000
    assert await credentials.get(USER, "portal") == "at-2"
    assert await credentials.get(USER, "portal") == "at-2"


async def test_a_refused_renewal_logs_status_and_short_body_never_the_token(
    caplog: pytest.LogCaptureFixture,
) -> None:
    credentials, _, _, _ = make(FakeResponse(400, text="refused " + "x" * 500))
    with caplog.at_level(logging.WARNING):
        await credentials.save(USER, "portal", pasted("rt-secret"))
    assert "refused HTTP 400: refused " in caplog.text
    assert "x" * 192 in caplog.text and "x" * 193 not in caplog.text
    assert "rt-secret" not in caplog.text and "at-1" not in caplog.text


async def test_one_renewal_at_a_time_per_user() -> None:
    credentials, _, session, clock = make(renewed(), renewed("at-3", "rt-3"))
    await credentials.save(USER, "portal", pasted())
    clock.now += 7000
    first, second = await asyncio.gather(
        credentials.get(USER, "portal"), credentials.get(USER, "portal")
    )
    assert (first, second) == ("at-3", "at-3")
    assert len(session.calls) == 2


async def test_get_of_other_kinds_and_unknown_values_is_the_stored_value() -> None:
    credentials, store, _, _ = make()
    await store.save(USER, "claude", "sk-ant-oat-1")
    assert await credentials.get(USER, "claude") == "sk-ant-oat-1"
    assert await credentials.get(USER, "portal") is None
    for raw in ("legacy-token", "[1]", json.dumps({"access_token": "at-9"})):
        await store.save(USER, "portal", raw)
        expected = "at-9" if raw.startswith("{") else raw
        assert await credentials.get(USER, "portal") == expected


async def test_a_form_renewal_sends_the_body_as_form() -> None:
    store = MemoryCredentials()
    form = TokenRefresh(
        url=URL,
        body={"grant_type": "refresh_token", "refresh_token": "{refresh_token}"},
        form=True,
    )
    answer = FakeResponse(
        200, {"access_token": "at-2", "expires_in": 60, "token_type": "Bearer"}
    )
    session = FakeSession([answer])
    credentials = RefreshCredentials(store, session, {"portal": form}, 5.0, Clock())
    await credentials.save(
        USER, "portal", json.dumps({"access_token": "at-1", "refresh_token": "rt-1"})
    )
    assert session.calls[0]["data"] == {
        "grant_type": "refresh_token",
        "refresh_token": "rt-1",
    }
    saved = await stored(store)
    assert (saved["access_token"], saved["refresh_token"]) == ("at-2", "rt-1")
