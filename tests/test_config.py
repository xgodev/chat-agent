import sys
from pathlib import Path

import pytest

from chat_agent.config import ConfigError, Mode, PluginSource, Settings


def test_production_settings_from_env() -> None:
    settings = Settings.from_env(
        {
            "CHAT_AGENT_MARKETPLACE_URL": "https://git.example.com/acme/marketplace.git",
            "CHAT_AGENT_MARKETPLACE_REF": "develop",
            "CHAT_AGENT_PLUGIN_TOKEN": "read-token",
            "CHAT_AGENT_GITLAB_URL": "https://gitlab.example.com",
            "CHAT_AGENT_PLUGIN_DIR": "/data/plugin",
            "CHAT_AGENT_PLUGIN_REFRESH_MINUTES": "2",
            "CHAT_AGENT_AUDIENCE": "https://bot.example.com/",
            "CHAT_AGENT_TENANT_FILE": "/etc/tenant.json",
            "CHAT_AGENT_CHAT_TIMEOUT": "3",
            "CHAT_AGENT_CHAT_SERVICE_ACCOUNT": "bot@app.iam.gserviceaccount.com",
            "CHAT_AGENT_TOKEN_PROJECT": "token-project",
            "CHAT_AGENT_ISSUE_TOKEN": "glpat-issues",
            "CHAT_AGENT_LEARNING_NOTIFY": " a@acme.example, ,B@acme.example ",
            "CHAT_AGENT_DOCS_MODEL_DIR": "/data/docs-model",
            "CHAT_AGENT_DOCS_THREADS": "2",
            "CHAT_AGENT_DOCS_URL": "http://chat-agent-indexer:8080",
            "PORT": "9000",
        }
    )
    assert settings == Settings(
        marketplace_root=None,
        plugin_source=PluginSource(
            url="https://git.example.com/acme/marketplace.git",
            ref="develop",
            token="read-token",
            directory=Path("/data/plugin"),
            refresh_minutes=2.0,
        ),
        tenant_file=Path("/etc/tenant.json"),
        audience="https://bot.example.com/",
        local=False,
        port=9000,
        chat_timeout=3.0,
        chat_service_account="bot@app.iam.gserviceaccount.com",
        public_url="https://bot.example.com/",
        issue_token="glpat-issues",
        learning_notify=("a@acme.example", "b@acme.example"),
        gitlab_url="https://gitlab.example.com",
        docs_model_dir=Path("/data/docs-model"),
        docs_threads=2,
        docs_url="http://chat-agent-indexer:8080",
    )


def test_public_url_wins_over_the_audience() -> None:
    settings = Settings.from_env(
        {
            "CHAT_AGENT_MARKETPLACE_ROOT": "/mp",
            "CHAT_AGENT_LOCAL": "1",
            "CHAT_AGENT_AUDIENCE": "https://chat.example.com/",
            "CHAT_AGENT_PUBLIC_URL": "https://bot.example.com",
        }
    )
    assert settings.public_url == "https://bot.example.com"


def test_plugin_source_defaults() -> None:
    settings = Settings.from_env(
        {
            "CHAT_AGENT_MARKETPLACE_URL": "https://git.example.com/m.git",
            "CHAT_AGENT_LOCAL": "1",
        }
    )
    assert settings.plugin_source == PluginSource(
        url="https://git.example.com/m.git",
        ref="main",
        token=None,
        directory=Path("/tmp/marketplace"),
        refresh_minutes=5.0,
    )


def test_defaults_and_local_mode() -> None:
    settings = Settings.from_env(
        {"CHAT_AGENT_MARKETPLACE_ROOT": "/mp", "CHAT_AGENT_LOCAL": "1"}
    )
    assert settings.marketplace_root == Path("/mp")
    assert settings.plugin_source is None
    assert settings.local is True
    assert settings.audience is None
    assert settings.tenant_file == Path("tenant.json")
    assert settings.port == 8080
    assert settings.chat_timeout == 10.0
    assert settings.chat_service_account is None
    assert settings.token_store == "gcp-secret-manager"
    assert settings.mode is Mode.HTTP
    assert settings.subscription is None


def test_marketplace_url_or_root_is_required() -> None:
    with pytest.raises(ConfigError, match="CHAT_AGENT_MARKETPLACE_URL"):
        Settings.from_env({"CHAT_AGENT_PLUGIN_TOKEN": "t", "CHAT_AGENT_LOCAL": "1"})


def test_audience_is_required_outside_local_mode() -> None:
    with pytest.raises(ConfigError, match="CHAT_AGENT_AUDIENCE"):
        Settings.from_env({"CHAT_AGENT_MARKETPLACE_ROOT": "/mp"})


def test_the_token_store_is_chosen_and_reads_its_own_settings() -> None:
    env = {
        "CHAT_AGENT_MARKETPLACE_ROOT": "/mp",
        "CHAT_AGENT_AUDIENCE": "https://bot.example.com/",
        "CHAT_AGENT_TOKEN_STORE": "vault",
        "CHAT_AGENT_VAULT_ADDR": "https://vault.example.com",
    }
    settings = Settings.from_env(env)
    assert settings.token_store == "vault"
    assert settings.token_store_env == env
    assert "VAULT_ADDR" not in repr(settings)


def test_pubsub_mode_reads_the_subscription_and_needs_no_audience() -> None:
    settings = Settings.from_env(
        {
            "CHAT_AGENT_MARKETPLACE_ROOT": "/mp",
            "CHAT_AGENT_TOKEN_PROJECT": "token-project",
            "CHAT_AGENT_MODE": "pubsub",
            "CHAT_AGENT_SUBSCRIPTION": "projects/p/subscriptions/claude-bot",
        }
    )
    assert settings.mode is Mode.PUBSUB
    assert settings.subscription == "projects/p/subscriptions/claude-bot"
    assert settings.audience is None


def test_pubsub_mode_requires_the_subscription() -> None:
    with pytest.raises(ConfigError, match="CHAT_AGENT_SUBSCRIPTION"):
        Settings.from_env(
            {
                "CHAT_AGENT_MARKETPLACE_ROOT": "/mp",
                "CHAT_AGENT_LOCAL": "1",
                "CHAT_AGENT_MODE": "pubsub",
            }
        )


def test_unknown_mode_is_a_config_error() -> None:
    with pytest.raises(ConfigError, match="CHAT_AGENT_MODE"):
        Settings.from_env(
            {
                "CHAT_AGENT_MARKETPLACE_ROOT": "/mp",
                "CHAT_AGENT_LOCAL": "1",
                "CHAT_AGENT_MODE": "grpc",
            }
        )


def test_max_concurrent_defaults_and_reads_env() -> None:
    base = {"CHAT_AGENT_MARKETPLACE_ROOT": "/mp", "CHAT_AGENT_LOCAL": "1"}
    assert Settings.from_env(base).max_concurrent == 4
    custom = Settings.from_env({**base, "CHAT_AGENT_MAX_CONCURRENT": "10"})
    assert custom.max_concurrent == 10


def test_question_timeout_defaults_to_two_minutes_and_reads_env() -> None:
    base = {"CHAT_AGENT_MARKETPLACE_ROOT": "/mp", "CHAT_AGENT_LOCAL": "1"}
    assert Settings.from_env(base).question_timeout == 120
    custom = Settings.from_env({**base, "CHAT_AGENT_QUESTION_TIMEOUT": "600"})
    assert custom.question_timeout == 600


@pytest.mark.parametrize("value", ["0", "-5", "many"])
def test_question_timeout_must_be_positive(value: str) -> None:
    with pytest.raises(ConfigError, match="CHAT_AGENT_QUESTION_TIMEOUT"):
        Settings.from_env(
            {
                "CHAT_AGENT_MARKETPLACE_ROOT": "/mp",
                "CHAT_AGENT_LOCAL": "1",
                "CHAT_AGENT_QUESTION_TIMEOUT": value,
            }
        )


def test_agent_cli_defaults_to_the_script_next_to_python_and_reads_env() -> None:
    base = {"CHAT_AGENT_MARKETPLACE_ROOT": "/mp", "CHAT_AGENT_LOCAL": "1"}
    default = Settings.from_env(base).agent_cli
    assert default == Path(sys.executable).parent / "chat-agent-session"
    custom = Settings.from_env({**base, "CHAT_AGENT_AGENT_CLI": "/bin/claude-agent"})
    assert custom.agent_cli == Path("/bin/claude-agent")


@pytest.mark.parametrize("value", ["0", "-2", "many"])
def test_max_concurrent_must_be_a_positive_integer(value: str) -> None:
    with pytest.raises(ConfigError, match="CHAT_AGENT_MAX_CONCURRENT"):
        Settings.from_env(
            {
                "CHAT_AGENT_MARKETPLACE_ROOT": "/mp",
                "CHAT_AGENT_LOCAL": "1",
                "CHAT_AGENT_MAX_CONCURRENT": value,
            }
        )


def test_browser_mcp_is_off_by_default_and_reads_env() -> None:
    base = {"CHAT_AGENT_MARKETPLACE_ROOT": "/mp", "CHAT_AGENT_LOCAL": "1"}
    assert Settings.from_env(base).browser_mcp is None
    custom = Settings.from_env({**base, "CHAT_AGENT_BROWSER_MCP": "/bin/browser-mcp"})
    assert custom.browser_mcp == Path("/bin/browser-mcp")


def test_history_bucket_is_optional_and_read_from_env() -> None:
    base = {"CHAT_AGENT_MARKETPLACE_ROOT": "/mp", "CHAT_AGENT_LOCAL": "1"}
    assert Settings.from_env(base).history_bucket is None
    settings = Settings.from_env({**base, "CHAT_AGENT_HISTORY_BUCKET": "history"})
    assert settings.history_bucket == "history"


def test_image_signer_is_optional_and_read_from_env() -> None:
    base = {"CHAT_AGENT_MARKETPLACE_ROOT": "/mp", "CHAT_AGENT_LOCAL": "1"}
    assert Settings.from_env(base).image_signer is None
    settings = Settings.from_env({**base, "CHAT_AGENT_IMAGE_SIGNER": "pod@x.iam"})
    assert settings.image_signer == "pod@x.iam"


def test_without_a_docs_url_there_is_no_search_docs() -> None:
    settings = Settings.from_env(
        {"CHAT_AGENT_MARKETPLACE_ROOT": "/mp", "CHAT_AGENT_LOCAL": "1"}
    )
    assert (settings.docs_url, settings.docs_model_dir) == (None, None)
    assert settings.docs_threads == 1


def test_the_indexer_needs_no_audience_but_a_model_dir() -> None:
    base = {"CHAT_AGENT_MARKETPLACE_ROOT": "/mp", "CHAT_AGENT_MODE": "indexer"}
    with pytest.raises(ConfigError, match="CHAT_AGENT_DOCS_MODEL_DIR is required"):
        Settings.from_env(base)
    settings = Settings.from_env({**base, "CHAT_AGENT_DOCS_MODEL_DIR": "/data/model"})
    assert (settings.mode, settings.audience) == (Mode.INDEXER, None)
    assert settings.docs_model_dir == Path("/data/model")


def test_no_one_is_told_about_learning_by_default() -> None:
    settings = Settings.from_env(
        {"CHAT_AGENT_MARKETPLACE_ROOT": "/mp", "CHAT_AGENT_LOCAL": "1"}
    )
    assert settings.learning_notify == ()
