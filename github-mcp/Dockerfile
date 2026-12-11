# GitHub's official MCP server in its own container. It runs in stdio mode behind
# supergateway (authenticated streamable HTTP on :8000, like gitlab-mcp), so the
# GitHub token lives only in this container and never enters an agent.
ARG DOCKER_REGISTRY=docker.io
FROM ghcr.io/github/github-mcp-server:v2.3.0@sha256:f8ee4dedc7d5c8cb32854ab91cc92a31c55a8a5510708cf8742e9f9427588ca6 AS github-mcp

FROM ${DOCKER_REGISTRY}/node:22-bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && \
    rm -rf /var/lib/apt/lists/*
RUN npm install -g supergateway@4.2.0
# A static Go binary.
COPY --from=github-mcp /server/github-mcp-server /usr/local/bin/github-mcp-server
USER node
WORKDIR /tmp
