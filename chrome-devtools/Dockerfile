# Docker Hub images come through DOCKER_REGISTRY: docker.io by default, or a
# pull-through cache to avoid Docker Hub's rate limit.
ARG DOCKER_REGISTRY=docker.io
FROM ${DOCKER_REGISTRY}/node:22-bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
      chromium ca-certificates fonts-liberation fonts-noto-color-emoji && \
    rm -rf /var/lib/apt/lists/*
# The same chrome-devtools-mcp as the agents' own (agents/Dockerfile): keep
# the two versions equal.
ARG CHROME_DEVTOOLS_MCP_VERSION=1.14.0
RUN npm install -g supergateway@4.2.0 "chrome-devtools-mcp@${CHROME_DEVTOOLS_MCP_VERSION}"
USER node
WORKDIR /home/node
