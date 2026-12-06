# Go instead of Python

Decided by João on 2026-12-06: "não quero usar python em tudo", "python não performa". The bot
moves to Go (`github.com/xgodev/boost`); Python stays only where there is no other way.

## What moves to Go

- The whole bot: HTTP/WebSocket doors, Pub/Sub, commands, tenant config, credentials, tokens,
  conversations, outbox, images, marketplace, learning.
- The Claude agent: `claude-agent-sdk` (Python) only starts the `claude` CLI with
  `--output-format stream-json --input-format stream-json` and reads its lines
  (`claude_agent_sdk/_internal/transport/subprocess_cli.py`). Go starts the same CLI the same way.
- The bot's own MCP servers (chat, docs, learning), today in-process Python tools, become MCP
  servers in Go.
- The docs RAG (`onnxruntime` + `tokenizers` today): Go through ONNX Runtime and tokenizers bindings.
- The web channel (`docs/superpowers/specs/2026-12-06-web-channel-design.md`) is built in Go,
  not FastAPI.

## What stays in Python

- The `gcloud` CLI in the image (it is Python).
- `matplotlib`, `openpyxl`, `python-docx` in the image: the marketplace skills run them for
  charts, Excel and Word.
