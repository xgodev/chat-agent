"""`Images` on a GCS bucket: each PNG or file under its user, reached by a signed link.

The app cannot attach files to a Chat message (`media.upload` needs a user's login),
so a card shows the image by link. The bucket stays private: the link is a V4 signed
URL, signed by the IAM `signBlob` of `signer` (Workload Identity has no private key;
the pod may impersonate it and it reads the bucket), valid for 7 days, the most V4
allows. The bucket's lifecycle deletes the image in 7 days.
"""

import asyncio
import base64
import hashlib
import mimetypes
import uuid
from collections.abc import Callable
from datetime import UTC, datetime
from typing import Any, Protocol
from urllib.parse import quote

from chat_agent.domain.ports import ImageError

HOST = "storage.googleapis.com"
IAM = "https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts"
ALGORITHM = "GOOG4-RSA-SHA256"
EXPIRES = 7 * 24 * 3600
ERROR = 400


class Response(Protocol):
    status_code: int

    def json(self) -> Any: ...  # reason: JSON body of any shape


class HttpSession(Protocol):
    # reason for Any: the kwargs of `requests`
    def put(self, url: str, **kwargs: Any) -> Response: ...

    def post(self, url: str, **kwargs: Any) -> Response: ...


def _now() -> datetime:
    return datetime.now(UTC)


def _new_id() -> str:
    return uuid.uuid4().hex


class GcsImages:
    """Objects `<tenant>/<sha256(email)>/images/<id>.png` and `<tenant>/<sha256(email)>/
    files/<id>/<name>` in `bucket`, signed by `signer`."""

    def __init__(
        self,
        session: HttpSession,
        bucket: str,
        tenant: str,
        signer: str,
        timeout: float,
        now: Callable[[], datetime] = _now,
        new_id: Callable[[], str] = _new_id,
    ) -> None:
        self._session = session
        self._bucket = bucket
        self._tenant = tenant
        self._signer = signer
        self._timeout = timeout
        self._now = now
        self._new_id = new_id

    async def publish(self, user: str, png: bytes) -> str:
        """Upload `png` and return its signed link."""
        path = f"{self._folder(user)}/images/{quote(self._new_id())}.png"
        return await self._upload(path, png, "image/png")

    async def publish_file(self, user: str, name: str, content: bytes) -> str:
        """Upload the file `name` (kept as the link's last part) and return its link."""
        kind = mimetypes.guess_type(name)[0] or "application/octet-stream"
        path = f"{self._folder(user)}/files/{quote(self._new_id())}/{quote(name)}"
        return await self._upload(path, content, kind)

    def _folder(self, user: str) -> str:
        digest = hashlib.sha256(user.lower().encode()).hexdigest()
        return f"/{self._bucket}/{self._tenant}/{digest}"

    async def _upload(self, path: str, content: bytes, kind: str) -> str:
        response = await asyncio.to_thread(
            self._session.put,
            f"https://{HOST}{path}",
            data=content,
            headers={"Content-Type": kind},
            timeout=self._timeout,
        )
        _check(response)
        return await self._sign(path)

    async def _sign(self, path: str) -> str:
        """V4 signed GET link of `path` (Google guide: signing URLs manually)."""
        moment = self._now()
        stamp = moment.strftime("%Y%m%dT%H%M%SZ")
        scope = f"{moment:%Y%m%d}/auto/storage/goog4_request"
        params = {
            "X-Goog-Algorithm": ALGORITHM,
            "X-Goog-Credential": f"{self._signer}/{scope}",
            "X-Goog-Date": stamp,
            "X-Goog-Expires": str(EXPIRES),
            "X-Goog-SignedHeaders": "host",
        }
        query = "&".join(
            f"{quote(key, safe='')}={quote(value, safe='')}"
            for key, value in sorted(params.items())
        )
        canonical = "\n".join(
            ["GET", path, query, f"host:{HOST}\n", "host", "UNSIGNED-PAYLOAD"]
        )
        to_sign = "\n".join(
            [ALGORITHM, stamp, scope, hashlib.sha256(canonical.encode()).hexdigest()]
        )
        response = await asyncio.to_thread(
            self._session.post,
            f"{IAM}/{self._signer}:signBlob",
            json={"payload": base64.b64encode(to_sign.encode()).decode()},
            timeout=self._timeout,
        )
        _check(response)
        signature = base64.b64decode(response.json()["signedBlob"]).hex()
        return f"https://{HOST}{path}?{query}&X-Goog-Signature={signature}"


def _check(response: Response) -> None:
    if response.status_code >= ERROR:
        raise ImageError(f"GCS: HTTP {response.status_code}")
