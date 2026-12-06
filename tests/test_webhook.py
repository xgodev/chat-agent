import hashlib
import json
from collections.abc import Sequence
from dataclasses import dataclass, field

import pytest

from chat_agent.adapters.local import MemoryCredentials, MemoryOutbox
from chat_agent.domain.ports import ConversationError, CredentialError
from chat_agent.domain.webhook import (
    DM_KIND,
    TOKEN_KIND,
    DeliveryError,
    InvalidMessage,
    InvalidSystem,
    InvalidWebhookToken,
    UnknownRecipient,
    Webhook,
)

CREATOR = "ana@acme.example"


@dataclass
class FakeReplier:
    fail: bool = False
    posts: list[tuple[str, str | None, str]] = field(default_factory=list)

    async def post(
        self,
        space: str,
        thread: str | None,
        text: str,
        buttons: Sequence[tuple[str, str]] = (),
    ) -> str:
        if self.fail:
            raise RuntimeError("chat refused")
        self.posts.append((space, thread, text))
        return f"{space}/messages/W1"

    async def update(
        self,
        message: str,
        text: str,
        images: Sequence[str] = (),
        files: Sequence[tuple[str, str]] = (),
        buttons: Sequence[tuple[str, str]] = (),
    ) -> None:
        raise AssertionError("the webhook never updates")


@dataclass
class FailingCredentials:
    gets: int = 0

    async def get(self, user: str, kind: str) -> str | None:
        self.gets += 1
        raise CredentialError("cofre fora")

    async def save(self, user: str, kind: str, token: str) -> None:
        raise CredentialError("cofre fora")


@dataclass
class CountingCredentials(MemoryCredentials):
    saves: int = 0

    def __post_init__(self) -> None:
        super().__init__()

    async def save(self, user: str, kind: str, token: str) -> None:
        self.saves += 1
        await super().save(user, kind, token)


def webhook(
    credentials: MemoryCredentials | None = None, replier: FakeReplier | None = None
) -> Webhook:
    return Webhook(
        credentials or MemoryCredentials(),
        replier or FakeReplier(),
        new_secret=lambda: "s3cr3t",
    )


async def test_issue_returns_system_dot_secret_and_stores_only_its_hash() -> None:
    credentials = MemoryCredentials()
    token = await webhook(credentials).issue("grafana-alerts", CREATOR)
    assert token == "grafana-alerts.s3cr3t"
    stored = json.loads(await credentials.get("grafana-alerts", TOKEN_KIND) or "")
    assert stored == {
        "sha256": hashlib.sha256(b"s3cr3t").hexdigest(),
        "by": CREATOR,
    }


@pytest.mark.parametrize("system", ["", "Grafana", "a b", "-x", "x" * 41, "a.b"])
async def test_issue_refuses_a_bad_system_name(system: str) -> None:
    with pytest.raises(InvalidSystem):
        await webhook().issue(system, CREATOR)


async def test_send_to_a_space_posts_a_new_message() -> None:
    replier = FakeReplier()
    hook = webhook(replier=replier)
    token = await hook.issue("ci", CREATOR)
    message = await hook.send(token, "spaces/GGG", "deploy ok")
    assert message == "spaces/GGG/messages/W1"
    assert replier.posts == [("spaces/GGG", None, "deploy ok")]


async def test_send_to_an_email_posts_in_that_persons_dm() -> None:
    replier = FakeReplier()
    credentials = MemoryCredentials()
    hook = webhook(credentials, replier)
    await hook.remember_dm("Bia@acme.example", "spaces/DM1")
    token = await hook.issue("ci", CREATOR)
    await hook.send(token, "bia@acme.example", "hi")
    assert replier.posts == [("spaces/DM1", None, "hi")]


async def test_send_to_someone_who_never_talked_to_the_bot_is_unknown() -> None:
    hook = webhook()
    token = await hook.issue("ci", CREATOR)
    with pytest.raises(UnknownRecipient):
        await hook.send(token, "bia@acme.example", "hi")


@pytest.mark.parametrize(
    ("to", "text"), [("bia", "hi"), ("spaces/GGG", ""), ("spaces/GGG", "   ")]
)
async def test_send_refuses_a_bad_target_or_empty_text(to: str, text: str) -> None:
    hook = webhook()
    token = await hook.issue("ci", CREATOR)
    with pytest.raises(InvalidMessage):
        await hook.send(token, to, text)


@pytest.mark.parametrize(
    "token", [None, "", "semponto", "ci.wrong", "other.s3cr3t", "Bad Name.s3cr3t"]
)
async def test_send_refuses_a_wrong_token(token: str | None) -> None:
    hook = webhook()
    await hook.issue("ci", CREATOR)
    with pytest.raises(InvalidWebhookToken):
        await hook.send(token, "spaces/GGG", "hi")


async def test_revoke_makes_the_token_stop_working() -> None:
    hook = webhook()
    token = await hook.issue("ci", CREATOR)
    await hook.revoke("ci", CREATOR)
    with pytest.raises(InvalidWebhookToken):
        await hook.send(token, "spaces/GGG", "hi")


async def test_revoke_refuses_a_bad_system_name() -> None:
    with pytest.raises(InvalidSystem):
        await webhook().revoke("A B", CREATOR)


async def test_a_new_issue_replaces_the_old_token() -> None:
    secrets = iter(["first", "segundo"])
    hook = Webhook(MemoryCredentials(), FakeReplier(), new_secret=lambda: next(secrets))
    old = await hook.issue("ci", CREATOR)
    new = await hook.issue("ci", CREATOR)
    with pytest.raises(InvalidWebhookToken):
        await hook.send(old, "spaces/GGG", "hi")
    assert await hook.send(new, "spaces/GGG", "hi")


async def test_chat_refusing_the_post_is_a_delivery_error() -> None:
    hook = webhook(replier=FakeReplier(fail=True))
    token = await hook.issue("ci", CREATOR)
    with pytest.raises(DeliveryError, match="chat refused"):
        await hook.send(token, "spaces/GGG", "hi")


async def test_remember_dm_saves_once_per_space() -> None:
    credentials = CountingCredentials()
    hook = webhook(credentials)
    await hook.remember_dm(CREATOR, "spaces/DM1")
    await hook.remember_dm(CREATOR, "spaces/DM1")
    assert credentials.saves == 1
    assert await credentials.get(CREATOR, DM_KIND) == "spaces/DM1"


async def test_remember_dm_skips_saving_what_the_store_already_has() -> None:
    credentials = CountingCredentials()
    await credentials.save(CREATOR, DM_KIND, "spaces/DM1")
    await webhook(credentials).remember_dm(CREATOR, "spaces/DM1")
    assert credentials.saves == 1


async def test_remember_dm_failing_store_does_not_raise_and_retries_later() -> None:
    credentials = FailingCredentials()
    hook = Webhook(credentials, FakeReplier())
    await hook.remember_dm(CREATOR, "spaces/DM1")
    await hook.remember_dm(CREATOR, "spaces/DM1")
    assert credentials.gets == 2


async def test_the_default_secret_is_random_and_long() -> None:
    hook = Webhook(MemoryCredentials(), FakeReplier())
    first = await hook.issue("ci", CREATOR)
    second = await hook.issue("ci", CREATOR)
    assert first != second
    assert len(first.split(".", 1)[1]) >= 40


async def test_forward_posts_signed_with_who_asked_without_a_token() -> None:
    replier = FakeReplier()
    hook = webhook(replier=replier)
    await hook.remember_dm("jean@acme.example", "spaces/DMJ")
    message = await hook.forward("ana@acme.example", "Jean@acme.example", "meeting 15h")
    assert message == "spaces/DMJ/messages/W1"
    assert replier.posts == [
        (
            "spaces/DMJ",
            None,
            "*Message from ana@acme.example*:\nmeeting 15h",
        )
    ]


async def test_forward_refuses_empty_text() -> None:
    with pytest.raises(InvalidMessage):
        await webhook().forward("ana@acme.example", "spaces/GGG", "  ")


async def test_forward_chat_refusal_is_a_delivery_error() -> None:
    hook = webhook(replier=FakeReplier(fail=True))
    with pytest.raises(DeliveryError, match="chat refused"):
        await hook.forward("ana@acme.example", "spaces/GGG", "hi")


async def test_what_is_sent_goes_to_the_outbox_of_that_space() -> None:
    outbox = MemoryOutbox()
    hook = Webhook(MemoryCredentials(), FakeReplier(), outbox=outbox)
    await hook.remember_dm("jean@acme.example", "spaces/DMJ")
    token = await hook.issue("ci", CREATOR)
    await hook.send(token, "jean@acme.example", "deploy ok")
    await hook.forward("ana@acme.example", "jean@acme.example", "meeting 15h")
    assert await outbox.take("spaces/DMJ") == [
        "deploy ok",
        "*Message from ana@acme.example*:\nmeeting 15h",
    ]
    assert await outbox.take("spaces/DMJ") == []


async def test_a_refused_post_never_goes_to_the_outbox() -> None:
    outbox = MemoryOutbox()
    hook = Webhook(MemoryCredentials(), FakeReplier(fail=True), outbox=outbox)
    with pytest.raises(DeliveryError):
        await hook.forward("ana@acme.example", "spaces/GGG", "hi")
    assert await outbox.take("spaces/GGG") == []


async def test_an_outbox_failure_still_delivers_and_is_logged(
    caplog: pytest.LogCaptureFixture,
) -> None:
    class FailingOutbox:
        async def add(self, space: str, text: str) -> None:
            raise ConversationError("GCS: HTTP 503")

        async def take(self, space: str) -> list[str]:
            raise AssertionError("the webhook never reads")

    replier = FakeReplier()
    hook = Webhook(MemoryCredentials(), replier, outbox=FailingOutbox())
    message = await hook.forward("ana@acme.example", "spaces/GGG", "hi")
    assert message == "spaces/GGG/messages/W1"
    assert "outbox write failed space=spaces/GGG" in caplog.text
