import dataclasses
import json
from pathlib import Path

import pytest

from chat_agent.domain.command import AmbiguousCatalog, CommandCatalog, load_catalog
from chat_agent.domain.credential import OAuthServer, TokenRefresh, UnknownCredential
from tests.conftest import DOCS


def test_catalog_with_one_command_answers_with_it(catalog: CommandCatalog) -> None:
    assert catalog.single() == DOCS


def test_catalog_with_several_commands_cannot_pick_from_free_text() -> None:
    other = DOCS.__class__(**{**DOCS.__dict__, "name": "billing"})
    with pytest.raises(AmbiguousCatalog, match="docs, billing"):
        CommandCatalog((DOCS, other)).single()


def test_empty_catalog_has_no_command() -> None:
    with pytest.raises(AmbiguousCatalog, match="none"):
        CommandCatalog(()).single()


def test_load_catalog_reads_json_file(tmp_path: Path) -> None:
    path = tmp_path / "tenant.json"
    path.write_text(
        json.dumps(
            {
                "docs": {
                    "models": {"claude": "claude-haiku-5-5", "gemini": "flash"},
                    "tools": ["Skill", "Read"],
                    "max_turns": 10,
                    "system_prompt": "Answer briefly.",
                    "credentials": [],
                    "allowed_sites": ["acme.example", "*.acme.example"],
                }
            }
        ),
        encoding="utf-8",
    )
    assert load_catalog(path).single() == DOCS


def test_load_catalog_rejects_tools_that_are_not_a_list(tmp_path: Path) -> None:
    path = tmp_path / "tenant.json"
    fields = {
        "models": {"claude": "m", "gemini": "f"},
        "tools": "Read",
        "max_turns": 1,
        "system_prompt": "s",
        "credentials": [],
    }
    path.write_text(json.dumps({"docs": fields}), encoding="utf-8")
    with pytest.raises(TypeError, match="expected a list, got str"):
        load_catalog(path)


def test_load_catalog_rejects_unknown_credential(tmp_path: Path) -> None:
    path = tmp_path / "tenant.json"
    fields = {
        "models": {"claude": "m", "gemini": "f"},
        "tools": [],
        "max_turns": 1,
        "system_prompt": "s",
        "credentials": ["jira"],
    }
    path.write_text(json.dumps({"docs": fields}), encoding="utf-8")
    with pytest.raises(UnknownCredential, match="jira"):
        load_catalog(path)


def test_load_catalog_keeps_the_default_model_of_each_ia(tmp_path: Path) -> None:
    path = tmp_path / "tenant.json"
    fields = {
        "models": {"claude": "claude-haiku-5-5", "gemini": "flash"},
        "tools": [],
        "max_turns": 1,
        "system_prompt": "s",
        "credentials": [],
    }
    path.write_text(json.dumps({"docs": fields}), encoding="utf-8")
    command = load_catalog(path).single()
    assert command.ia == "claude"
    assert command.model == "claude-haiku-5-5"
    assert command.models == {"claude": "claude-haiku-5-5", "gemini": "flash"}


@pytest.mark.parametrize(
    ("models", "problem"),
    [
        ({"claude": "m", "gemini": "f", "chatgpt": "g"}, "unknown AI: chatgpt"),
        ({"claude": "m"}, "no default model for the AI gemini"),
    ],
)
def test_load_catalog_needs_a_model_for_each_known_ia_only(
    tmp_path: Path, models: dict[str, str], problem: str
) -> None:
    path = tmp_path / "tenant.json"
    fields = {
        "models": models,
        "tools": [],
        "max_turns": 1,
        "system_prompt": "s",
        "credentials": [],
    }
    path.write_text(json.dumps({"docs": fields}), encoding="utf-8")
    with pytest.raises(ValueError, match=problem):
        load_catalog(path)


def test_load_catalog_rejects_models_that_are_not_an_object(tmp_path: Path) -> None:
    path = tmp_path / "tenant.json"
    fields = {
        "models": ["m"],
        "tools": [],
        "max_turns": 1,
        "system_prompt": "s",
        "credentials": [],
    }
    path.write_text(json.dumps({"docs": fields}), encoding="utf-8")
    with pytest.raises(TypeError, match="expected an object, got list"):
        load_catalog(path)


TENANT_FIELDS = {
    "models": {"claude": "m", "gemini": "f"},
    "tools": [],
    "max_turns": 1,
    "system_prompt": "s",
    "credentials": [],
}


def test_load_catalog_reads_the_tenant_fields(tmp_path: Path) -> None:
    path = tmp_path / "tenant.json"
    fields = {
        **TENANT_FIELDS,
        "instructions": "bots/acme/instructions.md",
        "allowed_sites": ["acme.example", "*.acme.example"],
        "gemini_project": "acme-gemini",
        "dependency_marketplaces": {"xgodev": "xgodev/marketplace"},
        "whole_marketplaces": ["xgodev"],
        "issues_project": "acme/marketplace",
        "docs_path": "plugins/docs/skills/docs/references",
    }
    path.write_text(json.dumps({"acme": fields}), encoding="utf-8")
    command = load_catalog(path).single()
    assert command.name == "acme"
    assert command.instructions == "bots/acme/instructions.md"
    assert command.allowed_sites == ("acme.example", "*.acme.example")
    assert command.gemini_project == "acme-gemini"
    assert command.dependency_marketplaces == {"xgodev": "xgodev/marketplace"}
    assert command.whole_marketplaces == ("xgodev",)
    assert command.issues_project == "acme/marketplace"
    assert command.docs_path == "plugins/docs/skills/docs/references"


def test_load_catalog_defaults_the_optional_tenant_fields(tmp_path: Path) -> None:
    path = tmp_path / "tenant.json"
    path.write_text(json.dumps({"acme": TENANT_FIELDS}), encoding="utf-8")
    command = load_catalog(path).single()
    assert command.instructions == ".chat-agent/instructions.md"
    assert command.allowed_sites == ()
    assert command.gemini_project is None
    assert command.dependency_marketplaces == {}
    assert command.whole_marketplaces == ()
    assert command.issues_project is None
    assert command.docs_path is None


def test_load_catalog_rejects_an_unknown_field(tmp_path: Path) -> None:
    path = tmp_path / "tenant.json"
    path.write_text(
        json.dumps({"acme": {**TENANT_FIELDS, "sites": []}}), encoding="utf-8"
    )
    with pytest.raises(ValueError, match="unknown field: sites"):
        load_catalog(path)


def test_load_catalog_rejects_dependency_marketplaces_that_are_not_an_object(
    tmp_path: Path,
) -> None:
    path = tmp_path / "tenant.json"
    path.write_text(
        json.dumps({"acme": {**TENANT_FIELDS, "dependency_marketplaces": []}}),
        encoding="utf-8",
    )
    with pytest.raises(TypeError, match="expected an object, got list"):
        load_catalog(path)


def write_tenant(tmp_path: Path, **fields: object) -> Path:
    path = tmp_path / "tenant.json"
    path.write_text(json.dumps({"acme": {**TENANT_FIELDS, **fields}}), encoding="utf-8")
    return path


def test_load_catalog_reads_the_tenant_tokens(tmp_path: Path) -> None:
    xpto = {
        "env": "XPTO_TOKEN",
        "title": "XPTO token",
        "steps": ["Open XPTO and create a token."],
        "sample": "xp-",
        "use": "XPTO_TOKEN: reads XPTO as the person.",
        "email_env": "XPTO_EMAIL",
    }
    path = write_tenant(
        tmp_path,
        tokens={"xpto": xpto, "bare": {"env": "BARE_TOKEN"}},
        credentials=["xpto"],
        optional_credentials=["bare"],
    )
    command = load_catalog(path).single()
    xpto_kind = command.tokens["xpto"]
    assert (xpto_kind.env, xpto_kind.title, xpto_kind.steps) == (
        "XPTO_TOKEN",
        "XPTO token",
        ("Open XPTO and create a token.",),
    )
    assert (xpto_kind.sample, xpto_kind.use, xpto_kind.email_env) == (
        "xp-",
        "XPTO_TOKEN: reads XPTO as the person.",
        "XPTO_EMAIL",
    )
    bare = command.tokens["bare"]
    assert (bare.title, bare.steps, bare.sample, bare.use, bare.email_env) == (
        "Token bare",
        (),
        "",
        "",
        "",
    )
    assert {"claude", "gemini", "xpto", "bare"} <= set(command.kinds())


OAUTH = {
    "mcp_url": "https://mcp.example.com/mcp",
    "authorize": "https://mcp.example.com/authorize",
    "token": "https://mcp.example.com/token",
    "register": "https://mcp.example.com/register",
}
SERVER = OAuthServer(
    mcp_url=OAUTH["mcp_url"],
    authorize=OAUTH["authorize"],
    token=OAUTH["token"],
    register=OAUTH["register"],
)


def test_load_catalog_reads_an_oauth_token(tmp_path: Path) -> None:
    full: dict[str, object] = {
        **OAUTH,
        "scope": "read",
        "resource": "https://mcp.example.com",
        "params": {"tenant": "acme"},
    }
    tokens = {
        "my-metrics": {"oauth": OAUTH},
        "full": {"env": "FULL_TOKEN", "oauth": full},
    }
    command = load_catalog(write_tenant(tmp_path, tokens=tokens)).single()
    metrics = command.tokens["my-metrics"]
    assert metrics.env == "CHAT_AGENT_OAUTH_MY_METRICS"
    assert metrics.oauth == SERVER
    assert command.tokens["full"].env == "FULL_TOKEN"
    assert command.tokens["full"].oauth == dataclasses.replace(
        SERVER,
        scope="read",
        resource="https://mcp.example.com",
        params={"tenant": "acme"},
    )


@pytest.mark.parametrize(
    ("tokens", "problem"),
    [
        ({"xpto": {"env": "X", "url": "u"}}, "token xpto: unknown field: url"),
        ({"claude": {"env": "X"}}, "token claude: reserved name"),
        ({"xpto": {"title": "X"}}, "token xpto: env is required"),
        (
            {"m": {"oauth": {**OAUTH, "port": 1}}},
            "token m: unknown oauth field: port",
        ),
        (
            {"m": {"oauth": {"mcp_url": "https://mcp.example.com/mcp"}}},
            "token m: oauth needs authorize, register, token",
        ),
    ],
)
def test_load_catalog_rejects_a_bad_token(
    tmp_path: Path, tokens: dict[str, object], problem: str
) -> None:
    with pytest.raises(ValueError, match=problem):
        load_catalog(write_tenant(tmp_path, tokens=tokens))


@pytest.mark.parametrize("tokens", [[], {"xpto": "XPTO_TOKEN"}])
def test_load_catalog_rejects_tokens_that_are_not_objects(
    tmp_path: Path, tokens: object
) -> None:
    with pytest.raises(TypeError, match="expected an object"):
        load_catalog(write_tenant(tmp_path, tokens=tokens))


def test_load_catalog_rejects_an_optional_credential_it_does_not_know(
    tmp_path: Path,
) -> None:
    with pytest.raises(UnknownCredential, match="xpto"):
        load_catalog(write_tenant(tmp_path, optional_credentials=["xpto"]))


@pytest.mark.parametrize("name", ["Acme", "acme corp", "-acme", "acme-", "a" * 41, ""])
def test_load_catalog_rejects_a_tenant_name_unfit_for_storage_names(
    tmp_path: Path, name: str
) -> None:
    path = tmp_path / "tenant.json"
    path.write_text(json.dumps({name: TENANT_FIELDS}), encoding="utf-8")
    with pytest.raises(ValueError, match="tenant name"):
        load_catalog(path)


REFRESH = {
    "url": "https://portal.example.com/refresh",
    "body": {"t": "{refresh_token}"},
}


def test_load_catalog_reads_a_refresh_token_and_its_check(tmp_path: Path) -> None:
    tokens = {
        "portal": {
            "env": "PORTAL_TOKEN",
            "refresh": {
                **REFRESH,
                "form": True,
                "answer": "data.login",
                "margin": 60,
                "on_save": False,
                "cookie": "portal.token",
                "bare": "[a-z]{8,}",
            },
        },
        "cloud": {
            "env": "CLOUD_JSON",
            "check": {
                "required": ["client_id"],
                "equals": {"type": "authorized_user"},
                "message": "paste the whole login file.",
            },
        },
        "plain": {"env": "PLAIN", "refresh": REFRESH},
    }
    command = load_catalog(write_tenant(tmp_path, tokens=tokens)).single()
    portal = command.tokens["portal"]
    assert portal.refresh == TokenRefresh(
        url="https://portal.example.com/refresh",
        body={"t": "{refresh_token}"},
        form=True,
        answer="data.login",
        margin=60,
        on_save=False,
        cookie="portal.token",
        bare="[a-z]{8,}",
    )
    assert portal.check("abcdefghij") is None
    assert portal.check("ABC") == (
        "this is not a portal login: paste what the steps copy."
    )
    plain = command.tokens["plain"].refresh
    assert plain is not None and (plain.margin, plain.on_save) == (300, True)
    cloud = command.tokens["cloud"]
    assert cloud.refresh is None
    assert cloud.check('{"type": "authorized_user", "client_id": "c"}') is None
    assert cloud.check("{}") == "paste the whole login file."


def test_a_refresh_token_with_a_check_message_answers_with_it(tmp_path: Path) -> None:
    tokens = {
        "portal": {
            "env": "P",
            "refresh": REFRESH,
            "check": {"message": "copy the cookie again.", "pattern": "\\{.*"},
        }
    }
    portal = load_catalog(write_tenant(tmp_path, tokens=tokens)).single()
    kind = portal.tokens["portal"]
    assert kind.check("nope") == "copy the cookie again."
    assert kind.check('{"access_token": "a"}') is None


@pytest.mark.parametrize(
    ("token", "problem"),
    [
        ({"env": "X", "check": {"size": 1}}, "token t: unknown check field: size"),
        ({"env": "X", "check": {"pattern": "("}}, "token t: check pattern"),
        ({"env": "X", "refresh": {"url": "u"}}, "token t: refresh needs body"),
        (
            {"env": "X", "refresh": {**REFRESH, "port": 1}},
            "token t: unknown refresh field: port",
        ),
        ({"env": "X", "refresh": {**REFRESH, "bare": "["}}, "token t: refresh bare"),
        (
            {"oauth": OAUTH, "refresh": REFRESH},
            "token t: oauth and refresh do not go together",
        ),
    ],
)
def test_load_catalog_rejects_a_bad_check_or_refresh(
    tmp_path: Path, token: dict[str, object], problem: str
) -> None:
    with pytest.raises(ValueError, match=problem):
        load_catalog(write_tenant(tmp_path, tokens={"t": token}))
