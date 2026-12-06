"""The AIs a user can answer with (`/ia`), each with its own key and models."""

from dataclasses import dataclass

IA_COMMAND = "ia"
IA_KIND = "ia"
"""Key of the user's choice in the `Credentials` store, beside their tokens."""


@dataclass(frozen=True)
class Ia:
    """One AI: the credential kind that pays for its answers and the model aliases
    `/model` accepts while it is chosen (its default model is in the tenant file)."""

    name: str
    credential: str
    models: tuple[str, ...]


IAS: dict[str, Ia] = {
    ia.name: ia
    for ia in (
        # Aliases the Claude CLI resolves to the latest model of each family.
        Ia("claude", "claude", ("opus", "sonnet", "haiku")),
        # Aliases the Gemini CLI resolves the same way.
        Ia("gemini", "gemini", ("pro", "flash", "flash-lite")),
    )
}

DEFAULT_IA = next(iter(IAS))
"""The AI of a command as loaded and of saved history without one: the first one the
bot learned (Claude), so nothing changes for whoever used the bot before `/ia`."""


def pick_ia(text: str) -> Ia | None:
    """The AI named in `text` (any case, spaces around), `None` if it names none."""
    return IAS.get(text.strip().lower())


def ia_help(current: Ia, default: bool) -> str:
    """The user's AI and how to change it."""
    mark = " (default)" if default else ""
    names = list(IAS)
    return (
        f"Your AI: {current.name}{mark}. To switch, send /{IA_COMMAND} and the name:"
        f" {', '.join(names[:-1])} or {names[-1]}."
    )
