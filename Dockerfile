# Build: docker build -t chat-agent .  (the bot downloads the marketplace at runtime)
# Debian with apt-get: it brings what the marketplace skills run.
# Go without the language's own tests (test, testdata, api: ~150 MB the build never uses).
FROM golang:1 AS go
RUN cd /usr/local/go && rm -rf test api doc misc && find . -type d -name testdata -prune -exec rm -rf {} +

FROM python:3.12-slim

# Debian security fixes (a CVE scan blocks HIGH CVEs of the base image) and the tools:
# git, curl, jq, make, Node/npm, Java/Maven, gcloud, kubectl, Chromium.
# Chromium >= 156.0.8078.129 (trixie-security, DSA-6681-1): below it the scan finds HIGH CVEs.
RUN apt-get update && apt-get upgrade -y \
    && apt-get install -y --no-install-recommends \
        ca-certificates chromium-headless-shell curl git gnupg jq make maven nodejs npm openjdk-21-jdk-headless \
        iptables libcap2-bin openssh-client ripgrep tini unzip graphviz fonts-dejavu-core \
    && curl -fsSL https://packages.cloud.google.com/apt/doc/apt-key.gpg \
        | gpg --dearmor -o /usr/share/keyrings/cloud.google.gpg \
    && echo "deb [signed-by=/usr/share/keyrings/cloud.google.gpg] https://packages.cloud.google.com/apt cloud-sdk main" \
        > /etc/apt/sources.list.d/google-cloud-sdk.list \
    && apt-get update \
    && apt-get install -y --no-install-recommends \
        google-cloud-cli google-cloud-cli-gke-gcloud-auth-plugin \
    && rm -rf /var/lib/apt/lists/* \
    && rm -rf /usr/lib/google-cloud-sdk/platform/bundledpythonunix \
    && find /usr/lib/google-cloud-sdk -name __pycache__ -prune -exec rm -rf {} + \
    && dpkg --remove --force-depends mesa-libgallium libllvm19 libz3-4 \
    && dpkg --compare-versions "$(dpkg-query -W -f='${Version}' chromium-headless-shell)" ge 156.0.8078.129 \
    && PYTHONDONTWRITEBYTECODE=1 gcloud --version && chromium-headless-shell --version && dot -V

# Size: the compressed image stays under 1 GB. gcloud runs on the image's Python, without
# its bundled Python 3.13 (180 MB) and the .pyc its postinst compiles; kubectl is a single
# binary (Google's apt package brings several versions, 400 MB). mesa (LLVM, gallium, z3:
# 180 MB) goes: it comes with Chromium's libgbm1, which only opens it with a GPU, and the
# pod has none.
RUN curl -fsSL -o /usr/local/bin/kubectl \
        "https://dl.k8s.io/release/$(curl -fsSL https://dl.k8s.io/release/stable.txt)/bin/linux/amd64/kubectl" \
    && chmod 0755 /usr/local/bin/kubectl

# Current Go, golangci-lint and helm (Debian's apt brings old versions).
COPY --from=go /usr/local/go /usr/local/go
COPY --from=golangci/golangci-lint:latest /usr/bin/golangci-lint /usr/local/bin/golangci-lint
COPY --from=alpine/helm:latest /usr/bin/helm /usr/local/bin/helm
COPY --from=ghcr.io/astral-sh/uv:latest /uv /usr/local/bin/uv
ENV PATH=/usr/local/go/bin:/home/agent/go/bin:$PATH

# Headless browser of the questions: Playwright's MCP over the apt Chromium.
RUN npm install -g @playwright/mcp@0.0.86 && npm cache clean --force && playwright-mcp --version

# Charts and diagrams (PNG in the chat card), Excel and Word (bucket link): matplotlib on
# the image's Python (the agent's, outside the bot's venv); Graphviz's `dot` comes from the
# apt above.
RUN pip install --no-cache-dir matplotlib openpyxl python-docx \
    && find /usr/local/lib/python3.12/site-packages -type d -name tests -prune -exec rm -rf {} + \
    && rm -rf /usr/local/lib/python3.12/site-packages/matplotlib/mpl-data/sample_data \
    && python3 -c "import matplotlib, openpyxl, docx"

# Gemini CLI: answers whoever picked /ia gemini, with the same skills.
RUN npm install -g @google/gemini-cli@0.71.1 && npm cache clean --force && gemini --version

WORKDIR /app
COPY pyproject.toml uv.lock ./
RUN uv sync --frozen --no-dev --no-install-project
COPY README.md ./
COPY src ./src
RUN uv sync --frozen --no-dev

# bot (1000) runs the bot; agent (1001) runs the CLI of each question. The pod's iptables
# (an initContainer of the manifest, using this image) refuses the metadata server to the
# agent, and only the bot group can run the setpriv with cap_setuid/cap_setgid: the agent
# never becomes bot again.
RUN useradd --create-home --uid 1000 bot \
    && useradd --create-home --uid 1001 agent \
    && install -d -m 0755 /usr/local/libexec/chat-agent \
    && install -o root -g bot -m 0750 /usr/bin/setpriv /usr/local/libexec/chat-agent/setpriv \
    && setcap cap_setuid,cap_setgid+ep /usr/local/libexec/chat-agent/setpriv
COPY docker/claude-agent /usr/local/bin/claude-agent
COPY docker/browser-mcp /usr/local/bin/browser-mcp
USER bot

# The tenant file comes from the operator (a mounted file), never from the image.
ENV CHAT_AGENT_TENANT_FILE=/etc/chat-agent/tenant.json \
    CHAT_AGENT_AGENT_CLI=/usr/local/bin/claude-agent \
    CHAT_AGENT_BROWSER_MCP=/usr/local/bin/browser-mcp \
    PORT=8080
EXPOSE 8080
# tini as PID 1: it waits on the orphans (CLI, python3, chromium of each question) the
# kernel re-parents to PID 1 and forwards SIGTERM to the bot; without it they turn zombies.
ENTRYPOINT ["/usr/bin/tini", "--"]
CMD ["/app/.venv/bin/chat-agent"]
