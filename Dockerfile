# Build: docker build -t chat-agent .  (the bot downloads the marketplace at runtime)
# Debian with apt-get: it brings what the marketplace skills run.
# Go without the language's own tests (test, testdata, api: ~150 MB the build never uses).
FROM golang:1 AS go
RUN cd /usr/local/go && rm -rf test api doc misc && find . -type d -name testdata -prune -exec rm -rf {} +

# The bot's programs: chat-agent (HTTP door), chat-agent-pubsub (Pub/Sub door),
# chat-agent-indexer (docs index) and agent-session (the CLI of each question). cgo: the
# indexer opens onnxruntime.
FROM golang:1 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /out/ \
        ./cmd/chat-agent ./cmd/chat-agent-pubsub ./cmd/chat-agent-web ./cmd/chat-agent-indexer ./cmd/agent-session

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
ENV PATH=/usr/local/go/bin:/home/agent/go/bin:$PATH

# Headless browser of the questions: Playwright's MCP over the apt Chromium.
RUN npm install -g @playwright/mcp@0.0.86 && npm cache clean --force && playwright-mcp --version

# Charts and diagrams (PNG in the chat card), Excel and Word (bucket link): matplotlib on
# the image's Python, for the skills; Graphviz's `dot` comes from the apt above.
RUN pip install --no-cache-dir matplotlib openpyxl python-docx \
    && find /usr/local/lib/python3.12/site-packages -type d -name tests -prune -exec rm -rf {} + \
    && rm -rf /usr/local/lib/python3.12/site-packages/matplotlib/mpl-data/sample_data \
    && python3 -c "import matplotlib, openpyxl, docx"

# Claude CLI: answers each question (agent-session runs it as the agent user).
RUN npm install -g @anthropic-ai/claude-code@2.1.337 && npm cache clean --force && claude --version

# Gemini CLI: answers whoever picked /ia gemini, with the same skills.
RUN npm install -g @google/gemini-cli@0.71.1 && npm cache clean --force && gemini --version

# onnxruntime of the indexer's docs model: the C library inside the official wheel.
ARG ONNXRUNTIME_WHEEL=https://files.pythonhosted.org/packages/a3/81/55845186c20cba59f614991f4065dea148e48eeb9749893768c85ce64327/onnxruntime-1.32.0-cp312-cp312-manylinux_2_28_x86_64.whl
ARG ONNXRUNTIME_SHA256=99e1074c4b2197accd5073052a465361be17b89c093b8ffb6e6bd8f986c52df8
RUN curl -fsSL -o /tmp/ort.whl "$ONNXRUNTIME_WHEEL" \
    && echo "$ONNXRUNTIME_SHA256  /tmp/ort.whl" | sha256sum -c - \
    && unzip -p /tmp/ort.whl 'onnxruntime/capi/libonnxruntime.so.*' > /usr/lib/libonnxruntime.so \
    && rm /tmp/ort.whl && test -s /usr/lib/libonnxruntime.so

COPY --from=build /out/ /usr/local/bin/

# bot (1000) runs the bot; agent (1001) installs the plugins. Each running question runs as a
# user of its own, agent1..agent32 (uid 1002..1033, each with a group of the same id, plus
# group agent to read the plugins): no question reads another's /proc/<pid>/environ, files or
# HOME. Each has a folder in /var/lib/chat-agent/questions (<uid>, bot:<uid>, 0710) where the
# bot makes its question's folders: only that user enters it, and it cannot rename them. The
# pod's iptables (an initContainer of the manifest, using this image) refuses the metadata
# server to uids 1001-1033, and only the bot group can run the setpriv with
# cap_setuid/cap_setgid: the agent never becomes bot again.
RUN useradd --create-home --uid 1000 bot \
    && useradd --create-home --uid 1001 agent \
    && chmod 0750 /home/agent \
    && install -d -m 0755 /var/lib/chat-agent/questions \
    && for uid in $(seq 1002 1033); do \
         groupadd --gid $uid agent$((uid - 1001)) \
         && useradd --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin \
              --uid $uid --gid $uid --groups agent agent$((uid - 1001)) \
         && install -d -o bot -g $uid -m 0710 /var/lib/chat-agent/questions/$uid; \
       done \
    && install -d -m 0755 /usr/local/libexec/chat-agent \
    && install -o root -g bot -m 0750 /usr/bin/setpriv /usr/local/libexec/chat-agent/setpriv \
    && setcap cap_setuid,cap_setgid+ep /usr/local/libexec/chat-agent/setpriv
COPY docker/claude-agent /usr/local/bin/claude-agent
COPY docker/browser-mcp /usr/local/bin/browser-mcp
USER bot

# The tenant file comes from the operator (a mounted file), never from the image.
ENV INTERNAL_PKG_DOMAIN_SERVICE_TENANT_LOADER_FILE=/etc/chat-agent/tenant.json \
    INTERNAL_PKG_CLIENT_QUESTION_ANSWERER_AGENT_PROGRAM=/usr/local/bin/claude-agent \
    INTERNAL_PKG_DOMAIN_SERVICE_QUESTION_ANSWERER_CHAIN_BROWSER=/usr/local/bin/browser-mcp
EXPOSE 8080
# tini as PID 1: it waits on the orphans (CLI, python3, chromium of each question) the
# kernel re-parents to PID 1 and forwards SIGTERM to the bot; without it they turn zombies.
# The Pub/Sub door and the indexer are the same image with chat-agent-pubsub or
# chat-agent-indexer as the command.
ENTRYPOINT ["/usr/bin/tini", "--"]
CMD ["/usr/local/bin/chat-agent"]
