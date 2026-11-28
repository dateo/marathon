# GitHub's official MCP server in its own container. It runs in stdio mode behind
# supergateway (authenticated streamable HTTP on :8000, like gitlab-mcp), so the
# GitHub token lives only in this container and never enters an agent.
ARG DOCKER_REGISTRY=docker.autonubil.net
FROM ghcr.io/github/github-mcp-server:v2.1.0@sha256:f6056fc10bfffcc8c81a6417a2e9ca12808647e8dd6049642a4feaadee0e0f8a AS github-mcp

FROM ${DOCKER_REGISTRY}/node:22-bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && \
    rm -rf /var/lib/apt/lists/*
RUN npm install -g supergateway@4.2.0
# A static Go binary.
COPY --from=github-mcp /server/github-mcp-server /usr/local/bin/github-mcp-server
USER node
WORKDIR /tmp
