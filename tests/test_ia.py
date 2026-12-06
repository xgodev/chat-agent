from chat_agent.domain.credential import builtins
from chat_agent.domain.ia import IAS, ia_help, pick_ia
from chat_agent.domain.model import help_text, owner, pick


def test_an_ia_is_picked_by_name_in_any_case() -> None:
    assert pick_ia(" Gemini ") is IAS["gemini"]
    assert pick_ia("claude") is IAS["claude"]


def test_an_unknown_ia_is_none() -> None:
    assert pick_ia("chatgpt") is None
    assert pick_ia("") is None


def test_a_model_is_picked_only_within_its_ia() -> None:
    assert pick("flash", IAS["gemini"]) == "flash"
    assert pick(" OPUS ", IAS["claude"]) == "opus"
    assert pick("flash", IAS["claude"]) is None


def test_the_owner_of_a_model_is_its_ia() -> None:
    assert owner("flash-lite") is IAS["gemini"]
    assert owner("opus") is IAS["claude"]
    assert owner("gpt") is None


def test_model_help_lists_the_models_of_the_ia() -> None:
    assert help_text("flash", True, IAS["gemini"]) == (
        "Your model: flash (default). To switch, send /model and the name:"
        " pro, flash or flash-lite."
    )


def test_ia_help_lists_every_ia() -> None:
    assert ia_help(IAS["claude"], True) == (
        "Your AI: claude (default). To switch, send /ia and the name: claude or gemini."
    )
    assert ia_help(IAS["gemini"], False) == (
        "Your AI: gemini. To switch, send /ia and the name: claude or gemini."
    )


GEMINI_STEPS_AFTER_LOGIN = (
    "3. Choose Sign in with Google, sign in with your company Google account and,"
    " when it shows Plan: Gemini Code Assist, leave with /quit.\n"
    "4. Copy the whole content of the login file. On Mac and Linux:"
    " `cat ~/.gemini/oauth_creds.json`"
    "\nOn Windows (PowerShell):"
    " `Get-Content $env:USERPROFILE\\.gemini\\oauth_creds.json`\n"
    "5. Here, in a private message to me, send /token gemini followed by the token,"
    " like this: `/token gemini {...`"
)


def test_the_gemini_login_is_taught_and_goes_to_the_agent_env() -> None:
    gemini = builtins()["gemini"]
    assert gemini.env == "CHAT_AGENT_GEMINI_CREDENTIALS"
    assert gemini.guide() == (
        "*Gemini login (answers use your own Google account)*\n"
        "1. Install Node.js on your computer: https://nodejs.org\n"
        "2. Open the terminal and run: `npx -y @google/gemini-cli`\n"
        + GEMINI_STEPS_AFTER_LOGIN
    )


def test_the_gemini_login_runs_in_the_tenants_project() -> None:
    assert builtins("acme-ai")["gemini"].guide() == (
        "*Gemini login (answers use your own Google account)*\n"
        "1. Install Node.js on your computer: https://nodejs.org\n"
        "2. Open the terminal and run the command below. On Mac and Linux:"
        " `GOOGLE_CLOUD_PROJECT=acme-ai npx -y @google/gemini-cli`"
        "\nOn Windows (PowerShell):"
        ' `$env:GOOGLE_CLOUD_PROJECT="acme-ai"; npx -y @google/gemini-cli`\n'
        + GEMINI_STEPS_AFTER_LOGIN
    )


def test_the_gemini_login_must_be_the_file_of_the_cli() -> None:
    check = builtins()["gemini"].check
    assert check("AIza-key") == (
        "this is not the content of the file (it must start with { and end with })."
    )
    assert check('{"access_token": "a"}') == (
        "the file came incomplete: copy all of it."
    )
    assert check("[]") == "the file came incomplete: copy all of it."
    assert check('{"refresh_token": "r", "access_token": "a"}') is None
