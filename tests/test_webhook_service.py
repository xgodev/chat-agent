from dataclasses import dataclass, field

from chat_agent.adapters.local import MemoryCredentials
from chat_agent.domain.event import ChatRequest
from chat_agent.domain.service import Reply
from chat_agent.domain.webhook import DM_KIND, Webhook
from chat_agent.domain.webhook_service import WebhookService
from tests.conftest import USER
from tests.test_webhook import FailingCredentials, FakeReplier


@dataclass
class FakeService:
    received: list[ChatRequest] = field(default_factory=list)

    async def receive(self, request: ChatRequest) -> Reply:
        self.received.append(request)
        return Reply("answer")


def request(
    command: str | None = None, question: str = "", direct: bool = True
) -> ChatRequest:
    space = "spaces/DM1" if direct else "spaces/GGG"
    return ChatRequest(
        space=space,
        thread=None if direct else f"{space}/threads/T1",
        command=command,
        question=question,
        user=USER,
        direct=direct,
    )


def service(
    credentials: MemoryCredentials | FailingCredentials | None = None,
) -> tuple[WebhookService, FakeService, MemoryCredentials | FailingCredentials]:
    store = credentials if credentials is not None else MemoryCredentials()
    inner = FakeService()
    hook = Webhook(store, FakeReplier(), new_secret=lambda: "s3cr3t")
    return WebhookService(inner, hook, "https://bot/webhook"), inner, store


async def test_other_messages_go_to_the_bot() -> None:
    door, inner, _ = service()
    reply = await door.receive(request(question="hi", direct=False))
    assert reply.text == "answer"
    assert len(inner.received) == 1


async def test_a_direct_message_records_the_persons_dm() -> None:
    door, inner, store = service()
    await door.receive(request(question="hi"))
    assert await store.get(USER, DM_KIND) == "spaces/DM1"
    assert len(inner.received) == 1


async def test_a_space_message_records_no_dm() -> None:
    door, _, store = service()
    await door.receive(request(question="hi", direct=False))
    assert await store.get(USER, DM_KIND) is None


async def test_webhook_alone_in_a_group_tells_its_space() -> None:
    door, inner, _ = service()
    reply = await door.receive(request("webhook", direct=False))
    assert "spaces/GGG" in reply.text
    assert not inner.received


async def test_webhook_alone_in_private_explains_how_to_use() -> None:
    door, _, _ = service()
    reply = await door.receive(request("webhook"))
    assert "/webhook <system>" in reply.text
    assert "send messages through me" in reply.text


async def test_webhook_system_in_private_shows_the_token_and_url() -> None:
    door, _, _ = service()
    reply = await door.receive(request("webhook", "grafana"))
    assert "grafana.s3cr3t" in reply.text
    assert "https://bot/webhook" in reply.text
    assert '"to": "the person\'s email" or "spaces/..."' in reply.text


async def test_webhook_system_in_a_group_never_shows_a_token() -> None:
    door, _, store = service()
    reply = await door.receive(request("webhook", "grafana", direct=False))
    assert "s3cr3t" not in reply.text
    assert "in private" in reply.text
    assert await store.get("grafana", "webhook") is None


async def test_webhook_revoke_disables_the_system() -> None:
    door, _, _ = service()
    await door.receive(request("webhook", "grafana"))
    reply = await door.receive(request("webhook", "revoke grafana", direct=False))
    assert "grafana" in reply.text
    assert "revoked" in reply.text


async def test_webhook_bad_system_name_says_the_rule() -> None:
    door, _, _ = service()
    reply = await door.receive(request("webhook", "Meu Sistema"))
    assert "lowercase" in reply.text
    reply = await door.receive(request("webhook", "revoke"))
    assert "lowercase" in reply.text


async def test_webhook_store_failure_is_said() -> None:
    door, _, _ = service(FailingCredentials())
    reply = await door.receive(request("webhook", "grafana"))
    assert "cofre fora" in reply.text
