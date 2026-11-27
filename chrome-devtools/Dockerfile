FROM node:22-bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
      chromium ca-certificates fonts-liberation fonts-noto-color-emoji && \
    rm -rf /var/lib/apt/lists/*
RUN npm install -g supergateway@4.2.0 chrome-devtools-mcp
USER node
WORKDIR /home/node
