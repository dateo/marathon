# Docker Hub images come through DOCKER_REGISTRY: docker.io by default, or a
# pull-through cache to avoid Docker Hub's rate limit.
ARG DOCKER_REGISTRY=docker.io
FROM ${DOCKER_REGISTRY}/node:22-bookworm-slim

RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates git && \
    rm -rf /var/lib/apt/lists/*

# supergateway converts the two stdio-only servers to authenticated HTTP.
# Exact versions: an unpinned install takes whatever npm serves on build day.
# 3.1.0 (2026-11-26): the newest release at least two weeks old on 2026-12-11.
ARG MCP_GITLAB_VERSION=3.1.0
RUN npm install -g supergateway@4.2.0 "@zereight/mcp-gitlab@${MCP_GITLAB_VERSION}"

# This is intentionally the self-hosted-compatible, community Sentry MCP,
# NOT Sentry's official hosted MCP. Pinned to a commit (main on 2026-12-11),
# installed from its lockfile.
ARG SENTRY_GIT_REF=f396034490ddf27218d846b8e5b5735e66c02911
RUN git clone https://github.com/srcgrp/sentry-mcp-server.git /opt/sentry && \
    cd /opt/sentry && git checkout --detach "$SENTRY_GIT_REF" && \
    test "$(git rev-parse HEAD)" = "$SENTRY_GIT_REF" && \
    npm ci && \
    npm run build

COPY mcp-bridge/run-gitlab.mjs /opt/mcp-bridge/run-gitlab.mjs

# Keep wrapper non-root. MCP APIs do not need local filesystem privileges.
RUN chown -R node:node /opt/sentry /opt/mcp-bridge
USER node
WORKDIR /opt/mcp-bridge
