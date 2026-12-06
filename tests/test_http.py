from collections.abc import Sequence
from dataclasses import dataclass, field

import pytest
from fastapi.testclient import TestClient

from chat_agent.adapters.google_token import InvalidToken
from chat_agent.domain.event import ChatRequest
from chat_agent.domain.ports import CredentialError
from chat_agent.domain.service import Reply
from chat_agent.domain.webhook import (
    DeliveryError,
    InvalidMessage,
    InvalidWebhookToken,
    UnknownRecipient,
)
from chat_agent.http import create_app
from tests.conftest import slash_event


@dataclass
class FakeVerifier:
    valid: bool = True

    def verify(self, authorization: str | None) -> None:
        if not self.valid:
            raise InvalidToken("bad")


@dataclass
class FakeReplier:
    fail: bool = False
    posts: list[tuple[str, str | None, str]] = field(default_factory=list)
    buttons: list[list[tuple[str, str]]] = field(default_factory=list)

    async def post(
        self,
        space: str,
        thread: str | None,
        text: str,
        buttons: Sequence[tuple[str, str]] = (),
    ) -> str:
        self.buttons.append(list(buttons))
        if self.fail:
            raise RuntimeError("chat fora")
        self.posts.append((space, thread, text))
        return "spaces/AAA/messages/B1"

    async def update(
        self,
        message: str,
        text: str,
        images: Sequence[str] = (),
        files: Sequence[tuple[str, str]] = (),
        buttons: Sequence[tuple[str, str]] = (),
    ) -> None:
        raise AssertionError("the door never updates")


@dataclass
class FakeService:
    with_followup: bool = True
    buttons: tuple[tuple[str, str], ...] = ()
    received: list[ChatRequest] = field(default_factory=list)
    followups: list[str] = field(default_factory=list)

    async def receive(self, request: ChatRequest) -> Reply:
        self.received.append(request)

        async def followup(message: str) -> None:
            self.followups.append(message)

        return Reply(
            "Pesquisando em /docs...",
            followup if self.with_followup else None,
            self.buttons,
        )


def client(
    service: FakeService | None = None,
    valid: bool = True,
    replier: FakeReplier | None = None,
) -> TestClient:
    return TestClient(
        create_app(
            service or FakeService(), FakeVerifier(valid), replier or FakeReplier()
        ),
        raise_server_exceptions=False,
    )


def test_slow_work_posts_the_placeholder_that_the_followup_turns_into_the_answer() -> (
    None
):
    service, replier = FakeService(), FakeReplier()
    response = client(service, replier=replier).post(
        "/", json=slash_event(), headers={"Authorization": "Bearer x"}
    )
    assert response.status_code == 200
    assert response.json() == {}
    assert replier.posts == [
        ("spaces/AAA", "spaces/AAA/threads/T1", "Pesquisando em /docs...")
    ]
    assert service.received[0].command == "docs"
    assert service.followups == ["spaces/AAA/messages/B1"]


def test_placeholder_that_chat_refuses_is_500_without_followup() -> None:
    service = FakeService()
    response = client(service, replier=FakeReplier(fail=True)).post(
        "/", json=slash_event()
    )
    assert response.status_code == 500
    assert service.followups == []


def test_reply_without_followup_is_the_synchronous_answer() -> None:
    service, replier = FakeService(with_followup=False), FakeReplier()
    response = client(service, replier=replier).post("/", json=slash_event())
    assert response.json() == {"text": "Pesquisando em /docs..."}
    assert replier.posts == []
    assert service.followups == []


def test_synchronous_answer_shows_its_buttons_in_a_card() -> None:
    service = FakeService(with_followup=False, buttons=(("Usar Claude", "https://l"),))
    response = client(service).post("/", json=slash_event())
    assert response.json() == {
        "text": "Pesquisando em /docs...",
        "cardsV2": [
            {
                "cardId": "botoes",
                "card": {
                    "sections": [
                        {
                            "widgets": [
                                {
                                    "buttonList": {
                                        "buttons": [
                                            {
                                                "text": "Usar Claude",
                                                "onClick": {
                                                    "openLink": {"url": "https://l"}
                                                },
                                            }
                                        ]
                                    }
                                }
                            ]
                        }
                    ]
                },
            }
        ],
    }


def test_invalid_token_is_401() -> None:
    response = client(valid=False).post("/", json=slash_event())
    assert response.status_code == 401
    assert response.json() == {"detail": "bad"}


def test_other_event_types_get_empty_reply() -> None:
    response = client().post("/", json={"type": "ADDED_TO_SPACE"})
    assert response.status_code == 200
    assert response.json() == {}


def test_malformed_message_event_is_400() -> None:
    response = client().post("/", json={"type": "MESSAGE"})
    assert response.status_code == 400


def test_healthz() -> None:
    assert client().get("/healthz").json() == {"status": "ok"}


def test_avatar_png() -> None:
    response = client().get("/bot.png")
    assert response.status_code == 200
    assert response.headers["content-type"] == "image/png"
    assert response.content.startswith(b"\x89PNG")


@dataclass
class FakeWebhook:
    error: Exception | None = None
    sent: list[tuple[str | None, str, str]] = field(default_factory=list)

    async def send(self, token: str | None, to: str, text: str) -> str:
        if self.error is not None:
            raise self.error
        self.sent.append((token, to, text))
        return "spaces/GGG/messages/W1"


def webhook_client(hook: FakeWebhook) -> TestClient:
    app = create_app(FakeService(), FakeVerifier(), FakeReplier(), webhook=hook)
    return TestClient(app, raise_server_exceptions=False)


def test_webhook_posts_with_the_bearer_token() -> None:
    hook = FakeWebhook()
    response = webhook_client(hook).post(
        "/webhook",
        json={"to": "spaces/GGG", "text": "hi"},
        headers={"Authorization": "Bearer ci.s3cr3t"},
    )
    assert response.status_code == 200
    assert response.json() == {"message": "spaces/GGG/messages/W1"}
    assert hook.sent == [("ci.s3cr3t", "spaces/GGG", "hi")]


def test_webhook_without_bearer_passes_no_token() -> None:
    hook = FakeWebhook()
    webhook_client(hook).post(
        "/webhook", json={"to": "x", "text": "y"}, headers={"Authorization": "x"}
    )
    webhook_client(hook).post("/webhook", json={"to": "x", "text": "y"})
    assert [token for token, _, _ in hook.sent] == [None, None]


@pytest.mark.parametrize(
    "body", [b"nao e json", b"[]", b'{"to": "x"}', b'{"to": 1, "text": "y"}']
)
def test_webhook_bad_body_is_400(body: bytes) -> None:
    response = webhook_client(FakeWebhook()).post("/webhook", content=body)
    assert response.status_code == 400


@pytest.mark.parametrize(
    ("error", "status"),
    [
        (InvalidWebhookToken("x"), 401),
        (InvalidMessage("x"), 400),
        (UnknownRecipient("x"), 404),
        (DeliveryError("x"), 502),
        (CredentialError("x"), 503),
    ],
)
def test_webhook_errors_have_their_status(error: Exception, status: int) -> None:
    response = webhook_client(FakeWebhook(error)).post(
        "/webhook", json={"to": "spaces/GGG", "text": "hi"}
    )
    assert response.status_code == status


def test_no_webhook_route_without_webhook() -> None:
    response = client().post("/webhook", json={"to": "spaces/GGG", "text": "hi"})
    assert response.status_code == 404
