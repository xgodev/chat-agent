"""Credentials each user brings: the bot never answers with a shared account.

Only the AI logins (`claude`, `gemini`) are built in; every other kind is a token the
tenant declares in its config (`tokens`: name and env var, or an `oauth` MCP server).
"""

import json
from collections.abc import Callable, Mapping
from dataclasses import dataclass, field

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
