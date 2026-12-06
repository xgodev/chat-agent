"""How the bot answers a free-text message with the skills of the tenant's marketplace."""

import json
import re
from collections.abc import Callable, Mapping
from dataclasses import dataclass, field
from pathlib import Path

from chat_agent.domain.credential import (
    CredentialKind,
    OAuthServer,
    TokenCheck,
    TokenRefresh,
    UnknownCredential,
    builtins,
)
from chat_agent.domain.ia import DEFAULT_IA, IAS

DEFAULT_INSTRUCTIONS = ".chat-agent/instructions.md"
FIELDS = frozenset(
    {
        "models",
        "tools",
        "max_turns",
        "system_prompt",
        "credentials",
        "optional_credentials",
        "instructions",
        "allowed_sites",
        "gemini_project",
        "dependency_marketplaces",
        "whole_marketplaces",
        "issues_project",
        "docs_path",
        "tokens",
    }
)
"""Every field a catalog entry may hold."""
TENANT_NAME = re.compile(r"[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?")
"""The tenant name goes into secret and object names: lowercase, digits and inner `-`."""
TOKEN_FIELDS = frozenset(
    {"env", "title", "steps", "sample", "use", "email_env", "oauth", "check", "refresh"}
)
"""Every field a token of `tokens` may hold; `env` is required unless `oauth`."""
CHECK_FIELDS = frozenset({"required", "equals", "pattern", "message"})
"""Every field of a token's `check`."""
REFRESH_FIELDS = frozenset(
    {"url", "body", "form", "answer", "margin", "on_save", "cookie", "bare"}
)
"""Every field of a token's `refresh`; `url` and `body` are required."""
OAUTH_FIELDS = frozenset(
    {"mcp_url", "authorize", "token", "register", "scope", "resource", "params"}
)
"""Every field of a token's `oauth`; the four endpoints are required."""
OAUTH_ENV = "CHAT_AGENT_OAUTH_{name}"
"""The env var an `oauth` token reaches the agent in when the tenant names none."""


class AmbiguousCatalog(Exception):
    """The catalog does not hold exactly one command; free text cannot pick among many."""


@dataclass(frozen=True)
class Command:
    """One way to answer: how the agent runs (every marketplace plugin is loaded).

    `tools` is the closed list of tools the agent may use; `Skill` is needed to load skills.
    `credentials` are the kinds (`claude`) the asking user must have saved before any
    answer; `optional_credentials` (`gitlab`, `gcp`) are used when saved and asked for
    by the agent only when the question needs them.
    `models` is the default model of each AI (`IAS`); `ia` and `model` are the AI and
    the model this question runs on (the first AI and its default as loaded).

    The rest is what makes it one company's bot (the tenant): `instructions`, the
    agent's CLAUDE.md relative to the marketplace root; `allowed_sites`, always open in
    the browser MCP (Playwright globs); `gemini_project`, the Google Cloud project of the Gemini login (None: the
    user's own); `dependency_marketplaces`, where each marketplace the plugins depend
    on comes from (`owner/repo` on GitHub); `whole_marketplaces`, those whose plugins
    are all installed; `issues_project`, the GitLab project of the learning queue
    (None: the agent cannot learn); `docs_path`, the folder `search_docs` indexes,
    relative to the marketplace root (None: no index); `tokens`, the user tokens the
    tenant declares (`/token <name>` saves one, the agent gets it in its env var).
    """

    name: str
    model: str
    tools: tuple[str, ...]
    max_turns: int
    system_prompt: str
    credentials: tuple[str, ...]
    optional_credentials: tuple[str, ...] = ()
    models: Mapping[str, str] = field(default_factory=dict)
    ia: str = DEFAULT_IA
    instructions: str = DEFAULT_INSTRUCTIONS
    allowed_sites: tuple[str, ...] = ()
    gemini_project: str | None = None
    dependency_marketplaces: Mapping[str, str] = field(default_factory=dict)
    whole_marketplaces: tuple[str, ...] = ()
    issues_project: str | None = None
    docs_path: str | None = None
    tokens: Mapping[str, CredentialKind] = field(default_factory=dict)

    def kinds(self) -> dict[str, CredentialKind]:
        """Every credential kind of this tenant: the AI logins and its tokens."""
        return {**builtins(self.gemini_project), **self.tokens}


class CommandCatalog:
    """The commands in the tenant file. Users write free text, so only one is supported
    until the bot learns to pick the plugin from the question."""

    def __init__(self, commands: tuple[Command, ...]) -> None:
        self._commands = commands

    def single(self) -> Command:
        """The one command; raise `AmbiguousCatalog` when there are none or several."""
        if len(self._commands) != 1:
            names = ", ".join(command.name for command in self._commands) or "none"
            raise AmbiguousCatalog(f"expected exactly one command, got: {names}")
        return self._commands[0]


def load_catalog(path: Path) -> CommandCatalog:
    """Read the catalog from a JSON file shaped `{"<name>": {<Command fields but name>}}`.

    Raise `UnknownCredential` when `credentials` or `optional_credentials` name a kind
    that is neither built in nor in `tokens`, and `ValueError` when `models` names an AI the bot lacks or misses one it has, or
    an entry holds a field outside `FIELDS`, or a token outside `TOKEN_FIELDS` or
    named as a built-in.
    """
    with path.open(encoding="utf-8") as handle:
        raw: dict[str, dict[str, object]] = json.load(handle)
    for name, fields in raw.items():
        if not TENANT_NAME.fullmatch(name):
            raise ValueError(f"tenant name {name!r}: use 1-40 of a-z, 0-9 and inner -")
        unknown = sorted(set(fields) - FIELDS)
        if unknown:
            raise ValueError(f"unknown field: {', '.join(unknown)}")
    commands = tuple(
        Command(
            name=name,
            model=_models(fields["models"])[DEFAULT_IA],
            models=_models(fields["models"]),
            ia=DEFAULT_IA,
            tools=tuple(str(tool) for tool in _as_list(fields["tools"])),
            max_turns=int(str(fields["max_turns"])),
            system_prompt=str(fields["system_prompt"]),
            credentials=_strings(fields["credentials"]),
            optional_credentials=_strings(fields.get("optional_credentials", [])),
            instructions=str(fields.get("instructions", DEFAULT_INSTRUCTIONS)),
            allowed_sites=_strings(fields.get("allowed_sites", [])),
            gemini_project=_optional(fields.get("gemini_project")),
            dependency_marketplaces=_mapping(fields.get("dependency_marketplaces", {})),
            whole_marketplaces=_strings(fields.get("whole_marketplaces", [])),
            issues_project=_optional(fields.get("issues_project")),
            docs_path=_optional(fields.get("docs_path")),
            tokens=_tokens(fields.get("tokens", {})),
        )
        for name, fields in raw.items()
    )
    for command in commands:
        kinds = command.kinds()
        for kind in (*command.credentials, *command.optional_credentials):
            if kind not in kinds:
                raise UnknownCredential(kind)
    return CommandCatalog(commands)


def _tokens(value: object) -> dict[str, CredentialKind]:
    """The `tokens` field: `{"<name>": {"env": "VAR", ...}}`."""
    return {name: _token(name, entry) for name, entry in _mapping_of(value).items()}


def _token(name: str, entry: object) -> CredentialKind:
    """One entry of `tokens`."""
    fields = _mapping_of(entry)
    unknown = sorted(set(fields) - TOKEN_FIELDS)
    if unknown:
        raise ValueError(f"token {name}: unknown field: {', '.join(unknown)}")
    if name in builtins():
        raise ValueError(f"token {name}: reserved name")
    oauth = _oauth(name, fields["oauth"]) if "oauth" in fields else None
    refresh = _refresh(name, fields["refresh"]) if "refresh" in fields else None
    if refresh is not None and oauth is not None:
        raise ValueError(f"token {name}: oauth and refresh do not go together")
    return CredentialKind(
        name=name,
        env=_env(name, fields.get("env"), oauth),
        title=str(fields.get("title", f"Token {name}")),
        steps=_strings(fields.get("steps", [])),
        sample=str(fields.get("sample", "")),
        use=str(fields.get("use", "")),
        email_env=str(fields.get("email_env", "")),
        oauth=oauth,
        refresh=refresh,
        check=_checker(name, _check(name, fields.get("check", {})), refresh),
    )


def _env(name: str, env: object, oauth: OAuthServer | None) -> str:
    """A token's env var: required unless `oauth`, which has a default."""
    if env is not None:
        return str(env)
    if oauth is None:
        raise ValueError(f"token {name}: env is required")
    return OAUTH_ENV.format(name=re.sub(r"\W", "_", name).upper())


def _check(name: str, value: object) -> TokenCheck:
    """A token's `check` field: what a pasted value must look like."""
    fields = _mapping_of(value)
    unknown = sorted(set(fields) - CHECK_FIELDS)
    if unknown:
        raise ValueError(f"token {name}: unknown check field: {', '.join(unknown)}")
    pattern = str(fields.get("pattern", ""))
    try:
        re.compile(pattern)
    except re.error as error:
        raise ValueError(f"token {name}: check pattern: {error}") from None
    return TokenCheck(
        required=_strings(fields.get("required", [])),
        equals=_mapping(fields.get("equals", {})),
        pattern=pattern,
        message=str(fields.get("message", "")),
    )


def _refresh(name: str, value: object) -> TokenRefresh:
    """A token's `refresh` field: how the bot renews a pasted login."""
    fields = _mapping_of(value)
    unknown = sorted(set(fields) - REFRESH_FIELDS)
    if unknown:
        raise ValueError(f"token {name}: unknown refresh field: {', '.join(unknown)}")
    missing = sorted({"url", "body"} - set(fields))
    if missing:
        raise ValueError(f"token {name}: refresh needs {', '.join(missing)}")
    bare = str(fields.get("bare", ""))
    try:
        re.compile(bare)
    except re.error as error:
        raise ValueError(f"token {name}: refresh bare: {error}") from None
    return TokenRefresh(
        url=str(fields["url"]),
        body=_mapping_of(fields["body"]),
        form=bool(fields.get("form", False)),
        answer=str(fields.get("answer", "")),
        margin=int(str(fields.get("margin", 300))),
        on_save=bool(fields.get("on_save", True)),
        cookie=str(fields.get("cookie", "")),
        bare=bare,
    )


def _checker(
    name: str, check: TokenCheck, refresh: TokenRefresh | None
) -> Callable[[str], str | None]:
    """Why a pasted value of the token `name` is not usable: a `refresh` token must
    hold a login, then `check` applies."""

    def problem(token: str) -> str | None:
        if refresh is not None and refresh.parse(token) is None:
            return (
                check.message
                or f"this is not a {name} login: paste what the steps copy."
            )
        return check.problem(token)

    return problem


def _oauth(name: str, value: object) -> OAuthServer:
    """A token's `oauth` field: the MCP server and its OAuth endpoints."""
    fields = _mapping_of(value)
    unknown = sorted(set(fields) - OAUTH_FIELDS)
    if unknown:
        raise ValueError(f"token {name}: unknown oauth field: {', '.join(unknown)}")
    missing = sorted({"mcp_url", "authorize", "token", "register"} - set(fields))
    if missing:
        raise ValueError(f"token {name}: oauth needs {', '.join(missing)}")
    return OAuthServer(
        mcp_url=str(fields["mcp_url"]),
        authorize=str(fields["authorize"]),
        token=str(fields["token"]),
        register=str(fields["register"]),
        scope=str(fields.get("scope", "")),
        resource=str(fields.get("resource", "")),
        params=_mapping(fields.get("params", {})),
    )


def _mapping_of(value: object) -> dict[str, object]:
    if not isinstance(value, dict):
        raise TypeError(f"expected an object, got {type(value).__name__}")
    return {str(key): item for key, item in value.items()}


def _models(value: object) -> dict[str, str]:
    """The default model of every AI in `IAS`, read from `value`."""
    if not isinstance(value, dict):
        raise TypeError(f"expected an object, got {type(value).__name__}")
    for name in value:
        if name not in IAS:
            raise ValueError(f"unknown AI: {name}")
    for name in IAS:
        if name not in value:
            raise ValueError(f"no default model for the AI {name}")
    return {str(name): str(model) for name, model in value.items()}


def _strings(value: object) -> tuple[str, ...]:
    """`value`, a JSON list, as a tuple of strings."""
    return tuple(str(item) for item in _as_list(value))


def _optional(value: object) -> str | None:
    """`value` as a string, or None when the field is absent or null."""
    return None if value is None else str(value)


def _mapping(value: object) -> dict[str, str]:
    """`value`, a JSON object, as a dict of strings."""
    if not isinstance(value, dict):
        raise TypeError(f"expected an object, got {type(value).__name__}")
    return {str(key): str(item) for key, item in value.items()}


def _as_list(value: object) -> list[object]:
    if not isinstance(value, list):
        raise TypeError(f"expected a list, got {type(value).__name__}")
    return value
