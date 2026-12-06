# CLAUDE.md

chat-agent, sold to companies: an AI agent (Claude/Gemini) in the company's chat, with that company's
skill marketplace.
Design in `docs/superpowers/specs/2026-12-05-chat-agent-design.md`.

- No customer reference anywhere in the repo (code, docs, commits, tests, examples): no company
  name, domain, cloud project, cluster, internal system or bot name of a customer. Customers exist
  only as tenant config outside the repo. **Why:** (2026-12-05) João: "não pode fazer nenhuma
  referência" to the company where the original bot runs. **How:** before each commit, grep the
  diff for the names listed in the local, untracked `.customer-names` file (one per line) and fix
  every hit.
- Everything in the repo is in English, always: code, docs, tests, error messages, the default
  agent instructions and the text the user reads in the chat. **Why:** (2026-12-05) João: "tudo
  em ingles porra. SEMPRE". **How:** never write another language in a file of this repo; the
  agent itself answers in the language the user writes in.
- The core stays generic: the vault (`Credentials`: Secret Manager today, Vault in k8s or
  others later), the user tokens (one `tokens` entry in the tenant config = one `/token <name>`
  and its env var) and the docs RAG are interfaces or tenant config, never one customer's
  setup. **Why:** (2026-12-05) João: "tem que ser generico".
- No Python where it can be avoided: the bot is written in Go (`github.com/xgodev/boost`), Python
  stays only where nothing else exists (the `gcloud` CLI, the skills' charts and Office files).
  **Why:** (2026-12-06) João: "não quero usar python em tudo", "python não performa". **How:**
  new code goes in Go; the move from the Python bot is in `docs/go/README.md`.
