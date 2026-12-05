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
- Code, API contract and design docs in English; text the user reads in the chat in the tenant's
  language.
