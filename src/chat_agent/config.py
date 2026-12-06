"""Settings read from the environment."""

import sys
from collections.abc import Mapping
from dataclasses import dataclass, field
from enum import StrEnum
from pathlib import Path


class ConfigError(Exception):
    """A required setting is missing."""


TOKEN_STORE_ENV = "CHAT_AGENT_TOKEN_STORE"
"""Names the store that keeps the user tokens."""
DEFAULT_TOKEN_STORE = "gcp-secret-manager"


def required_env(env: Mapping[str, str], name: str, store: str) -> str:
    """Value of `name`, which the token store `store` cannot run without."""
    value = env.get(name) or None
    if value is None:
        raise ConfigError(f"{name} is required when {TOKEN_STORE_ENV}={store}")
    return value


EMBEDDER_ENV = "CHAT_AGENT_DOCS_EMBEDDER"
"""Names the indexer's embedding model."""
DOCS_MODEL_ENV = "CHAT_AGENT_DOCS_MODEL"
"""The model of an embedding API, by that API's own name for it."""


def embedder_env(env: Mapping[str, str], name: str, embedder: str) -> str:
    """Value of `name`, which the embedder `embedder` cannot run without."""
    value = env.get(name) or None
    if value is None:
        raise ConfigError(f"{name} is required when {EMBEDDER_ENV}={embedder}")
    return value


class Mode(StrEnum):
    """How Google Chat events reach the bot, or the indexer that serves no chat."""

    HTTP = "http"
    """Chat calls `POST /`; the endpoint must be public."""
    PUBSUB = "pubsub"
    """The bot pulls the events from a Pub/Sub subscription; no public endpoint."""
    INDEXER = "indexer"
    """No chat: keeps the marketplace docs indexed and answers `search_docs` for the
    chat instances, which reach it at `CHAT_AGENT_DOCS_URL`."""


@dataclass(frozen=True)
class PluginSource:
    """The git repository the bot clones the marketplace from, and how often.

    `token` (optional) is a read token for a private repository, on any git host.
    """

    url: str
    ref: str = "main"
    token: str | None = None
    directory: Path = Path("/tmp/marketplace")
    refresh_minutes: float = 5.0


DEFAULT_AGENT_CLI = Path(sys.executable).parent / "chat-agent-session"
"""The `chat-agent-session` script next to the running Python (same user: local runs)."""

DEFAULT_MAX_CONCURRENT = 4
DEFAULT_QUESTION_TIMEOUT = 2 * 60
"""Seconds a question may run before the bot stops it."""
"""Questions answered at once per process; each one is a process of the Claude CLI."""


@dataclass(frozen=True)
class Settings:
    """`marketplace_root` (a fixed checkout) wins over `plugin_source` (download it)."""

    marketplace_root: Path | None
    plugin_source: PluginSource | None
    tenant_file: Path
    audience: str | None
    local: bool
    port: int
    chat_timeout: float
    chat_service_account: str | None = None
    token_store: str = DEFAULT_TOKEN_STORE
    token_store_env: Mapping[str, str] = field(
        default_factory=dict, compare=False, repr=False
    )
    """The environment the token store reads its own settings from; never printed,
    since it holds every secret of the environment."""
    mode: Mode = Mode.HTTP
    subscription: str | None = None
    max_concurrent: int = DEFAULT_MAX_CONCURRENT
    question_timeout: float = DEFAULT_QUESTION_TIMEOUT
    agent_cli: Path = DEFAULT_AGENT_CLI
    public_url: str | None = None
    browser_mcp: Path | None = None
    history_bucket: str | None = None
    image_signer: str | None = None
    issue_token: str | None = None
    learning_notify: tuple[str, ...] = ()
    gitlab_url: str = "https://gitlab.com"
    docs_model_dir: Path | None = None
    docs_url: str | None = None
    docs_embedder: str = "onnx"
    docs_env: Mapping[str, str] = field(default_factory=dict, compare=False, repr=False)
    """The environment the indexer's embedder reads its own settings from; never
    printed, since it may hold an API key."""

    @classmethod
    def from_env(cls, env: Mapping[str, str]) -> "Settings":
        """Build from `CHAT_AGENT_*` and `PORT`.

        `CHAT_AGENT_MARKETPLACE_URL` is the git repository of the marketplace, cloned at
        `CHAT_AGENT_MARKETPLACE_REF` (default main) with the optional read token
        `CHAT_AGENT_PLUGIN_TOKEN` into `CHAT_AGENT_PLUGIN_DIR` every
        `CHAT_AGENT_PLUGIN_REFRESH_MINUTES`; `CHAT_AGENT_MARKETPLACE_ROOT` (a fixed
        checkout) replaces it. `CHAT_AGENT_MAX_CONCURRENT` caps the questions answered at once (default
        `DEFAULT_MAX_CONCURRENT`); the others wait. `CHAT_AGENT_QUESTION_TIMEOUT` is how
        many seconds one question may run (default 2 min). `CHAT_AGENT_AGENT_CLI` is
        what runs as the Claude CLI (the image points it to the wrapper that switches
        to the `agent` user). `CHAT_AGENT_PUBLIC_URL` (default: the audience, the URL
        Chat calls) is the bot's public base URL, used in the webhook links it gives
        out. `CHAT_AGENT_BROWSER_MCP` is the command that starts the headless
        browser's MCP server (unset: no browser). `CHAT_AGENT_HISTORY_BUCKET` is the GCS
        bucket of each user's subjects; without it (and outside local mode) no question
        remembers the previous one. `CHAT_AGENT_IMAGE_SIGNER` is the service account
        that signs the links of the answer's images and files, kept in that bucket
        (unset: the Chat app's account). `CHAT_AGENT_ISSUE_TOKEN` is the bot's GitLab
        token that opens the issues of what it learns (unset: the agent cannot learn).
        `CHAT_AGENT_LEARNING_NOTIFY` is the comma-separated emails told in Chat about
        each new item of that queue (unset: no one).
        `CHAT_AGENT_DOCS_URL` is the indexer's base URL, where the chat instances send
        `search_docs` (unset: no `search_docs`). `CHAT_AGENT_MODE=indexer` runs the
        indexer instead of a chat instance: it requires `CHAT_AGENT_DOCS_MODEL_DIR`,
        where the vectors (and a local model) are kept, and embeds with the model
        `CHAT_AGENT_DOCS_EMBEDDER` names (default `onnx`), which reads its own settings
        from the same environment. The audience is only optional
        in local mode, in Pub/Sub mode or in indexer mode; Pub/Sub mode requires the
        subscription.
        `CHAT_AGENT_TOKEN_STORE` (default `gcp-secret-manager`) names where the user
        tokens are kept; that store reads its own settings from the same environment."""
        root = env.get("CHAT_AGENT_MARKETPLACE_ROOT") or None
        url = env.get("CHAT_AGENT_MARKETPLACE_URL") or None
        if root is None and url is None:
            raise ConfigError(
                "CHAT_AGENT_MARKETPLACE_URL (or CHAT_AGENT_MARKETPLACE_ROOT) is required"
            )
        local = env.get("CHAT_AGENT_LOCAL") == "1"
        mode = _mode(env)
        audience = env.get("CHAT_AGENT_AUDIENCE") or None
        if audience is None and not local and mode is Mode.HTTP:
            raise ConfigError(
                "CHAT_AGENT_AUDIENCE is required unless CHAT_AGENT_LOCAL=1"
                f" or CHAT_AGENT_MODE={Mode.PUBSUB}"
            )
        docs_model_dir = _optional_path(env.get("CHAT_AGENT_DOCS_MODEL_DIR"))
        if docs_model_dir is None and mode is Mode.INDEXER:
            raise ConfigError(
                f"CHAT_AGENT_DOCS_MODEL_DIR is required when CHAT_AGENT_MODE={Mode.INDEXER}"
            )
        subscription = env.get("CHAT_AGENT_SUBSCRIPTION") or None
        if subscription is None and mode is Mode.PUBSUB:
            raise ConfigError(
                f"CHAT_AGENT_SUBSCRIPTION is required when CHAT_AGENT_MODE={Mode.PUBSUB}"
            )
        return cls(
            marketplace_root=Path(root) if root else None,
            plugin_source=_plugin_source(env, url) if url else None,
            tenant_file=Path(env.get("CHAT_AGENT_TENANT_FILE", "tenant.json")),
            audience=audience,
            local=local,
            port=int(env.get("PORT", "8080")),
            chat_timeout=float(env.get("CHAT_AGENT_CHAT_TIMEOUT", "10")),
            chat_service_account=env.get("CHAT_AGENT_CHAT_SERVICE_ACCOUNT") or None,
            token_store=env.get(TOKEN_STORE_ENV) or DEFAULT_TOKEN_STORE,
            token_store_env=dict(env),
            mode=mode,
            subscription=subscription,
            max_concurrent=_max_concurrent(env),
            question_timeout=_question_timeout(env),
            agent_cli=Path(env.get("CHAT_AGENT_AGENT_CLI", str(DEFAULT_AGENT_CLI))),
            public_url=env.get("CHAT_AGENT_PUBLIC_URL") or audience,
            browser_mcp=_optional_path(env.get("CHAT_AGENT_BROWSER_MCP")),
            history_bucket=env.get("CHAT_AGENT_HISTORY_BUCKET") or None,
            image_signer=env.get("CHAT_AGENT_IMAGE_SIGNER") or None,
            issue_token=env.get("CHAT_AGENT_ISSUE_TOKEN") or None,
            learning_notify=_emails(env.get("CHAT_AGENT_LEARNING_NOTIFY", "")),
            gitlab_url=env.get("CHAT_AGENT_GITLAB_URL", "https://gitlab.com"),
            docs_model_dir=docs_model_dir,
            docs_embedder=env.get(EMBEDDER_ENV) or "onnx",
            docs_env=dict(env),
            docs_url=env.get("CHAT_AGENT_DOCS_URL") or None,
        )


def _emails(value: str) -> tuple[str, ...]:
    return tuple(each.strip().lower() for each in value.split(",") if each.strip())


def _optional_path(value: str | None) -> Path | None:
    return Path(value) if value else None


def _max_concurrent(env: Mapping[str, str]) -> int:
    value = env.get("CHAT_AGENT_MAX_CONCURRENT", str(DEFAULT_MAX_CONCURRENT))
    try:
        limit = int(value)
    except ValueError:
        limit = 0
    if limit < 1:
        raise ConfigError(
            f"CHAT_AGENT_MAX_CONCURRENT must be a positive integer, got {value!r}"
        )
    return limit


def _question_timeout(env: Mapping[str, str]) -> float:
    value = env.get("CHAT_AGENT_QUESTION_TIMEOUT", str(DEFAULT_QUESTION_TIMEOUT))
    try:
        seconds = float(value)
    except ValueError:
        seconds = 0
    if seconds <= 0:
        raise ConfigError(
            f"CHAT_AGENT_QUESTION_TIMEOUT must be a positive number, got {value!r}"
        )
    return seconds


def _mode(env: Mapping[str, str]) -> Mode:
    value = env.get("CHAT_AGENT_MODE", Mode.HTTP)
    try:
        return Mode(value)
    except ValueError as error:
        choices = ", ".join(Mode)
        raise ConfigError(
            f"CHAT_AGENT_MODE must be one of {choices}, got {value!r}"
        ) from error


def _plugin_source(env: Mapping[str, str], url: str) -> PluginSource:
    default = PluginSource(url=url)
    return PluginSource(
        url=url,
        ref=env.get("CHAT_AGENT_MARKETPLACE_REF", default.ref),
        token=env.get("CHAT_AGENT_PLUGIN_TOKEN") or None,
        directory=Path(env.get("CHAT_AGENT_PLUGIN_DIR", str(default.directory))),
        refresh_minutes=float(
            env.get("CHAT_AGENT_PLUGIN_REFRESH_MINUTES", str(default.refresh_minutes))
        ),
    )
