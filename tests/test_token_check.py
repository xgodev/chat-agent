import json
from urllib.parse import quote

import pytest

from chat_agent.domain.credential import (
    INCOMPLETE,
    NOT_A_FILE,
    TokenCheck,
    TokenRefresh,
    login,
)

LOGIN_FILE = TokenCheck(
    required=("client_id", "client_secret", "refresh_token"),
    equals={"type": "authorized_user"},
)


@pytest.mark.parametrize(
    ("token", "problem"),
    [
        (
            json.dumps(
                {
                    "type": "authorized_user",
                    "client_id": "c",
                    "client_secret": "s",
                    "refresh_token": "r",
                }
            ),
            None,
        ),
        ("not json", NOT_A_FILE),
        ("[1]", "this is not the file the steps make."),
        (
            json.dumps({"type": "service_account"}),
            "this is not the file the steps make.",
        ),
        (json.dumps({"type": "authorized_user", "client_id": "c"}), INCOMPLETE),
    ],
)
def test_a_json_check_says_why_a_file_is_not_usable(
    token: str, problem: str | None
) -> None:
    assert LOGIN_FILE.problem(token) == problem


def test_a_pattern_check_and_its_message() -> None:
    check = TokenCheck(pattern=r"glpat-\w+")
    assert check.problem(" glpat-abc \n") is None
    assert check.problem("abc") == "this does not look like the token the steps make."
    told = TokenCheck(pattern=r"glpat-\w+", message="make a personal token.")
    assert told.problem("abc") == "make a personal token."
    assert TokenCheck().problem("anything") is None


PORTAL = TokenRefresh(
    url="https://portal.example.com/refresh",
    body={"auth": {"token": "{refresh_token}", "keep": ["{refresh_token}", 1]}},
    answer="data.jsonToken",
    cookie="portal.token",
    bare=r"[A-Za-z0-9]{20,}",
)
LOGIN = {"access_token": "at-1", "refresh_token": "rt-1", "expires_in": 60}


@pytest.mark.parametrize(
    "value",
    [
        json.dumps(LOGIN),
        quote(json.dumps(LOGIN)),
        "portal.token=" + quote(json.dumps(LOGIN)),
        "  portal.token=" + json.dumps(LOGIN) + "\n",
    ],
)
def test_refresh_parses_a_pasted_login(value: str) -> None:
    assert PORTAL.parse(value) == LOGIN


def test_refresh_parses_a_bare_token_and_refuses_the_rest() -> None:
    assert PORTAL.parse("A" * 24) == {"access_token": "A" * 24}
    assert PORTAL.parse("short") is None
    assert PORTAL.parse("{broken") is None
    assert PORTAL.parse(json.dumps({"access_token": 1})) is None
    assert TokenRefresh(url="u", body={}).parse("A" * 24) is None


def test_refresh_request_fills_the_refresh_token_everywhere() -> None:
    assert PORTAL.request("rt-9") == {
        "json": {"auth": {"token": "rt-9", "keep": ["rt-9", 1]}}
    }
    form = TokenRefresh(url="u", body={"refresh_token": "{refresh_token}"}, form=True)
    assert form.request("rt-9") == {"data": {"refresh_token": "rt-9"}}


def test_refresh_reads_the_login_at_its_path() -> None:
    assert PORTAL.renewed({"data": {"jsonToken": json.dumps(LOGIN)}}) == LOGIN
    assert PORTAL.renewed({"data": {"jsonToken": "{broken"}}) is None
    assert PORTAL.renewed({"data": "x"}) is None
    assert PORTAL.renewed([]) is None
    assert TokenRefresh(url="u", body={}).renewed(LOGIN) == LOGIN
    assert login({"access_token": "a", 1: 2}) == {"access_token": "a", "1": 2}
