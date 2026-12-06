"""HTTP endpoint Google Chat calls for every event."""

from collections.abc import Callable
from contextlib import AbstractAsyncContextManager
from html import escape
from pathlib import Path
from typing import Any, Protocol

from fastapi import BackgroundTasks, FastAPI, Header, HTTPException, Request
from fastapi.responses import FileResponse, HTMLResponse

from chat_agent.adapters.chat_api import button_card
from chat_agent.adapters.google_token import InvalidToken
from chat_agent.adapters.mcp_oauth import CALLBACK_PATH, InvalidState
from chat_agent.domain.event import ChatRequest, InvalidEvent, parse_event
from chat_agent.domain.ports import CredentialError, Replier
from chat_agent.domain.service import Reply
from chat_agent.domain.webhook import (
    DeliveryError,
    InvalidMessage,
    InvalidWebhookToken,
    UnknownRecipient,
)


class Verifier(Protocol):
    def verify(self, authorization: str | None) -> None: ...


class Service(Protocol):
    async def receive(self, request: ChatRequest) -> Reply: ...


class Sender(Protocol):
    async def send(self, token: str | None, to: str, text: str) -> str: ...


class Authorization(Protocol):
    async def complete(self, code: str, state: str) -> tuple[str, str]: ...


WEBHOOK_PATH = "/webhook"
BEARER = "Bearer "
WEBHOOK_STATUS: tuple[tuple[type[Exception], int], ...] = (
    (InvalidWebhookToken, 401),
    (InvalidMessage, 400),
    (UnknownRecipient, 404),
    (DeliveryError, 502),
    (CredentialError, 503),
)

AVATAR = Path(__file__).parent / "static" / "bot.png"

Lifespan = Callable[[FastAPI], AbstractAsyncContextManager[None]]


DONE = "{kind} is connected. Go back to the chat and ask again."
FAILED = "I could not connect: {reason}. Ask for a new link in the chat."


def create_health_app(
    lifespan: Lifespan | None = None, oauth: Authorization | None = None
) -> FastAPI:
    """App with `GET /healthz`; `lifespan` wraps its run.

    With `oauth`, also the OAuth callback of the tenant's `oauth` MCP servers, where
    the user's browser lands after authorizing.
    """
    app = FastAPI(title="chat-agent", lifespan=lifespan)

    @app.get("/healthz")
    async def healthz() -> dict[str, str]:
        return {"status": "ok"}

    if oauth is not None:
        _oauth_callback(app, oauth)
    return app


def _oauth_callback(app: FastAPI, oauth: Authorization) -> None:
    @app.get(CALLBACK_PATH)
    async def callback(
        code: str | None = None, state: str | None = None, error: str | None = None
    ) -> HTMLResponse:
        if error is not None or code is None or state is None:
            return _page(FAILED.format(reason=error or "incomplete authorization"), 400)
        try:
            _, kind = await oauth.complete(code, state)
        except InvalidState as invalid:
            return _page(FAILED.format(reason=str(invalid)), 400)
        except CredentialError as failure:
            return _page(FAILED.format(reason=str(failure)), 502)
        return _page(DONE.format(kind=kind), 200)


def _page(text: str, status: int) -> HTMLResponse:
    body = (
        "<!doctype html><meta charset=utf-8><title>chat-agent</title>"
        f"<p>{escape(text)}</p>"
    )
    return HTMLResponse(body, status_code=status)


def create_app(
    service: Service,
    verifier: Verifier,
    replier: Replier,
    lifespan: Lifespan | None = None,
    webhook: Sender | None = None,
    oauth: Authorization | None = None,
) -> FastAPI:
    """App with `POST /` (Chat events), `GET /bot.png` and `GET /healthz`; `lifespan` wraps its run.

    With `webhook`, also `POST /webhook`, where other systems send messages; with
    `oauth`, also the OAuth callback (`create_health_app`).

    A reply without followup is the synchronous answer. With a followup, the reply is
    posted through `replier` (a synchronous answer has no name to edit later) and the
    followup turns that message into the answer.
    """
    app = create_health_app(lifespan, oauth)

    @app.post("/")
    async def on_event(
        request: Request,
        background: BackgroundTasks,
        authorization: str | None = Header(default=None),
    ) -> dict[str, Any]:
        try:
            verifier.verify(authorization)
        except InvalidToken as error:
            raise HTTPException(status_code=401, detail=str(error)) from error
        try:
            chat_request = parse_event(await request.json())
        except InvalidEvent as error:
            raise HTTPException(status_code=400, detail=str(error)) from error
        if chat_request is None:
            return {}
        reply = await service.receive(chat_request)
        if reply.followup is None:
            if reply.buttons:
                card = {"cardsV2": [button_card(reply.buttons)]}
                return {"text": reply.text, **card} if reply.text else card
            return {"text": reply.text}
        message = await replier.post(
            chat_request.space, chat_request.thread, reply.text, reply.buttons
        )
        background.add_task(reply.followup, message)
        return {}

    @app.get("/bot.png")
    async def avatar() -> FileResponse:
        """Chat app avatar (Google Chat needs a public https URL)."""
        return FileResponse(AVATAR, media_type="image/png")

    if webhook is not None:
        _webhook(app, webhook)
    return app


def _webhook(app: FastAPI, webhook: Sender) -> None:
    @app.post(WEBHOOK_PATH)
    async def send(
        request: Request, authorization: str | None = Header(default=None)
    ) -> dict[str, str]:
        """`{"to": "spaces/..." or an email, "text": "..."}` with `Bearer <token>`."""
        try:
            body = await request.json()
        except ValueError as error:
            raise HTTPException(
                status_code=400, detail="the body is not JSON"
            ) from error
        to = body.get("to") if isinstance(body, dict) else None
        text = body.get("text") if isinstance(body, dict) else None
        if not isinstance(to, str) or not isinstance(text, str):
            raise HTTPException(status_code=400, detail="expected {to, text} as text")
        token = None
        if authorization is not None and authorization.startswith(BEARER):
            token = authorization.removeprefix(BEARER)
        try:
            message = await webhook.send(token, to, text)
        except tuple(kind for kind, _ in WEBHOOK_STATUS) as error:
            status = next(
                code for kind, code in WEBHOOK_STATUS if isinstance(error, kind)
            )
            raise HTTPException(status_code=status, detail=str(error)) from error
        return {"message": message}
