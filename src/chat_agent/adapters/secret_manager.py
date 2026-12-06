"""`Credentials` on GCP Secret Manager: one secret per user, the token in its versions."""

import asyncio
import base64
import hashlib
from collections.abc import Callable, Mapping
from typing import Any, Protocol

import google.auth
from google.auth.transport.requests import AuthorizedSession

from chat_agent.config import required_env
from chat_agent.domain.ports import CredentialError

NAME = "gcp-secret-manager"
PROJECT_ENV = "CHAT_AGENT_TOKEN_PROJECT"
API = "https://secretmanager.googleapis.com/v1"
APP = "chat-agent"
CLOUD_PLATFORM = "https://www.googleapis.com/auth/cloud-platform"
NOT_FOUND = 404
CONFLICT = 409
ERROR = 400


class Response(Protocol):
    status_code: int

    def json(self) -> Any: ...  # reason: JSON body of any shape


class Session(Protocol):
    def get(self, url: str, **kwargs: Any) -> Response: ...  # reason: requests kwargs

    def post(self, url: str, **kwargs: Any) -> Response: ...  # reason: requests kwargs


class SecretManagerCredentials:
    """Secret `chat-agent-<tenant>-user-<kind>-<sha256(email)[:32]>` in `project` holds
    one token, so tenants sharing a project never meet.

    The email is hashed so the secret name reveals nobody; it is lowercased first because
    Chat may send the same address with different case. The token never reaches errors.
    """

    def __init__(
        self, session: Session, project: str, tenant: str, timeout: float
    ) -> None:
        self._session = session
        self._tenant = tenant
        self._base = f"{API}/projects/{project}/secrets"
        self._timeout = timeout

    async def get(self, user: str, kind: str) -> str | None:
        """Latest saved `kind` token of `user`; `None` when the secret does not exist."""
        response = await asyncio.to_thread(
            self._session.get,
            f"{self._base}/{self._secret_id(user, kind)}/versions/latest:access",
            timeout=self._timeout,
        )
        if response.status_code == NOT_FOUND:
            return None
        _check(response)
        data: str = response.json()["payload"]["data"]
        return base64.b64decode(data).decode()

    async def save(self, user: str, kind: str, token: str) -> None:
        """Create the secret if missing, then add `token` as its newest version."""
        secret = self._secret_id(user, kind)
        created = await asyncio.to_thread(
            self._session.post,
            self._base,
            params={"secretId": secret},
            json={
                "replication": {"automatic": {}},
                "labels": {"app": APP, "tenant": self._tenant},
            },
            timeout=self._timeout,
        )
        if created.status_code != CONFLICT:
            _check(created)
        added = await asyncio.to_thread(
            self._session.post,
            f"{self._base}/{secret}:addVersion",
            json={"payload": {"data": base64.b64encode(token.encode()).decode()}},
            timeout=self._timeout,
        )
        _check(added)

    def _secret_id(self, user: str, kind: str) -> str:
        digest = hashlib.sha256(user.lower().encode()).hexdigest()[:32]
        return f"{APP}-{self._tenant}-user-{kind}-{digest}"


def open_store(
    env: Mapping[str, str],
    tenant: str,
    timeout: float,
    session_factory: Callable[[], Any] = lambda: (
        default_secrets_session()
    ),  # reason: the real sessions carry wider signatures than Session
) -> SecretManagerCredentials:
    """The store in the Secret Manager of the `CHAT_AGENT_TOKEN_PROJECT` project."""
    project = required_env(env, PROJECT_ENV, NAME)
    return SecretManagerCredentials(session_factory(), project, tenant, timeout)


def _check(response: Response) -> None:
    if response.status_code >= ERROR:
        raise CredentialError(f"Secret Manager: HTTP {response.status_code}")


# reason for no cover: needs real Google credentials
def default_secrets_session() -> AuthorizedSession:  # pragma: no cover
    """Session with the pod's own credentials (Workload Identity)."""
    credentials, _ = google.auth.default(scopes=[CLOUD_PLATFORM])
    return AuthorizedSession(credentials)  # type: ignore[no-untyped-call]  # reason: google-auth ships no hints for it
