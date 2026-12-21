
# Docker Hub images come through DOCKER_REGISTRY: docker.io by default, or a
# pull-through cache to avoid Docker Hub's rate limit.
ARG DOCKER_REGISTRY=docker.io

# gopls for the Go language server plugin, built static; go install checks the
# module against the Go checksum database.
FROM ${DOCKER_REGISTRY}/golang:1.27-bookworm AS gopls
ARG GOPLS_VERSION=v0.25.0
RUN CGO_ENABLED=0 GOBIN=/out go install "golang.org/x/tools/gopls@${GOPLS_VERSION}"

# Node 24: context-mode needs 24.15 or newer.
FROM ${DOCKER_REGISTRY}/node:24-bookworm-slim

ARG USER_NAME=developer
ARG HOST_UID=1000
ARG HOST_GID=1000
ARG CLAUDE_CODE_VERSION=latest
ARG KUBECTL_VERSION=v1.37.4
ARG HELM_VERSION=v4.3.3
ARG GOLANGCI_LINT_VERSION=2.16.0
ARG GH_VERSION=2.107.0
ARG CHROME_DEVTOOLS_MCP_VERSION=1.14.0
ARG TYPESCRIPT_LANGUAGE_SERVER_VERSION=6.1.0
ARG TYPESCRIPT_VERSION=6.0.3

ENV DEBIAN_FRONTEND=noninteractive \
    LANG=C.UTF-8 \
    LC_ALL=C.UTF-8 \
    TERM=xterm-256color \
    COLORTERM=truecolor \
    HOME=/home/${USER_NAME} \
    GOROOT=/opt/host-go \
    GOPATH=/home/${USER_NAME}/go \
    CGO_ENABLED=1 \
    PATH="/usr/local/bin:/opt/host-go/bin:/home/${USER_NAME}/go/bin:${PATH}"

# gcc/libc6-dev/pkg-config/make are the cgo toolchain: the mounted host Go SDK
# ships no C compiler, so any CGO_ENABLED=1 build (gopacket, go-sqlite3, the
# race detector) fails without them. libpcap-dev adds the headers and .so the
# pcap scanner links against. Installed rather than bind-mounted from the host:
# a mounted gcc still needs matching cpp, cc1, binutils, /usr/include and
# /usr/lib/<triplet>, which ties the image to one host distro.
RUN apt-get update && \
    apt-get install -y --no-install-recommends \
      bash \
      ca-certificates \
      curl \
      gcc \
      git \
      jq \
      less \
      libc6-dev \
      libpcap-dev \
      make \
      openssh-client \
      passwd \
      pkg-config \
      procps \
      python3 \
      ripgrep \
      tmux \
      ncurses-term \
      unzip \
      xz-utils && \
    rm -rf /var/lib/apt/lists/*

# Rename the existing 'node' account.
# Match host UID/GID so shared repository files remain accessible.
RUN set -eux; \
    if [ "$USER_NAME" != "node" ]; then \
      groupmod -n "$USER_NAME" node; \
      usermod -l "$USER_NAME" node; \
    fi; \
    if [ "$(id -g "$USER_NAME")" != "$HOST_GID" ]; then \
      groupmod -g "$HOST_GID" "$USER_NAME"; \
    fi; \
    if [ "$(id -u "$USER_NAME")" != "$HOST_UID" ]; then \
      usermod -u "$HOST_UID" "$USER_NAME"; \
    fi; \
    usermod -g "$USER_NAME" \
      -d "/home/$USER_NAME" -m "$USER_NAME"; \
    install -d -o "$USER_NAME" -g "$USER_NAME" \
      "/home/$USER_NAME/.claude" /home/$USER_NAME; \
    mkdir -p /etc/claude-code /opt/claude-stack

# Claude Code
RUN npm install -g \
    "@anthropic-ai/claude-code@${CLAUDE_CODE_VERSION}"

# kubectl. The kubeconfig arrives via the read-only ~/.kube bind mount, so only
# the client binary is missing. Pinned and checksum-verified against the
# upstream .sha256 so a tampered CDN response fails the build.
RUN set -eux; \
    arch="$(dpkg --print-architecture)"; \
    base="https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${arch}"; \
    curl -fsSL -o /tmp/kubectl "${base}/kubectl"; \
    curl -fsSL -o /tmp/kubectl.sha256 "${base}/kubectl.sha256"; \
    echo "$(cat /tmp/kubectl.sha256)  /tmp/kubectl" | sha256sum -c -; \
    install -o root -g root -m 0755 /tmp/kubectl /usr/local/bin/kubectl; \
    rm -f /tmp/kubectl /tmp/kubectl.sha256; \
    kubectl version --client

# helm, verified against the .sha256sum published next to the tarball.
RUN set -eux; \
    arch="$(dpkg --print-architecture)"; \
    tarball="helm-${HELM_VERSION}-linux-${arch}.tar.gz"; \
    cd /tmp; \
    curl -fsSL -o "$tarball" "https://get.helm.sh/${tarball}"; \
    curl -fsSL -o "$tarball.sha256sum" "https://get.helm.sh/${tarball}.sha256sum"; \
    sha256sum -c "$tarball.sha256sum"; \
    tar -xzf "$tarball" "linux-${arch}/helm"; \
    install -o root -g root -m 0755 "linux-${arch}/helm" /usr/local/bin/helm; \
    rm -rf "$tarball" "$tarball.sha256sum" "linux-${arch}"; \
    helm version

# golangci-lint, verified against the release checksums file. A prebuilt binary
# refuses modules whose go directive is newer than the Go it was built with, so
# bump this pin together with the host Go SDK.
RUN set -eux; \
    arch="$(dpkg --print-architecture)"; \
    name="golangci-lint-${GOLANGCI_LINT_VERSION}-linux-${arch}"; \
    base="https://github.com/golangci/golangci-lint/releases/download/v${GOLANGCI_LINT_VERSION}"; \
    cd /tmp; \
    curl -fsSL -o "$name.tar.gz" "${base}/$name.tar.gz"; \
    curl -fsSL "${base}/golangci-lint-${GOLANGCI_LINT_VERSION}-checksums.txt" \
      | grep " $name.tar.gz\$" | sha256sum -c -; \
    tar -xzf "$name.tar.gz" "$name/golangci-lint"; \
    install -o root -g root -m 0755 "$name/golangci-lint" /usr/local/bin/golangci-lint; \
    rm -rf "$name.tar.gz" "$name"; \
    golangci-lint version

# GitHub CLI (pull requests, issues, Actions), verified against the release
# checksums file. It signs in with GH_TOKEN or GITHUB_TOKEN, or gh auth login.
RUN set -eux; \
    arch="$(dpkg --print-architecture)"; \
    name="gh_${GH_VERSION}_linux_${arch}"; \
    base="https://github.com/cli/cli/releases/download/v${GH_VERSION}"; \
    cd /tmp; \
    curl -fsSL -o "$name.tar.gz" "${base}/$name.tar.gz"; \
    curl -fsSL "${base}/gh_${GH_VERSION}_checksums.txt" \
      | grep "  $name.tar.gz\$" | sha256sum -c -; \
    tar -xzf "$name.tar.gz" "$name/bin/gh"; \
    install -o root -g root -m 0755 "$name/bin/gh" /usr/local/bin/gh; \
    rm -rf "$name.tar.gz" "$name"; \
    gh --version

# Google Chrome stable plus a local chrome-devtools-mcp. Unlike the shared
# chrome-devtools-mcp service, this browser runs inside the agent and can reach
# dev servers on the agent's localhost. Chrome ships for amd64 only.
RUN set -eux; \
    [ "$(dpkg --print-architecture)" = amd64 ]; \
    install -d -m 0755 /etc/apt/keyrings; \
    curl -fsSL -o /etc/apt/keyrings/google-chrome.asc \
      https://dl.google.com/linux/linux_signing_key.pub; \
    echo 'deb [arch=amd64 signed-by=/etc/apt/keyrings/google-chrome.asc] https://dl.google.com/linux/chrome/deb/ stable main' \
      > /etc/apt/sources.list.d/google-chrome.list; \
    apt-get update; \
    apt-get install -y --no-install-recommends \
      google-chrome-stable fonts-liberation fonts-noto-color-emoji; \
    rm -rf /var/lib/apt/lists/*; \
    google-chrome --version
RUN npm install -g "chrome-devtools-mcp@${CHROME_DEVTOOLS_MCP_VERSION}"

# Docker CLI only (no daemon, no containerd), plus buildx and compose. With
# DOCKER_FOR_AGENTS=on it talks to docker-gate through DOCKER_HOST. Installed from
# Docker's apt repo, which is signed; the key lands under /etc/apt/keyrings.
RUN set -eux; \
    install -d -m 0755 /etc/apt/keyrings; \
    curl -fsSL -o /etc/apt/keyrings/docker.asc \
      https://download.docker.com/linux/debian/gpg; \
    chmod a+r /etc/apt/keyrings/docker.asc; \
    . /etc/os-release; \
    echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/debian ${VERSION_CODENAME} stable" \
      > /etc/apt/sources.list.d/docker.list; \
    apt-get update; \
    apt-get install -y --no-install-recommends \
      docker-ce-cli docker-buildx-plugin docker-compose-plugin; \
    rm -rf /var/lib/apt/lists/*; \
    docker --version

# The config the agents' docker reads (the wrapper sets DOCKER_CONFIG to it):
# root-owned and read-only, with no cli-plugins, aliases or credentials, so an
# agent can neither add a plugin or alias docker would run nor log in anywhere.
# The system plugins (buildx, compose) in /usr/libexec/docker/cli-plugins load
# as before.
RUN install -d -m 0755 /etc/docker-agent && \
    printf '{}\n' > /etc/docker-agent/config.json && \
    chmod 0444 /etc/docker-agent/config.json

# Existing stack configuration
COPY agents/tmux.conf /etc/tmux.conf
COPY agents/osc52.sh /usr/local/bin/stack-osc52
COPY agents/claude-identity.py /usr/local/bin/claude-identity
COPY agents/sync-skills.sh /usr/local/bin/sync-claude-skills
COPY agents/bootstrap.mjs /opt/claude-stack/bootstrap.mjs
COPY agents/agent-entrypoint.sh /usr/local/bin/agent-entrypoint
COPY agents/megalint.sh /usr/local/bin/megalint
COPY agents/profile.sh /etc/profile.d/10-claude-stack.sh
# phei, for its Claude Code hooks (`phei hook`); from the phei image.
COPY --from=phei /usr/local/bin/phei /usr/local/bin/phei
# Session inbox: hooks hand permission prompts, questions and idle sessions to
# the session-broker service; the relay pastes replies back into tmux.
COPY agents/inbox-hook.py /usr/local/bin/stack-inbox-hook
COPY agents/inbox-relay.py /usr/local/bin/stack-inbox-relay
COPY agents/turn-mcp.py /usr/local/bin/stack-turn-mcp
# Plugins, each repository pinned by commit, as local marketplaces under
# /opt/claude-plugins (agents/plugin-market.py keeps only the plugins named
# here); the entrypoint installs those STACK_PLUGINS names.
#   pstack (michael-denyer/pstack-claude, MIT): Lauren Tan's skill pack for Claude Code
#   stack-anthropic (anthropics/claude-plugins-official, Apache-2.0): the Go and
#     TypeScript language servers' plugins, and frontend-design
#   stack-anthropic-skills (anthropics/skills, Apache-2.0): skill-creator,
#     mcp-builder and claude-api as the plugin anthropic-skills
#   stack-context-mode (mksglu/context-mode v2.2.1, Elastic License 2.0):
#     context-mode, which keeps large command output out of the context
ARG PSTACK_REF=12c312016126ccb7243fb2e8103580ffbb1e0dde
ARG ANTHROPIC_PLUGINS_REF=669039194fe272fe458c3c112cb6441b6dcc25a2
ARG ANTHROPIC_SKILLS_REF=c82f95bc9d46711013adb11f692bcd915f559ce0
ARG CONTEXT_MODE_REF=99c5f38b622c918a9a2abfe8a263a2737623e21b
COPY agents/plugin-market.py /usr/local/lib/claude-stack/plugin-market.py
RUN set -eux; \
    market() { \
      repo=$1 ref=$2 dst=/opt/claude-plugins/$3; shift 3; \
      src=$(mktemp -d); \
      git -C "$src" init -q; \
      git -C "$src" fetch -q --depth 1 "https://github.com/$repo" "$ref"; \
      git -C "$src" checkout -q FETCH_HEAD; \
      python3 -I /usr/local/lib/claude-stack/plugin-market.py "$src" "$dst" "$ref" "$@"; \
      rm -rf "$src"; \
    }; \
    market michael-denyer/pstack-claude "$PSTACK_REF" pstack-claude pstack; \
    market anthropics/claude-plugins-official "$ANTHROPIC_PLUGINS_REF" stack-anthropic \
      gopls-lsp typescript-lsp frontend-design; \
    market anthropics/skills "$ANTHROPIC_SKILLS_REF" stack-anthropic-skills \
      anthropic-skills=skill-creator,mcp-builder,claude-api; \
    market mksglu/context-mode "$CONTEXT_MODE_REF" stack-context-mode context-mode; \
    chmod -R a+rX,go-w /opt/claude-plugins
# The language servers the LSP plugins start: gopls from the gopls stage above,
# typescript-language-server with a TypeScript for projects without their own.
COPY --from=gopls /out/gopls /usr/local/bin/gopls
RUN npm install -g \
    "typescript-language-server@${TYPESCRIPT_LANGUAGE_SERVER_VERSION}" \
    "typescript@${TYPESCRIPT_VERSION}"
COPY agents/managed-settings.json /etc/claude-code/managed-settings.json
COPY agents/managed-CLAUDE.md /etc/claude-code/CLAUDE.md
# The docker command Bash(docker:*) allows: it only talks to docker-gate. It
# comes before the real CLI (/usr/bin/docker) in PATH.
COPY agents/docker-wrapper.sh /usr/local/bin/docker
# Its docker compose checks, which it sources (root-owned, not executable).
COPY agents/docker-compose-check.sh /usr/local/lib/docker-agent/compose-check.sh
# The PreToolUse hook that makes docker compose (and odd docker spellings) ask.
COPY agents/docker-ask-hook.py /usr/local/bin/stack-docker-ask-hook

RUN chmod +x \
    /usr/local/bin/agent-entrypoint \
    /usr/local/bin/megalint \
    /usr/local/bin/claude-identity \
    /usr/local/bin/sync-claude-skills \
    /usr/local/bin/stack-inbox-hook \
    /usr/local/bin/stack-turn-mcp \
    /usr/local/bin/stack-inbox-relay \
    /usr/local/bin/stack-docker-ask-hook \
    /usr/local/bin/docker

# The root steps above (the global npm installs and others) leave .npm, .cache and .local
# in the home owned by root, and Docker fills a new home volume from it: npx and
# go build then fail with EACCES. Drop npm's build cache and hand the rest back.
RUN rm -rf "/home/${USER_NAME}/.npm" && \
    chown -R "${USER_NAME}:${USER_NAME}" "/home/${USER_NAME}"

USER ${USER_NAME}
WORKDIR "/home/$USER_NAME/src/repos"

ENTRYPOINT ["/usr/local/bin/agent-entrypoint"]
CMD ["sleep", "infinity"]
