"""The image runs an init as PID 1, so orphaned agent processes are reaped."""

import json
from pathlib import Path

DOCKERFILE = Path(__file__).resolve().parent.parent / "Dockerfile"


def _instruction(name: str) -> list[str]:
    lines = [
        line
        for line in DOCKERFILE.read_text().splitlines()
        if line.startswith(f"{name} ")
    ]
    assert lines, f"no {name} in the Dockerfile"
    parsed: list[str] = json.loads(lines[-1].removeprefix(f"{name} "))
    return parsed


def test_pid1_is_tini_that_reaps_zombies() -> None:
    assert _instruction("ENTRYPOINT") == ["/usr/bin/tini", "--"]


def test_bot_runs_under_tini() -> None:
    assert _instruction("CMD") == ["/app/.venv/bin/chat-agent"]


def test_the_tenant_file_comes_from_the_operator_not_the_image() -> None:
    text = DOCKERFILE.read_text()
    assert "ENV CHAT_AGENT_TENANT_FILE=/etc/chat-agent/tenant.json" in text
    assert "tenant.json ./" not in text
    assert "commands.json" not in text
