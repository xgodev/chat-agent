"""Credentials each user brings: the bot never answers with a shared account.

Only the AI logins (`claude`, `gemini`) are built in; every other kind is a token the
tenant declares in its config (`tokens`: name and env var, or an `oauth` MCP server).
"""

import json
import re
from collections.abc import Callable, Mapping
from dataclasses import dataclass, field
from typing import Any
from urllib.parse import unquote

TOKEN_COMMAND = "token"


def command(line: str) -> str:
    """`line` inline, between backticks, right after the text that introduces it."""
    return f" `{line}`"


class UnknownCredential(Exception):
    """The credential kind is not one the bot knows how to use."""


@dataclass(frozen=True)
class OAuthServer:
    """A remote MCP server each person logs into with OAuth 2.1, from the chat.

    The bot registers itself as a public client (`register`, no secret), sends the
    person to `authorize` (PKCE S256, `scope`, `resource` and any extra `params` the
    server wants in the query), trades the code at `token` on its own callback and
    refreshes the token there. The agent reaches `mcp_url` with the person's access
    token as a Bearer header.
    """

    mcp_url: str
    authorize: str
    token: str
    register: str
    scope: str = ""
    resource: str = ""
    params: Mapping[str, str] = field(default_factory=dict)


@dataclass(frozen=True)
class TokenCheck:
    """What a pasted token must look like, else why it is not usable.

    `equals` (field: value) and `required` (non-empty fields) make the token a JSON
    object; `pattern` is a regex the whole (stripped) token must match. `message`, when
    set, is the one answer for every problem.
    """

    required: tuple[str, ...] = ()
    equals: Mapping[str, str] = field(default_factory=dict)
    pattern: str = ""
    message: str = ""

    def problem(self, token: str) -> str | None:
        """Why `token` is not usable, or None when it is."""
        found = self._problem(token)
        return None if found is None else self.message or found

    def _problem(self, token: str) -> str | None:
        if self.pattern and not re.fullmatch(self.pattern, token.strip()):
            return "this does not look like the token the steps make."
        if not self.required and not self.equals:
            return None
        return self._json_problem(token)

    def _json_problem(self, token: str) -> str | None:
        try:
            data = json.loads(token)
        except ValueError:
            return NOT_A_FILE
        if not isinstance(data, dict) or any(
            data.get(key) != value for key, value in self.equals.items()
        ):
            return "this is not the file the steps make."
        if any(not data.get(key) for key in self.required):
            return INCOMPLETE
        return None


REFRESH_TOKEN = "{refresh_token}"
"""Placeholder of the refresh token in a `TokenRefresh` body."""


@dataclass(frozen=True)
class TokenRefresh:
    """A pasted login the bot renews with its refresh token before it expires.

    The person pastes a JSON login (`access_token`, and `refresh_token` and
    `expires_in` in seconds to be renewable), URL-encoded or not, maybe as a cookie
    `<cookie>=<value>`; or a bare access token matching `bare` (not renewable). The bot
    renews it by POSTing `body` (JSON, or a form with `form`) to `url`, every string
    `{refresh_token}` in it replaced; the new login sits at `answer` (dot path, empty:
    the whole answer; a string there is a JSON login). Renewed `margin` seconds before
    it expires, and once right when saved (`on_save`), since a single-use refresh token
    the person's browser also holds would be spent by whichever renews first.
    """

    url: str
    body: Mapping[str, Any]
    form: bool = False
    answer: str = ""
    margin: int = 300
    on_save: bool = True
    cookie: str = ""
    bare: str = ""

    def parse(self, value: str) -> dict[str, Any] | None:
        """The login in a pasted `value`, or None when it holds none."""
        text = value.strip()
        if self.cookie:
            text = text.removeprefix(f"{self.cookie}=")
        decoded = unquote(text)
        text = decoded if decoded.startswith("{") else text
        if not text.startswith("{"):
            return {"access_token": text} if self._bare(text) else None
        try:
            return login(json.loads(text))
        except ValueError:
            return None

    def _bare(self, text: str) -> bool:
        return bool(self.bare) and re.fullmatch(self.bare, text) is not None

    def request(self, refresh_token: str) -> dict[str, Any]:
        """The keyword arguments of the renewal POST."""
        body = _filled(self.body, refresh_token)
        return {"data": body} if self.form else {"json": body}

    def renewed(self, answer: Any) -> dict[str, Any] | None:  # reason: any JSON
        """The login in the renewal `answer`, or None when it holds none."""
        found = answer
        for key in filter(None, self.answer.split(".")):
            found = found.get(key) if isinstance(found, dict) else None
        if isinstance(found, str):
            try:
                found = json.loads(found)
            except ValueError:
                return None
        return login(found)


def login(data: Any) -> dict[str, Any] | None:  # reason: any JSON
    """`data` when it is a JSON login (an object with a string `access_token`)."""
    if not isinstance(data, dict) or not isinstance(data.get("access_token"), str):
        return None
    return {str(key): item for key, item in data.items()}


def _filled(value: Any, refresh_token: str) -> Any:  # reason: any JSON
    """`value` with every string `{refresh_token}` replaced by `refresh_token`."""
    if isinstance(value, str):
        return value.replace(REFRESH_TOKEN, refresh_token)
    if isinstance(value, Mapping):
        return {key: _filled(item, refresh_token) for key, item in value.items()}
    if isinstance(value, list):
        return [_filled(item, refresh_token) for item in value]
    return value


@dataclass(frozen=True)
class CredentialKind:
    """A kind of user credential: the env var the agent gets it in, and how to make one.

    `title`, `steps` and `sample` are shown to the user as is, so they are written for
    them (plain words, no jargon); every command they run goes through
    `command`. `sample` is how the token starts, to show where it goes.
    `use` tells the agent what the credential lets it do (empty: nothing to tell).
    `check` returns why a pasted value is not usable, or None when it is.
    `email_env`, when set, is the env var that gets the asking user's email next to the
    token (an API whose basic auth is email + token).
    `oauth` kinds are never pasted: the person authorizes in the browser through a link
    made for them, the bot saves what its callback gets, and the agent reaches the MCP
    server with the access token (carried in `env` up to the agent, never to its tools).
    `refresh` kinds are a pasted login the bot keeps and renews: the agent gets only its
    access token.
    """

    name: str
    env: str
    title: str
    steps: tuple[str, ...]
    sample: str
    use: str = ""
    check: Callable[[str], str | None] = lambda _token: None
    button: str = ""
    account: str = ""
    email_env: str = ""
    oauth: OAuthServer | None = None
    refresh: TokenRefresh | None = None

    def login_guide(self) -> str:
        """The step of a kind made by login (`button`): which account to enter with."""
        return f"*{self.button}*: sign in with {self.account}."

    def guide(self, link: str = "") -> str:
        """Numbered steps to make the token, ending with the `/token` message to send.

        An `oauth` kind ends with `link` instead, the authorization made for the user.
        """
        last = (
            f"Open this link (only yours, valid for 1 hour) and authorize: {link}"
            if self.oauth is not None
            else (
                f"Here, in a private message to me, send /{TOKEN_COMMAND} {self.name}"
                " followed by the token, like this:"
                + command(f"/{TOKEN_COMMAND} {self.name} {self.sample}...")
            )
        )
        steps = (*self.steps, last)
        numbered = "\n".join(f"{n}. {step}" for n, step in enumerate(steps, start=1))
        return f"*{self.title}*\n{numbered}"


GEMINI_CLI = "npx -y @google/gemini-cli"
NOT_A_FILE = (
    "this is not the content of the file (it must start with { and end with })."
)
INCOMPLETE = "the file came incomplete: copy all of it."


def builtins(gemini_project: str | None = None) -> dict[str, CredentialKind]:
    """The AI logins, `claude` and `gemini`.

    With `gemini_project` (the tenant's Gemini Code Assist plan), the Gemini login
    command runs in that Google Cloud project, as a company account logs in only
    through it.
    """
    return {
        kind.name: kind
        for kind in (
            CredentialKind(
                name="claude",
                env="CLAUDE_CODE_OAUTH_TOKEN",
                title="Claude token (answers use your own Claude subscription)",
                steps=(
                    (
                        "Install Claude Code on your computer (Windows, Mac or"
                        " Linux): https://claude.com/claude-code"
                    ),
                    (
                        "Open the terminal (on Windows, PowerShell; on Mac, the"
                        " Terminal app) and run:" + command("claude setup-token")
                    ),
                    "The browser opens: sign in with your Claude account and authorize.",
                    (
                        "Back in the terminal, copy the token it shows (it starts"
                        " with sk-ant-oat and lasts 1 year)."
                    ),
                ),
                sample="sk-ant-oat",
                button="Use Claude",
                account="your Claude account (it needs a Claude subscription)",
            ),
            CredentialKind(
                name="gemini",
                env="CHAT_AGENT_GEMINI_CREDENTIALS",
                title="Gemini login (answers use your own Google account)",
                steps=(
                    "Install Node.js on your computer: https://nodejs.org",
                    _gemini_login(gemini_project),
                    (
                        "Choose Sign in with Google, sign in with your company Google"
                        " account and, when it shows Plan: Gemini Code Assist, leave"
                        " with /quit."
                    ),
                    (
                        "Copy the whole content of the login file. On Mac and Linux:"
                        + command("cat ~/.gemini/oauth_creds.json")
                        + "\nOn Windows (PowerShell):"
                        + command(
                            "Get-Content $env:USERPROFILE\\.gemini\\oauth_creds.json"
                        )
                    ),
                ),
                sample="{",
                check=lambda token: _check_gemini(token),
                button="Use Gemini",
                account="your company Google account",
            ),
        )
    }


def _gemini_login(project: str | None) -> str:
    if project is None:
        return "Open the terminal and run:" + command(GEMINI_CLI)
    return (
        "Open the terminal and run the command below. On Mac and Linux:"
        + command(f"GOOGLE_CLOUD_PROJECT={project} {GEMINI_CLI}")
        + "\nOn Windows (PowerShell):"
        + command(f'$env:GOOGLE_CLOUD_PROJECT="{project}"; {GEMINI_CLI}')
    )


def _check_gemini(token: str) -> str | None:
    """The value must be the `oauth_creds.json` the Gemini CLI writes after the login."""
    try:
        data = json.loads(token)
    except ValueError:
        return NOT_A_FILE
    if not isinstance(data, dict) or not data.get("refresh_token"):
        return INCOMPLETE
    return None
