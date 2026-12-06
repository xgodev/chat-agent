"""What the Chat reads when the Gemini CLI exits with an error, and the log line of it.

The wrapper's stderr ends with whatever came last: a Node stack (`at ...`, `}`) or a
Python faulthandler dump (`<no Python frame>`), never a reason a person can act on.
The reply comes from the CLI's own `result` error or a known failure; the
stderr tail goes only to the log.
"""

import logging
import re
from typing import Any

logger = logging.getLogger(__name__)

TAIL_LINES = 20
"""How many stderr lines the log keeps: enough for a Node stack's head."""

MODEL_NOT_FOUND = "ModelNotFoundError"
"""What the Gemini CLI 0.71.1 writes when the project does not serve the model."""

DUMP_START = re.compile(
    r"^(Fatal Python error:|(Current thread|Thread) 0x[0-9a-f]+ \(most recent call first\):)"
)
"""First line of a Python faulthandler dump: nothing from there on is a reason."""

NOISE = re.compile(r"^\s*(at |\{|\}|code: )|.*\{$")
"""Node stack lines and the error object's fields around them."""


def failure(model: str, code: int, errors: str, result: dict[str, Any] | None) -> str:
    """Log the stderr tail; return the reason the Chat shows for a failed run.

    `model` is the alias the user chose with `/model`; `result` is the CLI's `result`
    event, if it sent one.
    """
    lines = [line for line in errors.splitlines() if line.strip()]
    logger.warning(
        "failure ia=gemini model=%s code=%s stderr=%s",
        model,
        code,
        " | ".join(line.strip() for line in lines[-TAIL_LINES:]),
    )
    if MODEL_NOT_FOUND in errors:
        return (
            f"the model {model} is not available in Gemini."
            " Switch it with /model (e.g. /model flash)."
        )
    reported = ((result or {}).get("error") or {}).get("message")
    if reported:
        return f"Gemini failed: {reported}"
    return _last_reason(lines) or f"Gemini exited with error {code}"


def _last_reason(lines: list[str]) -> str | None:
    """The last stderr line before any faulthandler dump that is not stack noise."""
    reasons: list[str] = []
    for line in lines:
        if DUMP_START.match(line):
            break
        if not NOISE.match(line):
            reasons.append(line.strip())
    return reasons[-1] if reasons else None
