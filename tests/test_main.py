import asyncio
import json
import time
from collections.abc import Mapping
from dataclasses import replace
from pathlib import Path
from typing import Any

import pytest
import requests
from fastapi import FastAPI
from fastapi.testclient import TestClient

from chat_agent.adapters.cli_plugins import CliPlugins
from chat_agent.adapters.embedders import ONNX, EmbedderFactory, open_onnx
from chat_agent.adapters.git_marketplace import GitMarketplace
from chat_agent.adapters.local import MemoryCredentials
from chat_agent.adapters.token_stores import TokenStore
from chat_agent.config import ConfigError, Mode, PluginSource, Settings
from chat_agent.domain.ports import Credentials
from chat_agent.main import _keep_fresh, _learned, build_app
from tests.conftest import plain_event, slash_event
from tests.test_cli_plugins import FakeCli
from tests.test_git_marketplace import Remote, marketplace_files
from tests.test_pubsub_subscriber import FakeClient


def settings(
    tmp_path: Path,
    local: bool,
    source: PluginSource | None = None,
    **tenant_fields: object,
) -> Settings:
    tenant = tmp_path / "tenant.json"
    fields = {
        "models": {"claude": "m", "gemini": "f"},
        "tools": ["Read"],
        "max_turns": 1,
        "system_prompt": "s",
        "credentials": ["claude"],
        **tenant_fields,
    }
    tenant.write_text(json.dumps({"docs": fields}), encoding="utf-8")
    return Settings(
        marketplace_root=None if source else tmp_path,
        plugin_source=source,
        tenant_file=tenant,
        audience=None if local else "https://bot.example.com/",
        local=local,
        port=8080,
        chat_timeout=1.0,
        chat_service_account="bot@app.iam.gserviceaccount.com",
        token_store_env={"CHAT_AGENT_TOKEN_PROJECT": "projeto-tokens"},
    )


def no_store(env: Mapping[str, str], tenant: str, timeout: float) -> Credentials:
    return MemoryCredentials()


NO_STORES = {"gcp-secret-manager": no_store}


def test_local_app_answers_free_text_without_google_token(tmp_path: Path) -> None:
    app = build_app(settings(tmp_path, local=True), session_factory=lambda _: None)
    response = TestClient(app).post("/", json=plain_event("what is billing?"))
    assert response.json()["text"].startswith("Hi! I answer with your own account")


def test_production_app_requires_google_token(tmp_path: Path) -> None:
    sessions: list[str | None] = []
    opened: list[tuple[str, Mapping[str, str], str, float]] = []

    def opener(name: str) -> TokenStore:
        def open_store(
            env: Mapping[str, str], tenant: str, timeout: float
        ) -> Credentials:
            opened.append((name, env, tenant, timeout))
            return MemoryCredentials()

        return open_store

    app = build_app(
        settings(tmp_path, local=False),
        session_factory=sessions.append,
        token_stores={"gcp-secret-manager": opener("gcp"), "vault": opener("vault")},
    )
    assert sessions == ["bot@app.iam.gserviceaccount.com"]
    assert opened == [
        ("gcp", {"CHAT_AGENT_TOKEN_PROJECT": "projeto-tokens"}, "docs", 1.0)
    ]
    assert TestClient(app).post("/", json=slash_event()).status_code == 401


def test_downloaded_plugin_loads_before_serving_and_dependencies_after(
    tmp_path: Path,
) -> None:
    remote = Remote(tmp_path)
    commit = remote.push_files(marketplace_files("v1"))
    source = PluginSource(
        url=remote.url,
        ref="feature/x",
        token=None,
        directory=tmp_path / "plugin",
        refresh_minutes=60,
    )
    cli = FakeCli()
    tenant = settings(
        tmp_path,
        local=True,
        source=source,
        dependency_marketplaces={
            "claude-plugins-official": "anthropics/claude-plugins-official"
        },
    )
    app = build_app(tenant, cli=cli)
    assert not (tmp_path / "plugin").exists()
    with TestClient(app) as client:
        assert (tmp_path / "plugin" / commit / "plugins/docs/SKILL.md").exists()
        assert client.get("/healthz").status_code == 200
        deadline = time.monotonic() + 5
        while not installed(cli) and time.monotonic() < deadline:
            time.sleep(0.01)
        assert installed(cli) == ["superpowers@claude-plugins-official"]


def installed(cli: FakeCli) -> list[str]:
    return [args[2] for args in cli.calls if args[1] == "install"]


async def test_a_failed_first_refresh_is_logged_and_the_loop_goes_on(
    tmp_path: Path, caplog: pytest.LogCaptureFixture
) -> None:
    plugins = CliPlugins(
        GitMarketplace(tmp_path, (tmp_path / "missing").as_uri(), "main"),
        {},
        FakeCli(),
    )
    task = asyncio.create_task(_keep_fresh(plugins, 3600))
    deadline = time.monotonic() + 5
    while "marketplace refresh failed" not in caplog.text:
        assert time.monotonic() < deadline
        await asyncio.sleep(0.01)
    assert not task.done()
    task.cancel()
    with pytest.raises(asyncio.CancelledError):
        await task


def test_no_plugin_source_is_a_config_error(tmp_path: Path) -> None:
    broken = Settings(
        marketplace_root=None,
        plugin_source=None,
        tenant_file=settings(tmp_path, local=True).tenant_file,
        audience=None,
        local=True,
        port=8080,
        chat_timeout=1.0,
    )
    with pytest.raises(ConfigError, match="no marketplace source"):
        build_app(broken)


def test_the_configured_token_store_keeps_the_tokens(tmp_path: Path) -> None:
    opened: list[str] = []

    def vault(env: Mapping[str, str], tenant: str, timeout: float) -> Credentials:
        opened.append("vault")
        return MemoryCredentials()

    build_app(
        replace(settings(tmp_path, local=False), token_store="vault"),
        session_factory=lambda _: None,
        token_stores={**NO_STORES, "vault": vault},
    )
    assert opened == ["vault"]


def test_an_unknown_token_store_is_a_config_error(tmp_path: Path) -> None:
    broken = replace(settings(tmp_path, local=False), token_store="floppy")
    with pytest.raises(
        ConfigError,
        match="CHAT_AGENT_TOKEN_STORE must be one of gcp-secret-manager, got 'floppy'",
    ):
        build_app(broken, session_factory=lambda _: None, token_stores=NO_STORES)


def test_pubsub_mode_pulls_events_and_has_no_http_door(tmp_path: Path) -> None:
    client = FakeClient()
    pubsub = replace(
        settings(tmp_path, local=False),
        mode=Mode.PUBSUB,
        audience=None,
        subscription="projects/p/subscriptions/s",
    )
    app = build_app(
        pubsub,
        session_factory=lambda _: None,
        token_stores=NO_STORES,
        subscriber_client_factory=lambda: client,
    )
    with TestClient(app) as http:
        assert client.subscriptions == ["projects/p/subscriptions/s"]
        assert http.get("/healthz").status_code == 200
        assert http.post("/", json=plain_event()).status_code == 404
    assert client.future.cancelled


def test_pubsub_mode_also_loads_the_downloaded_plugin(tmp_path: Path) -> None:
    remote = Remote(tmp_path)
    commit = remote.push_files(marketplace_files("v1"))
    source = PluginSource(
        url=remote.url,
        ref="feature/x",
        token=None,
        directory=tmp_path / "plugin",
        refresh_minutes=60,
    )
    client = FakeClient()
    pubsub = replace(
        settings(tmp_path, local=True, source=source),
        mode=Mode.PUBSUB,
        subscription="projects/p/subscriptions/s",
    )
    app = build_app(
        pubsub,
        cli=FakeCli(),
        subscriber_client_factory=lambda: client,
    )
    with TestClient(app):
        assert (tmp_path / "plugin" / commit / "plugins/docs/SKILL.md").exists()
        assert client.subscriptions == ["projects/p/subscriptions/s"]


def test_pubsub_mode_without_subscription_is_a_config_error(tmp_path: Path) -> None:
    broken = replace(settings(tmp_path, local=True), mode=Mode.PUBSUB)
    with pytest.raises(ConfigError, match="no Pub/Sub subscription"):
        build_app(broken)


def test_history_bucket_turns_the_gcs_history_on(tmp_path: Path) -> None:
    storage: list[str] = []
    build_app(
        settings(tmp_path, local=False),
        session_factory=lambda _: None,
        token_stores=NO_STORES,
        storage_session_factory=lambda: storage.append("pod"),
    )
    assert storage == []
    build_app(
        replace(settings(tmp_path, local=False), history_bucket="history"),
        session_factory=lambda _: None,
        token_stores=NO_STORES,
        storage_session_factory=lambda: storage.append("pod"),
    )
    assert storage == ["pod"]


def test_bucket_and_signer_turn_the_images_on_with_the_same_storage_session(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    built: list[tuple[object, str, str, str]] = []

    class Spy:
        def __init__(
            self, session: object, bucket: str, tenant: str, signer: str, timeout: float
        ) -> None:
            built.append((session, bucket, tenant, signer))

    monkeypatch.setattr("chat_agent.main.GcsImages", Spy)
    base = replace(settings(tmp_path, local=False), history_bucket="history")
    for given in (
        replace(base, chat_service_account=None),
        base,
        replace(base, image_signer="pod@x.iam"),
    ):
        build_app(
            given,
            session_factory=lambda _: None,
            token_stores=NO_STORES,
            storage_session_factory=lambda: "pod",
        )
    assert built == [
        ("pod", "history", "docs", "bot@app.iam.gserviceaccount.com"),
        ("pod", "history", "docs", "pod@x.iam"),
    ]


def test_issue_token_opens_the_learn_door_in_both_modes(tmp_path: Path) -> None:
    local = replace(
        settings(tmp_path, local=True, issues_project="acme/ai/marketplace"),
        issue_token="glpat-bot",
    )
    app = build_app(local, session_factory=lambda _: None)
    assert TestClient(app).post("/learn/mcp").status_code == 401
    pubsub = replace(local, mode=Mode.PUBSUB, subscription="projects/p/subscriptions/s")
    app = build_app(
        pubsub, session_factory=lambda _: None, subscriber_client_factory=FakeClient
    )
    with TestClient(app) as http:
        assert http.post("/learn/mcp").status_code == 401


def test_without_an_issues_project_there_is_no_learn_door(tmp_path: Path) -> None:
    local = replace(settings(tmp_path, local=True), issue_token="glpat-bot")
    app = build_app(local, session_factory=lambda _: None)
    assert TestClient(app).post("/learn/mcp").status_code != 401


def test_without_issue_token_there_is_no_learn_door(tmp_path: Path) -> None:
    app = build_app(settings(tmp_path, local=True), session_factory=lambda _: None)
    assert TestClient(app).post("/learn/mcp").status_code != 401


class NoNetwork:
    def __init__(self) -> None:
        self.urls: list[str] = []

    def get(self, url: str, **_: Any) -> Any:
        self.urls.append(url)
        raise requests.ConnectionError("no network")


def test_the_docs_url_opens_the_docs_door_without_indexing_here(
    tmp_path: Path,
) -> None:
    network = NoNetwork()
    local = replace(
        settings(tmp_path, local=True, docs_path="docs"),
        docs_url="http://indexer:8080",
        docs_model_dir=tmp_path / "docs-model",
    )
    app = build_app(
        local, session_factory=lambda _: None, docs_session_factory=lambda: network
    )
    with TestClient(app) as http:
        assert http.post("/docs/mcp").status_code == 401
    pubsub = replace(local, mode=Mode.PUBSUB, subscription="projects/p/subscriptions/s")
    app = build_app(
        pubsub,
        session_factory=lambda _: None,
        subscriber_client_factory=FakeClient,
        docs_session_factory=lambda: network,
    )
    with TestClient(app) as http:
        assert http.post("/docs/mcp").status_code == 401
    # Chat mode never downloads the model nor keeps vectors.
    assert network.urls == []
    assert not (tmp_path / "docs-model").exists()


def test_without_a_docs_path_there_is_no_docs_door(tmp_path: Path) -> None:
    local = replace(settings(tmp_path, local=True), docs_url="http://indexer:8080")
    app = build_app(local, session_factory=lambda _: None)
    assert TestClient(app).post("/docs/mcp").status_code != 401


def test_without_a_docs_url_there_is_no_docs_door(tmp_path: Path) -> None:
    local = replace(
        settings(tmp_path, local=True, docs_path="docs"),
        docs_model_dir=tmp_path / "docs-model",
    )
    app = build_app(local, session_factory=lambda _: None)
    assert TestClient(app).post("/docs/mcp").status_code != 401


def offline(network: NoNetwork) -> dict[str, EmbedderFactory]:
    """The local model, downloaded through `network`."""
    return {ONNX: lambda env, folder: open_onnx(env, folder, network)}


def indexer(tmp_path: Path, **tenant_fields: Any) -> Settings:
    return replace(
        settings(tmp_path, local=False, **tenant_fields),
        mode=Mode.INDEXER,
        docs_model_dir=tmp_path / "docs-model",
    )


def test_the_indexer_serves_only_health_and_the_searches(tmp_path: Path) -> None:
    network = NoNetwork()
    (tmp_path / "docs").mkdir()
    (tmp_path / "docs" / "billing.md").write_text("# Billing\nprice\n")
    app = build_app(indexer(tmp_path, docs_path="docs"), embedders=offline(network))
    with TestClient(app) as http:
        assert http.get("/healthz").json() == {"status": "ok"}
        deadline = time.monotonic() + 5
        while not network.urls and time.monotonic() < deadline:
            time.sleep(0.01)
        # The model could not be downloaded: no index yet.
        response = http.get("/docs/search", params={"question": "x"})
        assert response.status_code == 503
        assert http.post("/", json=plain_event("hi")).status_code in (404, 405)
        assert http.post("/docs/mcp").status_code == 404
    assert network.urls


def test_the_indexer_keeps_its_own_marketplace_copy(tmp_path: Path) -> None:
    remote = Remote(tmp_path)
    commit = remote.push_files(marketplace_files("v1"))
    source = PluginSource(
        url=remote.url,
        ref="feature/x",
        directory=tmp_path / "plugin",
        refresh_minutes=60,
    )
    cli = FakeCli()
    app = build_app(
        replace(
            indexer(tmp_path, docs_path="docs"),
            marketplace_root=None,
            plugin_source=source,
        ),
        cli=cli,
        embedders=offline(NoNetwork()),
    )
    with TestClient(app) as http:
        assert (tmp_path / "plugin" / commit / "plugins/docs/SKILL.md").exists()
        assert http.get("/healthz").status_code == 200
    # No agent runs in the indexer: no plugin is installed.
    assert installed(cli) == []


@pytest.mark.parametrize(
    ("changes", "tenant_fields", "message"),
    [
        ({"docs_model_dir": None}, {"docs_path": "docs"}, "CHAT_AGENT_DOCS_MODEL_DIR"),
        ({}, {}, "docs_path"),
        (
            {"marketplace_root": None, "plugin_source": None},
            {"docs_path": "docs"},
            "marketplace",
        ),
    ],
)
def test_the_indexer_needs_a_model_dir_docs_and_a_marketplace(
    tmp_path: Path,
    changes: dict[str, Any],
    tenant_fields: dict[str, object],
    message: str,
) -> None:
    with pytest.raises(ConfigError, match=message):
        build_app(replace(indexer(tmp_path, **tenant_fields), **changes))


def test_the_indexer_refuses_an_embedder_it_does_not_know(tmp_path: Path) -> None:
    unknown = replace(indexer(tmp_path, docs_path="docs"), docs_embedder="magic")
    with pytest.raises(ConfigError, match="onnx, voyage, vertex, got 'magic'"):
        build_app(unknown)


def test_webhook_token_from_chat_sends_through_the_http_door(tmp_path: Path) -> None:
    public = replace(
        settings(tmp_path, local=True), public_url="https://bot.example.com/"
    )
    app = build_app(public, session_factory=lambda _: None)
    http = TestClient(app)
    event = slash_event("/webhook", " ci", space_type="DIRECT_MESSAGE")
    reply = http.post("/", json=event).json()["text"]
    assert "POST https://bot.example.com/webhook" in reply
    token = reply.split("\n")[1]
    sent = http.post(
        "/webhook",
        json={"to": "spaces/GGG", "text": "hi"},
        headers={"Authorization": f"Bearer {token}"},
    )
    assert sent.json() == {"message": "spaces/GGG/messages/local"}


def test_webhook_url_without_public_url_is_the_local_port(tmp_path: Path) -> None:
    app = build_app(settings(tmp_path, local=True), session_factory=lambda _: None)
    event = slash_event("/webhook", " ci", space_type="DIRECT_MESSAGE")
    reply = TestClient(app).post("/", json=event).json()["text"]
    assert "POST http://localhost:8080/webhook" in reply


def test_the_chat_door_is_always_open_in_both_modes(tmp_path: Path) -> None:
    local = settings(tmp_path, local=True)
    app = build_app(local, session_factory=lambda _: None)
    assert TestClient(app).post("/chat/mcp").status_code == 401
    pubsub = replace(local, mode=Mode.PUBSUB, subscription="projects/p/subscriptions/s")
    app = build_app(
        pubsub, session_factory=lambda _: None, subscriber_client_factory=FakeClient
    )
    with TestClient(app) as http:
        assert http.post("/chat/mcp").status_code == 401


async def test_learned_checks_in_the_background_while_serving() -> None:
    checked = asyncio.Event()

    class Notice:
        async def check(self) -> None:
            checked.set()

    lifespan = _learned(Notice())
    assert lifespan is not None
    async with lifespan(FastAPI()):
        await checked.wait()
    assert _learned(None) is None


def test_bucket_turns_the_outbox_on_with_the_same_storage_session(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    built: list[tuple[object, str, str]] = []

    class Spy:
        def __init__(
            self, session: object, bucket: str, tenant: str, timeout: float
        ) -> None:
            built.append((session, bucket, tenant))

    monkeypatch.setattr("chat_agent.main.GcsOutbox", Spy)
    base = settings(tmp_path, local=False)
    for given in (base, replace(base, history_bucket="history")):
        build_app(
            given,
            session_factory=lambda _: None,
            token_stores=NO_STORES,
            storage_session_factory=lambda: "pod",
        )
    assert built == [("pod", "history", "docs")]


OAUTH_TOKENS = {
    "metrics": {
        "oauth": {
            "mcp_url": "https://mcp.example.com/mcp",
            "authorize": "https://mcp.example.com/authorize",
            "token": "https://mcp.example.com/token",
            "register": "https://mcp.example.com/register",
        }
    }
}


def test_an_oauth_token_and_a_public_url_open_the_callback_in_both_modes(
    tmp_path: Path,
) -> None:
    local = replace(
        settings(tmp_path, local=True, tokens=OAUTH_TOKENS),
        public_url="https://bot.example.com/",
    )
    app = build_app(local, session_factory=lambda _: None)
    assert TestClient(app).get("/oauth/callback").status_code == 400
    pubsub = replace(local, mode=Mode.PUBSUB, subscription="projects/p/subscriptions/s")
    app = build_app(
        pubsub, session_factory=lambda _: None, subscriber_client_factory=FakeClient
    )
    with TestClient(app) as http:
        assert http.get("/oauth/callback").status_code == 400


def test_without_a_public_url_there_is_no_oauth_callback(tmp_path: Path) -> None:
    local = settings(tmp_path, local=True, tokens=OAUTH_TOKENS)
    app = build_app(local, session_factory=lambda _: None)
    assert TestClient(app).get("/oauth/callback").status_code == 404


def test_a_refresh_token_renews_through_its_own_session(tmp_path: Path) -> None:
    sessions: list[str] = []
    tokens = {
        "portal": {
            "env": "PORTAL_TOKEN",
            "refresh": {
                "url": "https://portal.example.com/refresh",
                "body": {"refreshToken": "{refresh_token}"},
            },
        }
    }
    local = settings(tmp_path, local=True, tokens=tokens)
    build_app(
        local,
        session_factory=lambda _: None,
        refresh_session_factory=lambda: sessions.append("refresh"),
    )
    assert sessions == ["refresh"]
