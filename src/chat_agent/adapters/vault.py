"""`Credentials` on HashiCorp Vault's KV v2: one entry per user and token kind."""

import asyncio
import hashlib
from collections.abc import Callable, Mapping
from pathlib import Path
from typing import Any, Protocol

import requests

from chat_agent.config import required_env
from chat_agent.domain.ports import CredentialError

NAME = "vault"
ADDRESS_ENV = "CHAT_AGENT_VAULT_ADDR"
TOKEN_FILE_ENV = "CHAT_AGENT_VAULT_TOKEN_FILE"
MOUNT_ENV = "CHAT_AGENT_VAULT_MOUNT"
NAMESPACE_ENV = "CHAT_AGENT_VAULT_NAMESPACE"
CA_FILE_ENV = "CHAT_AGENT_VAULT_CA_FILE"
DEFAULT_MOUNT = "secret"
APP = "chat-agent"
NOT_FOUND = 404
ERROR = 400


class Response(Protocol):
    status_code: int

    def json(self) -> Any: ...  # reason: JSON body of any shape


class Session(Protocol):
    def get(self, url: str, **kwargs: Any) -> Response: ...  # reason: requests kwargs

    def post(self, url: str, **kwargs: Any) -> Response: ...  # reason: requests kwargs


class VaultCredentials:
    """Entry `<mount>/chat-agent/<tenant>/user/<kind>/<sha256(email)[:32]>` holds one
    token under the key `token`; each save is a new KV version.

    The Vault token is read from `token_file` on every call, so the Vault Agent (or
    whatever logs the pod in) can renew it. The email is hashed so the path reveals
    nobody, lowercased first because Chat may send it with different case. The user
    token never reaches errors.
    """

    def __init__(
        self,
        session: Session,
        address: str,
        token_file: Path,
        tenant: str,
        timeout: float,
        mount: str = DEFAULT_MOUNT,
        namespace: str | None = None,
        ca_file: Path | None = None,
    ) -> None:
        self._session = session
        self._base = f"{address.rstrip('/')}/v1/{mount}/data/{APP}/{tenant}/user"
        self._token_file = token_file
        self._timeout = timeout
        self._namespace = namespace
        self._verify: str | bool = str(ca_file) if ca_file is not None else True

    async def get(self, user: str, kind: str) -> str | None:
        """Latest `kind` token of `user`; `None` when the entry does not exist."""
        response = await asyncio.to_thread(
            self._session.get,
            self._url(user, kind),
            headers=await self._headers(),
            timeout=self._timeout,
            verify=self._verify,
        )
        if response.status_code == NOT_FOUND:
            return None
        _check(response)
        token: str = response.json()["data"]["data"]["token"]
        return token

    async def save(self, user: str, kind: str, token: str) -> None:
        """Write `token` as the newest version of the user's entry."""
        response = await asyncio.to_thread(
            self._session.post,
            self._url(user, kind),
            headers=await self._headers(),
            json={"data": {"token": token}},
            timeout=self._timeout,
            verify=self._verify,
        )
        _check(response)

    def _url(self, user: str, kind: str) -> str:
        digest = hashlib.sha256(user.lower().encode()).hexdigest()[:32]
        return f"{self._base}/{kind}/{digest}"

    async def _headers(self) -> dict[str, str]:
        try:
            # The token file is one short line written by the Vault login.
            token = await asyncio.to_thread(self._token_file.read_text, "utf-8")
        except OSError as error:
            raise CredentialError(
                f"Vault: cannot read the token file: {error.strerror}"
            ) from error
        headers = {"X-Vault-Token": token.strip()}
        if self._namespace is not None:
            headers["X-Vault-Namespace"] = self._namespace
        return headers


def open_store(
    env: Mapping[str, str],
    tenant: str,
    timeout: float,
    session_factory: Callable[
        [], Any
    ] = requests.Session,  # reason: requests' signatures are wider than Session
) -> VaultCredentials:
    """The store at `CHAT_AGENT_VAULT_ADDR`, logged in with the token in
    `CHAT_AGENT_VAULT_TOKEN_FILE`; `CHAT_AGENT_VAULT_MOUNT` (default `secret`),
    `CHAT_AGENT_VAULT_NAMESPACE` and `CHAT_AGENT_VAULT_CA_FILE` are optional."""
    address = required_env(env, ADDRESS_ENV, NAME)
    token_file = Path(required_env(env, TOKEN_FILE_ENV, NAME))
    ca_file = env.get(CA_FILE_ENV) or None
    return VaultCredentials(
        session_factory(),
        address,
        token_file,
        tenant,
        timeout,
        mount=env.get(MOUNT_ENV) or DEFAULT_MOUNT,
        namespace=env.get(NAMESPACE_ENV) or None,
        ca_file=Path(ca_file) if ca_file else None,
    )


def _check(response: Response) -> None:
    if response.status_code >= ERROR:
        raise CredentialError(f"Vault: HTTP {response.status_code}")
