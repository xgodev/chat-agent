"""`Credentials` on Kubernetes Secrets: one Secret per user and token kind."""

import asyncio
import base64
import hashlib
import json
from collections.abc import Callable, Mapping
from pathlib import Path
from typing import Any, Protocol

import requests

from chat_agent.config import ConfigError, required_env
from chat_agent.domain.ports import CredentialError

NAME = "kubernetes"
NAMESPACE_ENV = "CHAT_AGENT_TOKEN_NAMESPACE"
HOST_ENV = "KUBERNETES_SERVICE_HOST"
PORT_ENV = "KUBERNETES_SERVICE_PORT"
DEFAULT_PORT = "443"
SERVICE_ACCOUNT = Path("/var/run/secrets/kubernetes.io/serviceaccount")
"""Where Kubernetes mounts the pod's account: `token`, `ca.crt`, `namespace`."""
APP = "chat-agent"
MERGE_PATCH = "application/merge-patch+json"
NOT_FOUND = 404
CONFLICT = 409
ERROR = 400


class Response(Protocol):
    status_code: int

    def json(self) -> Any: ...  # reason: JSON body of any shape


class Session(Protocol):
    def get(self, url: str, **kwargs: Any) -> Response: ...  # reason: requests kwargs

    def post(self, url: str, **kwargs: Any) -> Response: ...  # reason: requests kwargs

    def patch(self, url: str, **kwargs: Any) -> Response: ...  # reason: requests kwargs


class KubernetesCredentials:
    """Secret `chat-agent-<sha256(tenant/kind/email)[:40]>` in `namespace` holds one
    token under the key `token`; tenant and kind are its annotations.

    Everything is hashed into the name so any tenant or token name fits the Secret
    naming rules and the name reveals nobody; the email is lowercased first because
    Chat may send it with different case. The pod's account token is read on every
    call, since Kubernetes rotates it. The user token never reaches errors.
    """

    def __init__(
        self,
        session: Session,
        api: str,
        namespace: str,
        token_file: Path,
        ca_file: Path,
        tenant: str,
        timeout: float,
    ) -> None:
        self._session = session
        self._secrets = f"{api}/api/v1/namespaces/{namespace}/secrets"
        self._token_file = token_file
        self._ca_file = str(ca_file)
        self._tenant = tenant
        self._timeout = timeout

    async def get(self, user: str, kind: str) -> str | None:
        """`kind` token of `user`; `None` when the Secret does not exist."""
        response = await asyncio.to_thread(
            self._session.get,
            f"{self._secrets}/{self._name(user, kind)}",
            **await self._request(),
        )
        if response.status_code == NOT_FOUND:
            return None
        _check(response)
        data: str = response.json()["data"]["token"]
        return base64.b64decode(data).decode()

    async def save(self, user: str, kind: str, token: str) -> None:
        """Create the user's Secret, or replace its token when it exists."""
        name = self._name(user, kind)
        data = {"token": base64.b64encode(token.encode()).decode()}
        request = await self._request()
        created = await asyncio.to_thread(
            self._session.post,
            self._secrets,
            json={
                "apiVersion": "v1",
                "kind": "Secret",
                "type": "Opaque",
                "metadata": {
                    "name": name,
                    "labels": {"app.kubernetes.io/managed-by": APP},
                    "annotations": {f"{APP}/tenant": self._tenant, f"{APP}/kind": kind},
                },
                "data": data,
            },
            **request,
        )
        if created.status_code != CONFLICT:
            _check(created)
            return
        request["headers"] = {**request["headers"], "Content-Type": MERGE_PATCH}
        patched = await asyncio.to_thread(
            self._session.patch,
            f"{self._secrets}/{name}",
            data=json.dumps({"data": data}),
            **request,
        )
        _check(patched)

    def _name(self, user: str, kind: str) -> str:
        key = f"{self._tenant}/{kind}/{user.lower()}"
        return f"{APP}-{hashlib.sha256(key.encode()).hexdigest()[:40]}"

    async def _request(self) -> dict[str, Any]:  # reason: requests kwargs
        try:
            # The account token is one short JWT written by the kubelet.
            token = await asyncio.to_thread(self._token_file.read_text, "utf-8")
        except OSError as error:
            raise CredentialError(
                f"Kubernetes: cannot read the service account token: {error.strerror}"
            ) from error
        return {
            "headers": {"Authorization": f"Bearer {token.strip()}"},
            "timeout": self._timeout,
            "verify": self._ca_file,
        }


def open_store(
    env: Mapping[str, str],
    tenant: str,
    timeout: float,
    session_factory: Callable[
        [], Any
    ] = requests.Session,  # reason: requests' signatures are wider than Session
    account: Path = SERVICE_ACCOUNT,
) -> KubernetesCredentials:
    """The store in the cluster the pod runs in, with the pod's own account, in
    `CHAT_AGENT_TOKEN_NAMESPACE` (default: the pod's namespace)."""
    host = required_env(env, HOST_ENV, NAME)
    if ":" in host:
        host = f"[{host}]"
    port = env.get(PORT_ENV) or DEFAULT_PORT
    namespace = env.get(NAMESPACE_ENV) or _pod_namespace(account)
    return KubernetesCredentials(
        session_factory(),
        f"https://{host}:{port}",
        namespace,
        account / "token",
        account / "ca.crt",
        tenant,
        timeout,
    )


def _pod_namespace(account: Path) -> str:
    try:
        return (account / "namespace").read_text(encoding="utf-8").strip()
    except OSError as error:
        raise ConfigError(
            f"{NAMESPACE_ENV} is required when {NAME} runs without the pod's"
            f" namespace file ({error.strerror})"
        ) from error


def _check(response: Response) -> None:
    if response.status_code >= ERROR:
        raise CredentialError(f"Kubernetes: HTTP {response.status_code}")
