# Docker Hub images come through DOCKER_REGISTRY (a pull-through cache, default
# docker.autonubil.net; docker.io for Docker Hub itself) to avoid its rate limit.
ARG DOCKER_REGISTRY=docker.autonubil.net
FROM ${DOCKER_REGISTRY}/node:22-bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
      chromium ca-certificates fonts-liberation fonts-noto-color-emoji && \
    rm -rf /var/lib/apt/lists/*
RUN npm install -g supergateway@4.2.0 chrome-devtools-mcp
USER node
WORKDIR /home/node
