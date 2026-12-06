"""Checks that a request really comes from Google Chat (audience = the endpoint URL)."""

from collections.abc import Callable
from typing import Any

from google.auth.transport.requests import Request
from google.oauth2 import id_token

CHAT_ISSUER = "chat@system.gserviceaccount.com"


class InvalidToken(Exception):
    """The request has no valid Google Chat bearer token."""


class GoogleChatVerifier:
    """Verifies the OIDC ID token Google Chat sends in `Authorization: Bearer`."""

    def __init__(
        self,
        audience: str,
        verify: Callable[..., dict[str, Any]] = id_token.verify_oauth2_token,
        request_factory: Callable[[], object] = Request,
    ) -> None:
        self._audience = audience
        self._verify = verify
        self._request_factory = request_factory

    def verify(self, authorization: str | None) -> None:
        """Raise `InvalidToken` unless the header carries a token Google Chat issued for us."""
        scheme, _, token = (authorization or "").partition(" ")
        if scheme != "Bearer" or not token:
            raise InvalidToken("missing bearer token")
        try:
            claims = self._verify(token, self._request_factory(), self._audience)
        except ValueError as error:
            raise InvalidToken(str(error)) from error
        if (
            claims.get("email") != CHAT_ISSUER
            or claims.get("email_verified") is not True
        ):
            raise InvalidToken("token not Google Chat's")
