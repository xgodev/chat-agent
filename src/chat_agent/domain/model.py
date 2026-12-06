"""The model each user picks with `/model`, among the models of their AI."""

from chat_agent.domain.ia import IAS, Ia

MODEL_COMMAND = "model"
MODEL_KIND = "model"
"""Key of the user's choice in the `Credentials` store, beside their tokens."""


def pick(text: str, ia: Ia) -> str | None:
    """The model of `ia` named in `text` (any case, spaces around), `None` if none."""
    name = text.strip().lower()
    return name if name in ia.models else None


def owner(text: str) -> Ia | None:
    """The AI whose models include the one named in `text`, `None` if no AI has it."""
    name = text.strip().lower()
    return next((ia for ia in IAS.values() if name in ia.models), None)


def help_text(current: str, default: bool, ia: Ia) -> str:
    """The user's model and how to change it, among the models of `ia`."""
    mark = " (default)" if default else ""
    return (
        f"Your model: {current}{mark}. To switch, send /{MODEL_COMMAND} and the name:"
        f" {', '.join(ia.models[:-1])} or {ia.models[-1]}."
    )
