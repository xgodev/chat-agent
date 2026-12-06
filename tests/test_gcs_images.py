import base64
import hashlib
from dataclasses import dataclass, field
from datetime import UTC, datetime
from typing import Any

import pytest

from chat_agent.adapters.gcs_images import GcsImages
from chat_agent.domain.ports import ImageError
from tests.conftest import USER

SIGNER = "chat-agent@acme-prd.iam.gserviceaccount.com"
HASH = hashlib.sha256(USER.encode()).hexdigest()
OBJECT = f"/chat-agent-history/acme/{HASH}/images/abc.png"
NOW = datetime(2026, 11, 29, 13, 5, 9, tzinfo=UTC)


@dataclass
class FakeResponse:
    status_code: int
    body: dict[str, Any] = field(default_factory=dict)

    def json(self) -> dict[str, Any]:
        return self.body


@dataclass
class FakeSession:
    responses: list[FakeResponse]
    calls: list[tuple[str, str, dict[str, Any]]] = field(default_factory=list)

    def put(self, url: str, **kwargs: Any) -> FakeResponse:
        self.calls.append(("PUT", url, kwargs))
        return self.responses.pop(0)

    def post(self, url: str, **kwargs: Any) -> FakeResponse:
        self.calls.append(("POST", url, kwargs))
        return self.responses.pop(0)


def images(session: FakeSession) -> GcsImages:
    return GcsImages(
        session,
        "chat-agent-history",
        "acme",
        SIGNER,
        5.0,
        now=lambda: NOW,
        new_id=lambda: "abc",
    )


SIGNED = FakeResponse(200, {"signedBlob": base64.b64encode(b"\x01\xab").decode()})


async def test_publish_uploads_the_png_under_the_user_and_returns_a_signed_link() -> (
    None
):
    session = FakeSession([FakeResponse(200), SIGNED])
    url = await images(session).publish(USER, b"\x89PNG")

    put = session.calls[0]
    assert put[:2] == ("PUT", f"https://storage.googleapis.com{OBJECT}")
    assert put[2]["data"] == b"\x89PNG"
    assert put[2]["headers"] == {"Content-Type": "image/png"}

    credential = f"{SIGNER}/20261129/auto/storage/goog4_request"
    query = (
        "X-Goog-Algorithm=GOOG4-RSA-SHA256"
        f"&X-Goog-Credential={credential.replace('@', '%40').replace('/', '%2F')}"
        "&X-Goog-Date=20261129T130509Z"
        "&X-Goog-Expires=604800"
        "&X-Goog-SignedHeaders=host"
    )
    canonical = (
        f"GET\n{OBJECT}\n{query}\nhost:storage.googleapis.com\n\nhost\nUNSIGNED-PAYLOAD"
    )
    to_sign = "\n".join(
        [
            "GOOG4-RSA-SHA256",
            "20261129T130509Z",
            "20261129/auto/storage/goog4_request",
            hashlib.sha256(canonical.encode()).hexdigest(),
        ]
    )
    sign = session.calls[1]
    assert sign[1] == (
        "https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/"
        f"{SIGNER}:signBlob"
    )
    assert base64.b64decode(sign[2]["json"]["payload"]).decode() == to_sign
    assert (
        url == f"https://storage.googleapis.com{OBJECT}?{query}&X-Goog-Signature=01ab"
    )


async def test_a_refused_upload_raises() -> None:
    with pytest.raises(ImageError, match="HTTP 403"):
        await images(FakeSession([FakeResponse(403)])).publish(USER, b"png")


async def test_a_refused_signature_raises() -> None:
    with pytest.raises(ImageError, match="HTTP 403"):
        await images(FakeSession([FakeResponse(200), FakeResponse(403)])).publish(
            USER, b"png"
        )


async def test_each_image_gets_a_new_name_and_the_link_todays_date() -> None:
    session = FakeSession([FakeResponse(200), SIGNED, FakeResponse(200), SIGNED])
    store = GcsImages(session, "chat-agent-history", "acme", SIGNER, 5.0)
    first = await store.publish(USER, b"png")
    second = await store.publish(USER, b"png")
    assert session.calls[0][1] != session.calls[2][1]
    assert f"X-Goog-Date={datetime.now(UTC):%Y%m%d}" in first
    assert second.startswith("https://storage.googleapis.com/chat-agent-history/acme/")


async def test_a_file_keeps_its_name_and_type_under_the_user() -> None:
    session = FakeSession([FakeResponse(200), SIGNED])
    url = await images(session).publish_file(USER, "café 1.pdf", b"%PDF")
    path = f"/chat-agent-history/acme/{HASH}/files/abc/caf%C3%A9%201.pdf"
    method, put_url, kwargs = session.calls[0]
    assert (method, put_url) == ("PUT", "https://storage.googleapis.com" + path)
    assert kwargs["headers"]["Content-Type"] == "application/pdf"
    assert url.startswith(f"https://storage.googleapis.com{path}?")


async def test_a_file_of_unknown_type_goes_as_bytes() -> None:
    session = FakeSession([FakeResponse(200), SIGNED])
    await images(session).publish_file(USER, "data", b"x")
    assert session.calls[0][2]["headers"]["Content-Type"] == (
        "application/octet-stream"
    )
