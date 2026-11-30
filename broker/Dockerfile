# Docker Hub images come through DOCKER_REGISTRY: docker.io by default, or a
# pull-through cache to avoid Docker Hub's rate limit.
ARG DOCKER_REGISTRY=docker.io

# The web UI is built here, not committed: broker/web/ is build output.
FROM ${DOCKER_REGISTRY}/node:22-bookworm-slim AS web
WORKDIR /src/broker/webui
COPY broker/webui/package.json broker/webui/package-lock.json ./
RUN npm ci --no-audit --no-fund --legacy-peer-deps
COPY broker/webui ./
RUN npm run build

FROM ${DOCKER_REGISTRY}/golang:1.26-alpine AS build
WORKDIR /src
COPY broker/go.mod broker/go.sum ./
RUN go mod download
COPY broker/*.go ./
COPY --from=web /src/broker/web ./web
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /session-broker .
# BROKER_STATE_DIR, owned by nonroot so a new named volume mounted there is too.
RUN mkdir -p /rootfs/var/lib/session-broker && chmod 0700 /rootfs/var/lib/session-broker

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /session-broker /session-broker
COPY --from=build --chown=65532:65532 /rootfs/var/lib/ /var/lib/
USER nonroot
EXPOSE 8790 8791
ENTRYPOINT ["/session-broker"]
