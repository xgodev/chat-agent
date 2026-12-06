from typing import Any

import pytest

from chat_agent.adapters.google_token import GoogleChatVerifier, InvalidToken

AUDIENCE = "https://bot.example.com/"


def verifier(
    claims: dict[str, Any] | None = None, error: Exception | None = None
) -> GoogleChatVerifier:
    def verify(token: str, request: object, audience: str) -> dict[str, Any]:
        assert (token, audience) == ("tok", AUDIENCE)
        if error is not None:
            raise error
        return claims or {}

    return GoogleChatVerifier(AUDIENCE, verify=verify, request_factory=object)


def test_accepts_token_issued_to_google_chat() -> None:
    verifier(
        {"email": "chat@system.gserviceaccount.com", "email_verified": True}
    ).verify("Bearer tok")


@pytest.mark.parametrize(
    "claims",
    [
        {"email": "other@example.com", "email_verified": True},
        {"email": "chat@system.gserviceaccount.com", "email_verified": False},
        {},
    ],
)
def test_rejects_token_not_from_google_chat(claims: dict[str, Any]) -> None:
    with pytest.raises(InvalidToken, match="not Google Chat"):
        verifier(claims).verify("Bearer tok")


@pytest.mark.parametrize("header", [None, "", "Basic tok", "Bearer "])
def test_rejects_missing_or_malformed_header(header: str | None) -> None:
    with pytest.raises(InvalidToken, match="missing bearer"):
        verifier().verify(header)


def test_rejects_token_that_fails_signature_check() -> None:
    with pytest.raises(InvalidToken, match="expired"):
        verifier(error=ValueError("expired")).verify("Bearer tok")
