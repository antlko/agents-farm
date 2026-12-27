# Agent Farm runner image: what agents and checks run in.
# Built locally by `farm-node setup` as agent-farm-runner:<hash of this file>.
# Languages other than Go, Node and Python need your own image: set runner.image
# in ~/.farm-node/config.yaml (see docs/WORKER.md).
# The agent CLI versions are pinned on purpose; they go stale, bump them here.
FROM golang:1.26-bookworm AS go

FROM node:24-bookworm-slim
ARG CLAUDE_CODE_VERSION=2.1.355
ARG CODEX_VERSION=0.179.0
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      git ca-certificates curl make build-essential python3 python3-pip python3-venv ripgrep jq openssh-client unzip \
 && rm -rf /var/lib/apt/lists/*
COPY --from=go /usr/local/go /usr/local/go
ENV PATH=/usr/local/go/bin:/farm/home/go/bin:$PATH \
    GOTOOLCHAIN=local \
    GOPATH=/farm/home/go \
    GIT_CONFIG_GLOBAL=/dev/null \
    NPM_CONFIG_UPDATE_NOTIFIER=false \
    CLAUDE_CODE_DISABLE_AUTOUPDATE=1 \
    DISABLE_AUTOUPDATER=1
RUN npm install -g @anthropic-ai/claude-code@${CLAUDE_CODE_VERSION} @openai/codex@${CODEX_VERSION} \
 && npm cache clean --force \
 && git config --system --add safe.directory '*'
# Containers run as the host user (any uid) with HOME=/farm/home.
WORKDIR /workspace
