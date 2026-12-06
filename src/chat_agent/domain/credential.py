"""Credentials each user brings: the bot never answers with a shared account.

Only the AI logins (`claude`, `gemini`) are built in; every other kind is a token the
tenant declares in its config (`tokens`: name and env var).
"""

import json
from collections.abc import Callable
from dataclasses import dataclass

TOKEN_COMMAND = "token"


def command(line: str) -> str:
    """`line` inline, between backticks, right after the text that introduces it."""
    return f" `{line}`"


class UnknownCredential(Exception):
    """The credential kind is not one the bot knows how to use."""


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

    def login_guide(self) -> str:
        """The step of a kind made by login (`button`): which account to enter with."""
        return f"*{self.button}*: sign in with {self.account}."

    def guide(self) -> str:
        """Numbered steps to make the token, ending with the `/token` message to send."""
        last = (
            f"Here, in a private message to me, send /{TOKEN_COMMAND} {self.name}"
            " followed by the token, like this:"
            + command(f"/{TOKEN_COMMAND} {self.name} {self.sample}...")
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
