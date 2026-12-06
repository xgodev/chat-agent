"""The stores that can keep the user tokens, by the name `CHAT_AGENT_TOKEN_STORE` gives.

Another store is one adapter module with an `open_store` and one line here.
"""

from collections.abc import Callable, Mapping

from chat_agent.adapters import kubernetes_secrets, secret_manager, vault
from chat_agent.domain.ports import Credentials

TokenStore = Callable[[Mapping[str, str], str, float], Credentials]
"""Opens a store from the environment, the tenant name and the request timeout;
raises `ConfigError` when a setting it needs is missing."""

TOKEN_STORES: Mapping[str, TokenStore] = {
    secret_manager.NAME: secret_manager.open_store,
    vault.NAME: vault.open_store,
    kubernetes_secrets.NAME: kubernetes_secrets.open_store,
}
