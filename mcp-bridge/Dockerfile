# Docker Hub images come through DOCKER_REGISTRY (a pull-through cache, default
# docker.autonubil.net; docker.io for Docker Hub itself) to avoid its rate limit.
ARG DOCKER_REGISTRY=docker.autonubil.net
FROM ${DOCKER_REGISTRY}/node:22-bookworm-slim

RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates git && \
    rm -rf /var/lib/apt/lists/*

# supergateway converts the two stdio-only servers to authenticated HTTP.
RUN npm install -g supergateway@4.2.0 @zereight/mcp-gitlab

# This is intentionally the self-hosted-compatible, community Sentry MCP,
# NOT Sentry's official hosted MCP. Pin SENTRY_GIT_REF for production builds.
ARG SENTRY_GIT_REF=main
RUN git clone https://github.com/srcgrp/sentry-mcp-server.git /opt/sentry && \
    cd /opt/sentry && git checkout "$SENTRY_GIT_REF" && \
    if [ -f package-lock.json ]; then npm ci; else npm install; fi && \
    npm run build

COPY mcp-bridge/run-gitlab.mjs /opt/mcp-bridge/run-gitlab.mjs

# Keep wrapper non-root. MCP APIs do not need local filesystem privileges.
RUN chown -R node:node /opt/sentry /opt/mcp-bridge
USER node
WORKDIR /opt/mcp-bridge
