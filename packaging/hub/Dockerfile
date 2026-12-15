# syntax=docker/dockerfile:1
#
# The image of AgentBox's hub (hub/cmd/agentbox-hub): accounts, environments
# and, for a pool, the broker between a daemon and its runner pods. It carries
# the binary and nothing else: no shell, no package manager.
#
# Build from the repository root, for both architectures:
#   docker buildx build -f packaging/hub/Dockerfile \
#     --platform linux/amd64,linux/arm64 --build-arg VERSION=1.2.3 \
#     -t <registry>/agentbox-hub:1.2.3 .
#
# It serves plain HTTP on 0.0.0.0:8080 (put a TLS proxy or an Ingress in front,
# and give the hub its public address with AGENTBOX_HUB_URL), keeps its data in
# SQLite at /data/hub.db unless AGENTBOX_HUB_DB says otherwise (postgres://…),
# and runs as an unprivileged user. `agentbox-hub link` and its other
# subcommands work with `docker exec` / `kubectl exec`: the binary is the
# entrypoint.
#
# A second target, `server`, is the image of an AgentBox server: the same hub
# run with --agentbox, an AgentBox daemon in the hub's process whose agents
# are all on the hub's own pool and whose leads run their AI tools in this
# container. It is Debian rather than distroless, for git, ssh, Node and the
# AI tools; see the `server` stage below. The default target (no --target) is
# still the distroless hub, unchanged:
#   docker buildx build -f packaging/hub/Dockerfile --target server \
#     --platform linux/amd64,linux/arm64 --build-arg VERSION=1.2.3 \
#     -t <registry>/agentbox-hub:1.2.3-server .

ARG GO_VERSION=1.27.5
# The Node the app builds with: mise.toml's, the LTS.
ARG NODE_VERSION=lts

# ---- the hub, built natively and cross-compiled for the target ----
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-trixie AS build
ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
# The hub imports only hubapi, of this module (TestHubImportsOnlyHubapi), once
# -tags noagentbox leaves out --agentbox's daemon (agentbox_daemon.go), which
# imports internal/ and is the server target's alone.
COPY hub ./hub
COPY hubapi ./hubapi
# modernc.org/sqlite and pgx are pure Go: no cgo, so a static binary. /out/data
# is the default data directory: a volume mounted there keeps the database, and
# one that isn't is writable by the user below all the same. noagentbox leaves
# out the AgentBox server (agentbox_daemon.go), which needs the rest of the
# module this stage doesn't copy: the server image (below) has it.
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -tags noagentbox -ldflags "-s -w -X main.version=$VERSION" -o /out/agentbox-hub ./hub/cmd/agentbox-hub \
 && mkdir -p /out/data

# ---- the server's binaries: the hub, which then imports the daemon, and the
# agentbox CLI, which a lead's MCP server runs (`agentbox mcp`) ----
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-trixie AS build-server
ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -tags agentbox -ldflags "-s -w -X main.version=$VERSION" -o /out/agentbox-hub ./hub/cmd/agentbox-hub \
 && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X agentbox/internal/cli.version=$VERSION -X agentbox/internal/daemon.Version=$VERSION" \
      -o /out/agentbox ./cmd/agentbox

# ---- the app for a browser (desktop/out/web), which the server serves at its
# root with --web: the desktop app's renderer, built once for every platform ----
FROM --platform=$BUILDPLATFORM node:${NODE_VERSION}-trixie-slim AS web
WORKDIR /src/desktop
# The renderer only: no Electron binary to download.
ENV ELECTRON_SKIP_BINARY_DOWNLOAD=1
COPY desktop/package.json desktop/package-lock.json ./
RUN npm ci --no-audit --no-fund --loglevel=error
# What's new renders the repository's CHANGELOG.md (scripts/release-notes.mjs).
COPY CHANGELOG.md /src/CHANGELOG.md
COPY desktop ./
RUN npm run build && test -f out/web/index.html

# ---- the AgentBox server image (--target server) ----
#
# The hub with an AgentBox daemon in it (--agentbox --agentbox-data
# /var/lib/agentbox, the chart's server.enabled). Its leads run here, so the
# image has git, openssh-client, Node and the AI tools tools.txt pins for
# them: Codex and its ACP adapter, and gh, are installed system-wide by mise
# (/usr/local/share/mise/installs); Claude Code and its ACP adapter may not be
# redistributed (internal/image/published.go `unpublished`), so
# server-entrypoint.sh installs them on the data volume the first time the
# container starts, from Anthropic's and npm's registries, at the versions
# tools.txt pins, and finds them there afterwards. A lead takes what is on
# the PATH at the pinned version (internal/agent pinnedOnPath,
# internal/codex), rather than installing its own copy. It also serves the
# app at its root (--web), built in the `web` stage.
#
# Runs as the same unprivileged user as the hub image (65532), with HOME on
# the data volume (/var/lib/agentbox/home): the tools' logins and settings
# (~/.claude, ~/.codex, ~/.config/gh) outlive the pod. AGENTBOX_FRONT_END=host:
# the agentbox CLI runs here, not as the front end of a VM it would look for.
FROM debian:trixie-slim AS server

ARG MISE_VERSION=v2026.11.12
ENV DEBIAN_FRONTEND=noninteractive \
    LANG=C.UTF-8 \
    HOME=/var/lib/agentbox/home \
    MISE_GLOBAL_CONFIG_FILE=/etc/mise/config.toml \
    MISE_SYSTEM_DATA_DIR=/usr/local/share/mise \
    MISE_YES=1 \
    AGENTBOX_TOOLS_TXT=/usr/local/share/agentbox/tools.txt \
    AGENTBOX_FRONT_END=host \
    PATH=/var/lib/agentbox/home/.local/bin:/var/lib/agentbox/home/.local/share/mise/shims:/usr/local/share/mise/shims:/usr/local/bin:/usr/local/sbin:/usr/sbin:/usr/bin:/sbin:/bin

SHELL ["/bin/bash", "-o", "pipefail", "-c"]

# hadolint ignore=DL3008
RUN apt-get update -q \
 && apt-get install -y -q --no-install-recommends \
      ca-certificates curl git openssh-client tini tzdata procps less jq ripgrep xz-utils unzip \
 && rm -rf /var/lib/apt/lists/*

RUN curl -fsSL --retry 3 https://mise.run | MISE_VERSION=$MISE_VERSION MISE_INSTALL_PATH=/usr/local/bin/mise sh \
 && mkdir -p /etc/mise

# The global config names every tool the leads use, at tools.txt's versions:
# the ones installed here, system-wide, and the ones server-entrypoint.sh adds
# to the user's own mise directory on the volume. Keep SERVER_TOOLS equal to
# the two lists of server-entrypoint.sh (baked here, STARTUP_TOOLS there).
COPY internal/image/tools.txt /usr/local/share/agentbox/tools.txt
ARG SERVER_TOOLS="node gh codex npm:@agentclientprotocol/codex-acp"
ARG STARTUP_TOOLS="claude npm:@agentclientprotocol/claude-agent-acp"
# hadolint ignore=SC2086
RUN pick() { for n in "$@"; do \
        s=$(awk -v n="$n" '!/^[[:space:]]*(#|$)/ && $1=="-" && index($2, n "@")==1 {print $2; exit}' "$AGENTBOX_TOOLS_TXT"); \
        [ -n "$s" ] || { echo "$n is not pinned in tools.txt" >&2; return 1; }; echo "$s"; done; } \
 && baked=$(pick $SERVER_TOOLS) && startup=$(pick $STARTUP_TOOLS) \
 && { echo '[tools]'; for s in $baked $startup; do echo "\"${s%@*}\" = \"${s##*@}\""; done; } >/etc/mise/config.toml \
 && cat /etc/mise/config.toml \
 && export HOME=/root MISE_DATA_DIR=/tmp/mise \
 && mise install --system "$(grep '^node@' <<<"$baked")" \
 && mise install --system $(grep -v '^node@' <<<"$baked") \
 && rm -rf /tmp/mise /root/.cache /root/.local /root/.npm \
 && chmod -R a+rX /usr/local/share/mise /etc/mise

# The unprivileged user, as in the hub image (65532), with its home on the
# data volume; the directories exist in the image too, so the container also
# runs with no volume (and loses its state when it goes).
RUN groupadd -g 65532 agentbox \
 && useradd -u 65532 -g 65532 -d /var/lib/agentbox/home -M -s /bin/bash agentbox \
 && install -d -o 65532 -g 65532 /var/lib/agentbox /var/lib/agentbox/home /data

COPY --from=build-server /out/agentbox-hub /usr/local/bin/agentbox-hub
# Where the hub image has it: `kubectl exec … -- /agentbox-hub link` works on both.
RUN ln -s /usr/local/bin/agentbox-hub /agentbox-hub
COPY --from=build-server /out/agentbox /usr/local/bin/agentbox
COPY --chmod=0755 packaging/hub/server-entrypoint.sh /usr/local/bin/agentbox-server-entrypoint
# The app, served at the hub's root (the CMD's --web).
COPY --from=web /src/desktop/out/web /usr/local/share/agentbox/web

USER 65532:65532
# There is no VM here, so no `agentbox` in this image is a front end for one:
# a lead's `agentbox mcp` runs in a HOME with no state.db, which hostvm.Front
# would otherwise take for a front end ("the Linux VM isn't set up").
ENV AGENTBOX_FRONT_END=host
# Not HOME: on a fresh volume mounted at /var/lib/agentbox, the runtime would
# make a missing working directory as root, and HOME must be the user's.
# server-entrypoint.sh makes HOME and changes into it.
WORKDIR /var/lib/agentbox
# Quick proof, as the user, that the baked tools run. HOME goes afterwards:
# server-entrypoint.sh makes it, as the user, on the volume or not.
RUN node --version && gh --version | head -n 1 && codex --version && command -v codex-acp \
 && git --version && ssh -V && agentbox version \
 && rm -rf "$HOME"

ENV AGENTBOX_HUB_DB=sqlite:/data/hub.db
EXPOSE 8080
VOLUME ["/var/lib/agentbox"]
# tini reaps what the leads' tools leave behind (git, node, ssh).
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/agentbox-server-entrypoint"]
CMD ["--listen", "0.0.0.0:8080", "--agentbox", "--agentbox-data", "/var/lib/agentbox", "--web", "/usr/local/share/agentbox/web"]

# ---- the hub image: CA certificates, tzdata, the unprivileged user (65532) ----
# Last, so it is what a build with no --target makes.
FROM gcr.io/distroless/static-debian13:nonroot AS hub
COPY --from=build /out/agentbox-hub /agentbox-hub
COPY --from=build --chown=65532:65532 /out/data /data
ENV AGENTBOX_HUB_DB=sqlite:/data/hub.db
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/agentbox-hub"]
CMD ["--listen", "0.0.0.0:8080"]
