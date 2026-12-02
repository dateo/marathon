# qemu-mcp: QEMU VMs for the agents as MCP tools (qemu-mcp/main.go).
# Docker Hub images come through DOCKER_REGISTRY: docker.io by default, or a
# pull-through cache to avoid Docker Hub's rate limit.
ARG DOCKER_REGISTRY=docker.io

FROM ${DOCKER_REGISTRY}/golang:1.26-alpine AS build
WORKDIR /src
COPY qemu-mcp/go.mod qemu-mcp/go.sum ./
RUN go mod download
COPY qemu-mcp/*.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /qemu-mcp .

# QEMU for x86-64 guests, qemu-img, and OVMF (UEFI without Secure Boot:
# /usr/share/OVMF/OVMF_CODE_4M.fd and OVMF_VARS_4M.fd).
FROM ${DOCKER_REGISTRY}/debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
      qemu-system-x86 qemu-utils ovmf ca-certificates && \
    rm -rf /var/lib/apt/lists/*
COPY --from=build /qemu-mcp /usr/local/bin/qemu-mcp
# Runs as the host user (compose.yaml), so disks it makes in the shared
# repositories belong to the user; /dev/kvm comes with the kvm group.
ENV QEMU_STATE_DIR=/tmp/qemu-mcp HOME=/tmp
EXPOSE 8000
ENTRYPOINT ["/usr/local/bin/qemu-mcp"]
