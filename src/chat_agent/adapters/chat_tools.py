"""The `chat` MCP: the agent sends a Chat message to a person or a group when the asking
user wants it, through the same delivery as the webhook, signed with who asked."""

from typing import Any

from claude_agent_sdk import (
    McpSdkServerConfig,
    SdkMcpTool,
    create_sdk_mcp_server,
    tool,
)

from chat_agent.domain.ports import CredentialError
from chat_agent.domain.webhook import (
    DeliveryError,
    InvalidMessage,
    UnknownRecipient,
    Webhook,
)

SERVER = "chat"
SENT = "Message sent."
UNKNOWN = (
    "{to} never talked to me in private, so I cannot send it. Ask the person to open"
    " a private conversation with me once."
)
REFUSED = "The chat refused the message (for a group, I must be a member): {error}"


def chat_server(webhook: Webhook, requester: str) -> McpSdkServerConfig:
    """The `chat` MCP of one question: it runs in the bot's process, which holds the
    Chat account."""
    return create_sdk_mcp_server(SERVER, tools=chat_tools(webhook, requester))


# reason: SdkMcpTool's type parameter is the handler's argument type, a JSON object.
def chat_tools(webhook: Webhook, requester: str) -> list[SdkMcpTool[Any]]:
    """`send_message`; `requester` (the asking user's email) signs the message."""

    @tool(
        "send_message",
        "Sends a chat message, signed with who asked, to a person (email) or a group"
        " (spaces/...). Only when the person asks to send or tell someone something."
        " The person must have talked to me in private before; for a group, I must be"
        " a member.",
        {
            "type": "object",
            "properties": {
                "to": {
                    "type": "string",
                    "description": "the person's email or the group's spaces/...",
                },
                "text": {
                    "type": "string",
                    "description": "text in the chat format (*bold*, <url|link>)",
                },
            },
            "required": ["to", "text"],
        },
    )
    async def send(args: dict[str, Any]) -> dict[str, Any]:
        to = str(args.get("to", "")).strip()
        try:
            await webhook.forward(requester, to, str(args.get("text", "")))
        except InvalidMessage as error:
            return _text(str(error), error=True)
        except UnknownRecipient:
            return _text(UNKNOWN.format(to=to), error=True)
        except DeliveryError as error:
            return _text(REFUSED.format(error=error), error=True)
        except CredentialError as error:
            return _text(f"the credentials vault failed: {error}", error=True)
        return _text(SENT)

    return [send]


def _text(text: str, error: bool = False) -> dict[str, Any]:
    result: dict[str, Any] = {"content": [{"type": "text", "text": text}]}
    if error:
        result["is_error"] = True
    return result
