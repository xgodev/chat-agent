import json
from pathlib import Path
from typing import Any

import httpx
from fastapi import FastAPI

from chat_agent.adapters.docs_index import DocsIndex
from chat_agent.adapters.learning_http import ChatDoor, DocsDoor, LearningDoor, McpDoor
from chat_agent.adapters.local import MemoryCredentials
from chat_agent.domain.webhook import Webhook
from tests.conftest import Named
from tests.test_gitlab_issues import FakeGitLab, issues
from tests.test_webhook import FakeReplier

URL = "http://127.0.0.1:8080/learn/mcp"
CALL = {
    "jsonrpc": "2.0",
    "id": 1,
    "method": "tools/call",
    "params": {
        "name": "record",
        "arguments": {"title": "billing", "description": "missing"},
    },
}
ACCEPT = {"Accept": "application/json, text/event-stream"}


def app(door: McpDoor) -> FastAPI:
    fastapi = FastAPI()
    fastapi.mount("/learn", door)
    return fastapi


async def post(door: LearningDoor, headers: dict[str, str]) -> httpx.Response:
    transport = httpx.ASGITransport(app=app(door))
    async with httpx.AsyncClient(transport=transport) as client:
        return await client.post(URL, json=CALL, headers={**ACCEPT, **headers})


async def test_a_question_gets_a_server_with_its_own_token() -> None:
    door = LearningDoor(issues(FakeGitLab()), URL)
    async with door.question("ana@acme.example") as server:
        assert server["httpUrl"] == URL
        token = server["headers"]["Authorization"]
        assert token.startswith("Bearer ") and len(token) > 40
        async with door.question("bia@acme.example") as other:
            assert other["headers"]["Authorization"] != token


async def test_record_signs_with_the_email_of_that_question() -> None:
    gitlab = FakeGitLab()
    door = LearningDoor(issues(gitlab), URL)
    async with door.question("ana@acme.example") as server:
        response = await post(door, server["headers"])
    assert response.status_code == 200
    result: dict[str, Any] = response.json()["result"]
    assert not result.get("isError")
    method, _, _, body = gitlab.calls[-1]
    assert method == "POST"
    assert body["description"].endswith("Requested by ana@acme.example in the chat.")


async def test_without_a_token_the_door_is_closed() -> None:
    gitlab = FakeGitLab()
    door = LearningDoor(issues(gitlab), URL)
    async with door.question("ana@acme.example"):
        assert (await post(door, {})).status_code == 401
        assert (await post(door, {"Authorization": "Bearer x"})).status_code == 401
    assert gitlab.calls == []


async def test_the_token_dies_with_its_question() -> None:
    door = LearningDoor(issues(FakeGitLab()), URL)
    async with door.question("ana@acme.example") as server:
        headers = server["headers"]
    response = await post(door, headers)
    assert response.status_code == 401
    assert json.loads(response.text) == {"detail": "invalid token"}


async def test_the_docs_door_answers_search_docs(tmp_path: Path) -> None:
    file = tmp_path / "docs" / "billing.md"
    file.parent.mkdir(parents=True)
    file.write_text("# Billing\nprice\n")
    index = DocsIndex(
        Named(lambda texts, task: [[1.0] for _ in texts]),
        tmp_path / "v.db",
        Path("docs"),
    )
    await index.update(tmp_path)
    door = DocsDoor(index, "http://127.0.0.1:8080/docs/mcp")
    fastapi = FastAPI()
    fastapi.mount("/docs", door)
    call = {**CALL, "params": {"name": "search_docs", "arguments": {"question": "x"}}}
    async with door.question("ana@acme.example") as server:
        transport = httpx.ASGITransport(app=fastapi)
        async with httpx.AsyncClient(transport=transport) as client:
            response = await client.post(
                "http://127.0.0.1:8080/docs/mcp",
                json=call,
                headers={**ACCEPT, **server["headers"]},
            )
    result: dict[str, Any] = response.json()["result"]
    assert str(file) in result["content"][0]["text"]


async def test_the_chat_door_sends_signed_with_that_question() -> None:
    replier = FakeReplier()
    door = ChatDoor(Webhook(MemoryCredentials(), replier), URL)
    call = {
        "jsonrpc": "2.0",
        "id": 1,
        "method": "tools/call",
        "params": {
            "name": "send_message",
            "arguments": {"to": "spaces/GGG", "text": "hi"},
        },
    }
    async with door.question("ana@acme.example") as server:
        transport = httpx.ASGITransport(app=app(door))
        async with httpx.AsyncClient(transport=transport) as client:
            response = await client.post(
                URL, json=call, headers={**ACCEPT, **server["headers"]}
            )
    assert response.status_code == 200
    assert replier.posts == [
        ("spaces/GGG", None, "*Message from ana@acme.example*:\nhi")
    ]
