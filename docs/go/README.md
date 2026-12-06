# Go instead of Python

Decided by João on 2026-12-06: "não quero usar python em tudo", "python não performa". The bot
is written in Go (`github.com/xgodev/boost`); Python stays only where there is no other way.
The move is done: the Python bot is gone from the repo (plan:
`docs/superpowers/plans/2026-12-06-go-rewrite.md`).

## What is in Go

- The whole bot: the HTTP and Pub/Sub doors, commands, tenant config, credentials, tokens,
  conversations, outbox, images, marketplace, learning (`internal/`).
- The agents: the Claude CLI (`-p --output-format stream-json`) and the Gemini CLI, started by
  `agent-session` as the agent user.
- The bot's own MCP servers (chat, docs, learning), on the pod's own port.
- The docs RAG: a Go BPE tokenizer and ONNX Runtime through `onnxruntime_go` (cgo); the image
  takes the onnxruntime C library from the official wheel.
- The web channel (`docs/superpowers/specs/2026-12-06-web-channel-design.md`) is built in Go.

## What stays in Python

- The `gcloud` CLI in the image (it is Python).
- `matplotlib`, `openpyxl`, `python-docx` in the image: the marketplace skills run them for
  charts, Excel and Word.
