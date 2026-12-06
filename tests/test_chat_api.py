from dataclasses import dataclass, field
from typing import Any

import pytest

from chat_agent.adapters.chat_api import (
    CLOUD_PLATFORM,
    SCOPE,
    ChatApiMedia,
    ChatApiReplier,
    chat_credentials,
)
from chat_agent.domain.ports import MediaError


@dataclass
class FakeResponse:
    status: int
    content: bytes = b""

    def raise_for_status(self) -> None:
        if self.status >= 400:
            raise RuntimeError(f"HTTP {self.status}")

    def json(self) -> dict[str, Any]:
        return {"name": "spaces/AAA/messages/B1"}


@dataclass
class FakeSession:
    status: int = 200
    calls: list[dict[str, Any]] = field(default_factory=list)

    def post(self, url: str, **kwargs: Any) -> FakeResponse:
        self.calls.append({"method": "POST", "url": url, **kwargs})
        return FakeResponse(self.status)

    def patch(self, url: str, **kwargs: Any) -> FakeResponse:
        self.calls.append({"method": "PATCH", "url": url, **kwargs})
        return FakeResponse(self.status)

    def get(self, url: str, **kwargs: Any) -> FakeResponse:
        self.calls.append({"method": "GET", "url": url, **kwargs})
        return FakeResponse(self.status, b"%PDF sales")


async def test_post_replies_in_the_thread_and_returns_the_message_name() -> None:
    session = FakeSession()
    name = await ChatApiReplier(session, timeout=5.0).post(
        "spaces/AAA", "spaces/AAA/threads/T1", "hi"
    )
    assert name == "spaces/AAA/messages/B1"
    assert session.calls == [
        {
            "method": "POST",
            "url": "https://chat.googleapis.com/v1/spaces/AAA/messages",
            "params": {"messageReplyOption": "REPLY_MESSAGE_FALLBACK_TO_NEW_THREAD"},
            "json": {"text": "hi", "thread": {"name": "spaces/AAA/threads/T1"}},
            "timeout": 5.0,
        }
    ]


async def test_post_without_thread_is_a_new_message() -> None:
    session = FakeSession()
    await ChatApiReplier(session, timeout=5.0).post("spaces/AAA", None, "hi")
    assert session.calls == [
        {
            "method": "POST",
            "url": "https://chat.googleapis.com/v1/spaces/AAA/messages",
            "params": {},
            "json": {"text": "hi"},
            "timeout": 5.0,
        }
    ]


async def test_post_with_buttons_puts_them_in_a_card() -> None:
    session = FakeSession()
    await ChatApiReplier(session, timeout=5.0).post(
        "spaces/AAA", None, "hi", (("Usar Gemini", "https://g"),)
    )
    button = {"text": "Usar Gemini", "onClick": {"openLink": {"url": "https://g"}}}
    assert session.calls[0]["json"] == {
        "text": "hi",
        "cardsV2": [
            {
                "cardId": "botoes",
                "card": {
                    "sections": [{"widgets": [{"buttonList": {"buttons": [button]}}]}]
                },
            }
        ],
    }


async def test_update_with_buttons_puts_them_in_a_card() -> None:
    session = FakeSession()
    await ChatApiReplier(session, timeout=5.0).update(
        "spaces/AAA/messages/B1", "hi", buttons=(("Usar Gemini", "https://g"),)
    )
    assert session.calls[0]["params"] == {"updateMask": "text,cardsV2"}
    assert session.calls[0]["json"]["cardsV2"][0]["cardId"] == "botoes"


async def test_update_replaces_the_message_text() -> None:
    session = FakeSession()
    await ChatApiReplier(session, timeout=5.0).update(
        "spaces/AAA/messages/B1", "answer"
    )
    assert session.calls == [
        {
            "method": "PATCH",
            "url": "https://chat.googleapis.com/v1/spaces/AAA/messages/B1",
            "params": {"updateMask": "text"},
            "json": {"text": "answer"},
            "timeout": 5.0,
        }
    ]


async def test_update_with_images_shows_them_in_a_card_under_the_text() -> None:
    session = FakeSession()
    await ChatApiReplier(session, timeout=5.0).update(
        "spaces/AAA/messages/B1", "answer", ["https://img/1.png", "https://img/2.png"]
    )
    assert session.calls[0]["params"] == {"updateMask": "text,cardsV2"}
    assert session.calls[0]["json"] == {
        "text": "answer",
        "cardsV2": [
            {
                "cardId": "images",
                "card": {
                    "sections": [
                        {
                            "widgets": [
                                {
                                    "image": {
                                        "imageUrl": "https://img/1.png",
                                        "altText": "Image 1 of the answer",
                                    }
                                },
                                {
                                    "image": {
                                        "imageUrl": "https://img/2.png",
                                        "altText": "Image 2 of the answer",
                                    }
                                },
                            ]
                        }
                    ]
                },
            }
        ],
    }


async def test_update_with_files_shows_a_button_per_file_not_the_link_in_the_text() -> (
    None
):
    session = FakeSession()
    await ChatApiReplier(session, timeout=5.0).update(
        "spaces/AAA/messages/B1",
        "answer",
        files=[("price.pdf", "https://arq/price.pdf?s=1&t=2")],
    )
    assert session.calls[0]["params"] == {"updateMask": "text,cardsV2"}
    assert session.calls[0]["json"] == {
        "text": "answer",
        "cardsV2": [
            {
                "cardId": "files",
                "card": {
                    "sections": [
                        {
                            "header": "Arquivos (links valem 7 dias)",
                            "widgets": [
                                {
                                    "buttonList": {
                                        "buttons": [
                                            {
                                                "text": "price.pdf",
                                                "onClick": {
                                                    "openLink": {
                                                        "url": "https://arq/price.pdf?s=1&t=2"
                                                    }
                                                },
                                            }
                                        ]
                                    }
                                }
                            ],
                        }
                    ]
                },
            }
        ],
    }


async def test_update_raises_on_http_error() -> None:
    with pytest.raises(RuntimeError, match="HTTP 404"):
        await ChatApiReplier(FakeSession(status=404), timeout=5.0).update(
            "spaces/AAA/messages/B1", "hi"
        )


async def test_post_raises_on_http_error() -> None:
    with pytest.raises(RuntimeError, match="HTTP 403"):
        await ChatApiReplier(FakeSession(status=403), timeout=5.0).post(
            "spaces/AAA", "t", "hi"
        )


@dataclass
class FakeGoogle:
    """Records `google.auth.default` and impersonation calls."""

    calls: list[tuple[str, Any]] = field(default_factory=list)

    def default(self, *, scopes: list[str]) -> tuple[str, None]:
        self.calls.append(("default", scopes))
        return "pod-credentials", None

    def impersonate(
        self,
        *,
        source_credentials: str,
        target_principal: str,
        target_scopes: list[str],
    ) -> str:
        self.calls.append(
            ("impersonate", (source_credentials, target_principal, target_scopes))
        )
        return "app-credentials"


def test_without_service_account_uses_pod_credentials_with_chat_scope() -> None:
    google = FakeGoogle()
    assert chat_credentials(None, google.default, google.impersonate) == (
        "pod-credentials"
    )
    assert google.calls == [("default", [SCOPE])]


def test_service_account_is_impersonated_with_chat_scope() -> None:
    google = FakeGoogle()
    credentials = chat_credentials(
        "claude-bot@acme-ai-prd.iam.gserviceaccount.com",
        google.default,
        google.impersonate,
    )
    assert credentials == "app-credentials"
    assert google.calls == [
        ("default", [CLOUD_PLATFORM]),
        (
            "impersonate",
            (
                "pod-credentials",
                "claude-bot@acme-ai-prd.iam.gserviceaccount.com",
                [SCOPE],
            ),
        ),
    ]


async def test_download_reads_the_attachment_bytes_through_media_download() -> None:
    session = FakeSession()
    content = await ChatApiMedia(session, timeout=5.0).download(
        "spaces/AAA/attachments/R1"
    )
    assert content == b"%PDF sales"
    assert session.calls == [
        {
            "method": "GET",
            "url": "https://chat.googleapis.com/v1/media/spaces/AAA/attachments/R1",
            "params": {"alt": "media"},
            "timeout": 5.0,
        }
    ]


async def test_download_raises_media_error_on_http_error() -> None:
    with pytest.raises(MediaError, match="HTTP 403"):
        await ChatApiMedia(FakeSession(status=403), timeout=5.0).download("r")
