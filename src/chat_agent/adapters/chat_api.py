"""`Replier` and `Media` on the Google Chat REST API, authenticated as the app (scope `chat.bot`)."""

import asyncio
from collections.abc import Sequence
from typing import Any, Protocol

import google.auth
from google.auth import impersonated_credentials
from google.auth.transport.requests import AuthorizedSession

from chat_agent.domain.ports import MediaError

CHAT_API = "https://chat.googleapis.com/v1"
SCOPE = "https://www.googleapis.com/auth/chat.bot"
CLOUD_PLATFORM = "https://www.googleapis.com/auth/cloud-platform"
FILES_HEADER = "Arquivos (links valem 7 dias)"


class Response(Protocol):
    @property
    def content(self) -> bytes: ...

    def raise_for_status(self) -> None: ...

    def json(self) -> Any: ...  # reason: JSON body of any shape


class Session(Protocol):
    def post(self, url: str, **kwargs: Any) -> Response: ...

    def patch(self, url: str, **kwargs: Any) -> Response: ...

    def get(self, url: str, **kwargs: Any) -> Response: ...


class ChatApiReplier:
    """Posts with `spaces.messages.create` and edits with `spaces.messages.patch`."""

    def __init__(self, session: Session, timeout: float) -> None:
        self._session = session
        self._timeout = timeout

    async def post(
        self,
        space: str,
        thread: str | None,
        text: str,
        buttons: Sequence[tuple[str, str]] = (),
    ) -> str:
        """Post `text` in `thread` (a new message when `None`), with a card of
        `buttons` under it when there are any, and return its name.

        Raise the HTTP error when Chat refuses it.
        """
        params: dict[str, str] = {}
        body: dict[str, Any] = {"text": text} if text else {}
        if buttons:
            body["cardsV2"] = [button_card(buttons)]
        if thread is not None:
            params["messageReplyOption"] = "REPLY_MESSAGE_FALLBACK_TO_NEW_THREAD"
            body["thread"] = {"name": thread}
        response = await asyncio.to_thread(
            self._session.post,
            f"{CHAT_API}/{space}/messages",
            params=params,
            json=body,
            timeout=self._timeout,
        )
        response.raise_for_status()
        return str(response.json()["name"])

    async def update(
        self,
        message: str,
        text: str,
        images: Sequence[str] = (),
        files: Sequence[tuple[str, str]] = (),
        buttons: Sequence[tuple[str, str]] = (),
    ) -> None:
        """Replace the text of `message`, with a card of `images` (links) and one of
        `files` (a button per `(name, link)`) under it when there are any; raise the
        HTTP error when Chat refuses it.

        A file goes as a button because Chat does not render `<link|name>` in the
        text: it keeps `|name` inside the link and breaks its signature.
        """
        body: dict[str, Any] = {"text": text}
        mask = "text"
        cards = (
            ([_image_card(images)] if images else [])
            + ([_file_card(files)] if files else [])
            + ([button_card(buttons)] if buttons else [])
        )
        if cards:
            body["cardsV2"] = cards
            mask = "text,cardsV2"
        response = await asyncio.to_thread(
            self._session.patch,
            f"{CHAT_API}/{message}",
            params={"updateMask": mask},
            json=body,
            timeout=self._timeout,
        )
        response.raise_for_status()


def _image_card(images: Sequence[str]) -> dict[str, Any]:
    widgets = [
        {"image": {"imageUrl": url, "altText": f"Image {index} of the answer"}}
        for index, url in enumerate(images, start=1)
    ]
    return {"cardId": "images", "card": {"sections": [{"widgets": widgets}]}}


def _file_card(files: Sequence[tuple[str, str]]) -> dict[str, Any]:
    buttons = [
        {"text": name, "onClick": {"openLink": {"url": url}}} for name, url in files
    ]
    return {
        "cardId": "files",
        "card": {
            "sections": [
                {
                    "header": FILES_HEADER,
                    "widgets": [{"buttonList": {"buttons": buttons}}],
                }
            ]
        },
    }


def button_card(buttons: Sequence[tuple[str, str]]) -> dict[str, Any]:
    """Card with a button per `(label, link)` that opens the link."""
    widgets = [
        {
            "buttonList": {
                "buttons": [
                    {"text": label, "onClick": {"openLink": {"url": url}}}
                    for label, url in buttons
                ]
            }
        }
    ]
    return {"cardId": "botoes", "card": {"sections": [{"widgets": widgets}]}}


class ChatApiMedia:
    """Downloads attachments with `media.download`, which takes the app's `chat.bot`."""

    def __init__(self, session: Session, timeout: float) -> None:
        self._session = session
        self._timeout = timeout

    async def download(self, resource: str) -> bytes:
        """Bytes of the attachment `resource`; raise `MediaError` when Chat refuses."""
        try:
            response = await asyncio.to_thread(
                self._session.get,
                f"{CHAT_API}/media/{resource}",
                params={"alt": "media"},
                timeout=self._timeout,
            )
            response.raise_for_status()
        except Exception as error:  # reason: requests and google-auth raise many types; re-raised typed
            raise MediaError(str(error)) from error
        return bytes(response.content)


class DefaultCredentials(Protocol):
    def __call__(
        self, *, scopes: list[str]
    ) -> tuple[Any, Any]: ...  # reason: google-auth credential types vary per runtime


class Impersonate(Protocol):
    def __call__(
        self,
        *,
        source_credentials: Any,  # reason: any google-auth credential
        target_principal: str,
        target_scopes: list[str],
    ) -> Any: ...  # reason: google-auth credential


def chat_credentials(
    service_account: str | None,
    default: DefaultCredentials = google.auth.default,
    impersonate: Impersonate = impersonated_credentials.Credentials,
) -> Any:  # reason: google-auth credential
    """Pod credentials with `chat.bot`; with `service_account`, impersonate it instead.

    The Chat app lives in another GCP project than the pod, and `chat.bot` only works
    for a service account of the app's project, so the pod account impersonates it.
    """
    if service_account is None:
        credentials, _ = default(scopes=[SCOPE])
        return credentials
    source, _ = default(scopes=[CLOUD_PLATFORM])
    return impersonate(
        source_credentials=source,
        target_principal=service_account,
        target_scopes=[SCOPE],
    )


def default_session(
    service_account: str | None,
) -> AuthorizedSession:  # pragma: no cover  # reason: needs real Google credentials
    """Session with the runtime's default credentials (Workload Identity), impersonating `service_account` when given."""
    return AuthorizedSession(chat_credentials(service_account))  # type: ignore[no-untyped-call]  # reason: google-auth ships no hints for it
