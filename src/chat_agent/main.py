"""Wiring: settings -> adapters -> service -> HTTP or Pub/Sub door."""

import asyncio
import logging
import os
from collections.abc import AsyncIterator, Callable, Mapping
from contextlib import AsyncExitStack, asynccontextmanager, suppress
from pathlib import Path
from typing import Any

import requests
from fastapi import FastAPI

from chat_agent.adapters.agent_sdk import SdkAgent
from chat_agent.adapters.chat_api import ChatApiMedia, ChatApiReplier, default_session
from chat_agent.adapters.cli_plugins import Cli, CliPlugins, cli_runner
from chat_agent.adapters.docs_index import CACHE, DocsIndex, keep_indexed
from chat_agent.adapters.embedders import EMBEDDERS, EmbedderFactory
from chat_agent.adapters.gcs_conversations import GcsConversations
from chat_agent.adapters.gcs_images import GcsImages
from chat_agent.adapters.gcs_outbox import GcsOutbox
from chat_agent.adapters.gemini_cli import GeminiAgent
from chat_agent.adapters.git_marketplace import GitMarketplace
from chat_agent.adapters.gitlab_issues import GitLabIssues
from chat_agent.adapters.google_token import GoogleChatVerifier
from chat_agent.adapters.ia_login import ClaudeLogin, GeminiLogin
from chat_agent.adapters.learned_notice import Checker, LearnedNotice, keep_checking
from chat_agent.adapters.learning_http import ChatDoor, DocsDoor, LearningDoor
from chat_agent.adapters.learning_notice import LearningNotice
from chat_agent.adapters.local import (
    AcceptAnyVerifier,
    FixedPlugins,
    LogReplier,
    MemoryConversations,
    MemoryCredentials,
    MemoryOutbox,
)
from chat_agent.adapters.mcp_oauth import CALLBACK_PATH, McpOAuth, OAuthCredentials
from chat_agent.adapters.pubsub_subscriber import (
    PubSubSubscriber,
    SubscriberClient,
    default_subscriber_client,
)
from chat_agent.adapters.remote_docs import RemoteDocs, search_api
from chat_agent.adapters.secret_manager import default_secrets_session
from chat_agent.adapters.token_refresh import RefreshCredentials
from chat_agent.adapters.token_stores import TOKEN_STORES, TokenStore
from chat_agent.config import (
    EMBEDDER_ENV,
    TOKEN_STORE_ENV,
    ConfigError,
    Mode,
    Settings,
)
from chat_agent.domain.command import Command, load_catalog
from chat_agent.domain.limited_agent import LimitedAgent
from chat_agent.domain.plugins import refresh_every
from chat_agent.domain.ports import (
    Conversations,
    Credentials,
    Images,
    Login,
    Media,
    Outbox,
    PluginError,
    Plugins,
    Replier,
)
from chat_agent.domain.routed_agent import RoutedAgent
from chat_agent.domain.service import BotService
from chat_agent.domain.timed_agent import TimedAgent
from chat_agent.domain.webhook import Webhook
from chat_agent.domain.webhook_service import WebhookService
from chat_agent.http import (
    WEBHOOK_PATH,
    Lifespan,
    Verifier,
    create_app,
    create_health_app,
)
from chat_agent.pubsub import PubSubDoor

logger = logging.getLogger(__name__)

LEARNING_PATH = "/learn"
"""Where the bot serves the `learn` MCP to the Gemini CLI."""
DOCS_PATH = "/docs"
"""Where the bot serves the `docs` MCP to the Gemini CLI."""
CHAT_PATH = "/chat"
"""Where the bot serves the `chat` MCP (`send_message`) to the Gemini CLI."""
DOCS_CHECK_SECONDS = 60
"""How often the indexer looks for a new marketplace commit to index."""
LEARNED_CHECK_SECONDS = 300
"""How often the bot looks for learning items closed since the last look."""


def build_app(
    settings: Settings,
    session_factory: Callable[[str | None], Any] = default_session,
    cli: Cli | None = None,
    token_stores: Mapping[str, TokenStore] = TOKEN_STORES,
    subscriber_client_factory: Callable[
        [], SubscriberClient
    ] = default_subscriber_client,
    storage_session_factory: Callable[[], Any] = default_secrets_session,
    login_session_factory: Callable[[], Any] = requests.Session,
    docs_session_factory: Callable[[], Any] = requests.Session,
    embedders: Mapping[str, EmbedderFactory] = EMBEDDERS,
    oauth_session_factory: Callable[[], Any] = requests.Session,
    refresh_session_factory: Callable[[], Any] = requests.Session,
) -> FastAPI:
    """Local mode logs answers, skips auth and keeps tokens and subjects in memory;
    otherwise Chat API, users' tokens in the store `CHAT_AGENT_TOKEN_STORE` names and,
    with a history bucket, subjects in GCS.

    HTTP mode serves `POST /` with Google Chat auth; Pub/Sub mode pulls the events from
    the subscription and serves only `GET /healthz`. With a public URL and `oauth`
    tokens in the tenant, both also serve the OAuth callback of those MCP servers.
    Indexer mode serves no chat: see `build_indexer`.
    """
    catalog = load_catalog(settings.tenant_file)
    tenant = catalog.single()
    if settings.mode is Mode.INDEXER:
        return build_indexer(settings, tenant, embedders)
    replier: Replier
    credentials: Credentials
    media: Media | None = None
    conversations: Conversations | None = None
    images: Images | None = None
    outbox: Outbox | None = None
    if settings.local:
        replier, credentials = LogReplier(), MemoryCredentials()
        conversations = MemoryConversations()
        outbox = MemoryOutbox()
    else:
        if settings.history_bucket is not None:
            storage = storage_session_factory()
            conversations = GcsConversations(
                storage, settings.history_bucket, tenant.name, settings.chat_timeout
            )
            images = _images(settings, storage, settings.history_bucket, tenant.name)
            # What the bot posts outside an answer reaches the next question.
            outbox = GcsOutbox(
                storage, settings.history_bucket, tenant.name, settings.chat_timeout
            )
        credentials = _token_store(settings, token_stores)(
            settings.token_store_env, tenant.name, settings.chat_timeout
        )
        chat_session = session_factory(settings.chat_service_account)
        replier = ChatApiReplier(chat_session, settings.chat_timeout)
        media = ChatApiMedia(chat_session, settings.chat_timeout)
    credentials = _renewing(
        credentials, tenant, refresh_session_factory, settings.chat_timeout
    )
    oauth = _oauth(settings, tenant, oauth_session_factory, credentials)
    if oauth is not None:
        credentials = OAuthCredentials(credentials, oauth)
    plugins, plugins_lifespan = _plugins(
        settings, tenant, cli or cli_runner(settings.agent_cli)
    )
    # The agent sends messages through the same delivery as the webhook, and so
    # does the notice of a new learning item.
    webhook = Webhook(credentials, replier, outbox=outbox)
    issues = (
        GitLabIssues(
            settings.gitlab_url,
            tenant.issues_project,
            settings.issue_token,
            on_open=LearningNotice(webhook, settings.learning_notify),
        )
        if settings.issue_token and tenant.issues_project is not None
        else None
    )
    # Who asked for an item is told in Chat when it is closed.
    learned = (
        LearnedNotice(issues, webhook, credentials) if issues is not None else None
    )
    # The Gemini CLI runs outside the bot's process: it reaches `learn` over HTTP,
    # in the pod, with a token of the question.
    learning = (
        LearningDoor(issues, f"http://127.0.0.1:{settings.port}{LEARNING_PATH}/mcp")
        if issues is not None
        else None
    )
    # `search_docs` runs in the indexer; this instance only points the hits at its
    # own marketplace copy.
    remote_docs = (
        RemoteDocs(
            settings.docs_url,
            docs_session_factory(),
            plugins.root,
            Path(tenant.docs_path),
        )
        if settings.docs_url is not None and tenant.docs_path is not None
        else None
    )
    docs = (
        DocsDoor(remote_docs, f"http://127.0.0.1:{settings.port}{DOCS_PATH}/mcp")
        if remote_docs is not None
        else None
    )
    chat = ChatDoor(webhook, f"http://127.0.0.1:{settings.port}{CHAT_PATH}/mcp")
    bot = BotService(
        catalog,
        # One limit for every AI: each question is a CLI process, whichever it is.
        # The time limit counts from when the question runs, not while it waits.
        LimitedAgent(
            TimedAgent(
                RoutedAgent(
                    {
                        "claude": SdkAgent(
                            plugins,
                            settings.agent_cli,
                            browser=settings.browser_mcp,
                            issues=issues,
                            docs=remote_docs,
                            chat=webhook,
                        ),
                        "gemini": GeminiAgent(
                            plugins,
                            settings.agent_cli,
                            browser=settings.browser_mcp,
                            learning=learning,
                            installed=(
                                plugins.installed
                                if isinstance(plugins, CliPlugins)
                                else None
                            ),
                            docs=docs,
                            chat=chat,
                        ),
                    }
                ),
                settings.question_timeout,
            ),
            settings.max_concurrent,
        ),
        replier,
        credentials,
        media=media,
        conversations=conversations,
        images=images,
        logins=_logins(login_session_factory(), credentials, settings.chat_timeout),
        plugins=plugins,
        outbox=outbox,
        authorizer=oauth,
    )
    base_url = settings.public_url or f"http://localhost:{settings.port}"
    service = WebhookService(bot, webhook, base_url.rstrip("/") + WEBHOOK_PATH)
    if settings.mode is Mode.PUBSUB:
        if settings.subscription is None:
            raise ConfigError("no Pub/Sub subscription configured")
        subscriber = PubSubSubscriber(
            settings.subscription, subscriber_client_factory()
        )
        door = _pull(subscriber, PubSubDoor(service, replier))
        app = create_health_app(
            _chain(plugins_lifespan, _learned(learned), door),
            oauth,
        )
    else:
        app = create_app(
            service,
            _verifier(settings),
            replier,
            _chain(plugins_lifespan, _learned(learned)),
            webhook,
            oauth,
        )
    if learning is not None:
        app.mount(LEARNING_PATH, learning)
    if docs is not None:
        app.mount(DOCS_PATH, docs)
    app.mount(CHAT_PATH, chat)
    return app


def _renewing(
    credentials: Credentials,
    tenant: Command,
    session_factory: Callable[[], Any],
    timeout: float,
) -> Credentials:
    """`credentials` that also renew the tenant's `refresh` tokens, if it has any."""
    renewed = {
        name: kind.refresh
        for name, kind in tenant.tokens.items()
        if kind.refresh is not None
    }
    if not renewed:
        return credentials
    return RefreshCredentials(credentials, session_factory(), renewed, timeout)


def build_indexer(
    settings: Settings,
    tenant: Command,
    embedders: Mapping[str, EmbedderFactory] = EMBEDDERS,
) -> FastAPI:
    """The indexer: keeps the marketplace fresh, embeds the tenant's `docs_path` with
    the model `CHAT_AGENT_DOCS_EMBEDDER` names (vectors in `CHAT_AGENT_DOCS_MODEL_DIR`)
    and serves only `GET /healthz` and the chat instances' searches
    (`GET /docs/search`)."""
    if settings.docs_model_dir is None:
        raise ConfigError("the indexer needs CHAT_AGENT_DOCS_MODEL_DIR")
    if tenant.docs_path is None:
        raise ConfigError("the indexer needs a docs_path in the tenant config")
    embedder = embedders.get(settings.docs_embedder)
    if embedder is None:
        names = ", ".join(embedders)
        raise ConfigError(
            f"{EMBEDDER_ENV} must be one of {names}, got {settings.docs_embedder!r}"
        )
    index = DocsIndex(
        embedder(settings.docs_env, settings.docs_model_dir),
        settings.docs_model_dir / CACHE,
        Path(tenant.docs_path),
    )
    plugins, plugins_lifespan = _marketplace(settings)
    app = create_health_app(_chain(plugins_lifespan, _indexing(index, plugins)))
    app.include_router(search_api(index))
    return app


def _marketplace(settings: Settings) -> tuple[Plugins, Lifespan | None]:
    """The indexer's copy of the marketplace: only the git checkout, no plugin is
    installed, since no agent runs there."""
    if settings.marketplace_root is not None:
        return FixedPlugins(settings.marketplace_root), None
    source = settings.plugin_source
    if source is None:
        raise ConfigError("no marketplace source configured")
    market = GitMarketplace(source.directory, source.url, source.ref, source.token)

    @asynccontextmanager
    async def lifespan(_: FastAPI) -> AsyncIterator[None]:
        logger.info("marketplace at %s", await market.refresh())
        task = asyncio.create_task(refresh_every(market, source.refresh_minutes * 60))
        yield
        task.cancel()
        with suppress(asyncio.CancelledError):  # intentional: we cancelled it
            await task

    return market, lifespan


def _oauth(
    settings: Settings,
    tenant: Command,
    session_factory: Callable[[], Any],
    credentials: Credentials,
) -> McpOAuth | None:
    """The OAuth login of the tenant's `oauth` tokens; none without them or without a
    public URL, where the person's browser comes back to."""
    servers = {
        name: kind.oauth
        for name, kind in tenant.tokens.items()
        if kind.oauth is not None
    }
    if not servers or settings.public_url is None:
        return None
    return McpOAuth(
        session_factory(),
        credentials,
        servers,
        settings.public_url.rstrip("/") + CALLBACK_PATH,
        settings.chat_timeout,
    )


def _indexing(index: DocsIndex, plugins: Plugins) -> Lifespan:
    """Keep the marketplace docs indexed in the background, once the marketplace is loaded."""

    @asynccontextmanager
    async def lifespan(_: FastAPI) -> AsyncIterator[None]:
        task = asyncio.create_task(
            keep_indexed(index, plugins.root, DOCS_CHECK_SECONDS)
        )
        yield
        task.cancel()
        with suppress(asyncio.CancelledError):  # intentional: we cancelled it
            await task

    return lifespan


def _learned(notice: Checker | None) -> Lifespan | None:
    """Tell who asked about each closed learning item, in the background."""
    if notice is None:
        return None

    @asynccontextmanager
    async def lifespan(_: FastAPI) -> AsyncIterator[None]:
        task = asyncio.create_task(keep_checking(notice, LEARNED_CHECK_SECONDS))
        yield
        task.cancel()
        with suppress(asyncio.CancelledError):  # intentional: we cancelled it
            await task

    return lifespan


def _token_store(settings: Settings, stores: Mapping[str, TokenStore]) -> TokenStore:
    store = stores.get(settings.token_store)
    if store is None:
        names = ", ".join(stores)
        raise ConfigError(
            f"{TOKEN_STORE_ENV} must be one of {names}, got {settings.token_store!r}"
        )
    return store


def _logins(session: Any, credentials: Credentials, timeout: float) -> dict[str, Login]:
    """The AI logins by link + pasted code, keyed by the credential they save."""
    return {
        login.name: login
        for login in (
            ClaudeLogin(session, credentials, timeout),
            GeminiLogin(session, credentials, timeout),
        )
    }


def _images(
    settings: Settings, storage: Any, bucket: str, tenant: str
) -> Images | None:
    """Links signed by `CHAT_AGENT_IMAGE_SIGNER`, else by the Chat app's account."""
    signer = settings.image_signer or settings.chat_service_account
    if signer is None:
        return None
    return GcsImages(storage, bucket, tenant, signer, settings.chat_timeout)


def _verifier(settings: Settings) -> Verifier:
    if settings.local or settings.audience is None:
        return AcceptAnyVerifier()
    return GoogleChatVerifier(settings.audience)


def _pull(subscriber: PubSubSubscriber, door: PubSubDoor) -> Lifespan:
    """Pull while serving; on shutdown stop pulling and let the followups finish."""

    @asynccontextmanager
    async def lifespan(_: FastAPI) -> AsyncIterator[None]:
        subscriber.start(door.deliver)
        yield
        subscriber.stop()
        await door.drain()

    return lifespan


def _chain(*lifespans: Lifespan | None) -> Lifespan | None:
    """One lifespan entering the given ones in order and leaving in reverse."""
    active = [lifespan for lifespan in lifespans if lifespan is not None]
    if not active:
        return None

    @asynccontextmanager
    async def chained(app: FastAPI) -> AsyncIterator[None]:
        async with AsyncExitStack() as stack:
            for lifespan in active:
                await stack.enter_async_context(lifespan(app))
            yield

    return chained


def _plugins(
    settings: Settings, tenant: Command, cli: Cli
) -> tuple[Plugins, Lifespan | None]:
    """A fixed checkout needs nothing at startup; a download loads before serving.

    The tenant says where each marketplace its plugins depend on comes from
    (`dependency_marketplaces`) and which of them are installed whole.
    """
    if settings.marketplace_root is not None:
        return FixedPlugins(settings.marketplace_root), None
    source = settings.plugin_source
    if source is None:
        raise ConfigError("no marketplace source configured")
    plugins = CliPlugins(
        GitMarketplace(source.directory, source.url, source.ref, source.token),
        tenant.dependency_marketplaces,
        cli,
        tenant.whole_marketplaces,
    )

    @asynccontextmanager
    async def lifespan(_: FastAPI) -> AsyncIterator[None]:
        logger.info("marketplace at %s", await plugins.download())
        task = asyncio.create_task(_keep_fresh(plugins, source.refresh_minutes * 60))
        yield
        task.cancel()
        with suppress(asyncio.CancelledError):  # intentional: we cancelled it
            await task

    return plugins, lifespan


async def _keep_fresh(plugins: CliPlugins, seconds: float) -> None:
    """Install the dependency plugins now, then refresh everything every `seconds`."""
    try:
        logger.info("marketplace at %s", await plugins.refresh())
    except PluginError:
        logger.exception("marketplace refresh failed")
    await refresh_every(plugins, seconds)


def run() -> None:  # pragma: no cover  # reason: starts a real server
    """Entry point of the `chat_agent` script."""
    import uvicorn

    logging.basicConfig(level=logging.INFO)
    settings = Settings.from_env(os.environ)
    uvicorn.run(build_app(settings), host="0.0.0.0", port=settings.port)
