# syntax=docker/dockerfile:1
#
# The image of AgentBox's pool runner: a Kubernetes pod that runs
# `agentbox runner`, in which an AI coding agent works (terminal, git, tests,
# a headless Chromium, a virtual X display with a VNC server, ffmpeg).
#
# Build from the repository root, for both architectures:
#   docker buildx build -f packaging/runner/Dockerfile \
#     --platform linux/amd64,linux/arm64 -t <registry>/agentbox-runner:<tag> .
#
# It follows the published agents' base image (internal/image): Debian 13, the
# apt packages of system.sh and the tools tools.txt pins. Those scripts can't
# run in a Dockerfile (they set up systemd, Docker, sudoers, fstab), so the
# package list below is a copy: KEEP IT IN STEP with system.sh's "Base
# packages", "Browser and media" and Mesa steps. The tools are not copied:
# tools.txt itself goes into the build and is read here.
#
# Claude Code, its ACP adapter, Cursor's SDK and Copilot CLI are never baked in
# (internal/image/published.go `unpublished`: we may not redistribute them).
# entrypoint.sh installs them when the pod starts, at the versions tools.txt pins.

ARG GO_VERSION=1.27.5

# ---- the agentbox binary, built natively and cross-compiled for the target ----
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-trixie AS gobuild
ARG TARGETOS=linux
ARG TARGETARCH
# The version the runner tells the hub it is (release-build.sh stamps the same
# two variables); the Pool images workflow passes the release's or nightly's.
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X agentbox/internal/cli.version=$VERSION -X agentbox/internal/daemon.Version=$VERSION" \
      -o /out/agentbox ./cmd/agentbox

# ---- the runner image ----
FROM debian:trixie-slim

ARG MISE_VERSION=v2026.11.12
ENV DEBIAN_FRONTEND=noninteractive \
    LANG=C.UTF-8 \
    MISE_DATA_DIR=/opt/mise \
    MISE_GLOBAL_CONFIG_FILE=/etc/mise/config.toml \
    MISE_YES=1 \
    MISE_CACHE_DIR=/var/cache/mise \
    PATH=/opt/mise/shims:/usr/local/bin:/usr/local/sbin:/usr/sbin:/usr/bin:/sbin:/bin

SHELL ["/bin/bash", "-o", "pipefail", "-c"]

# system.sh: Base packages, minus nothing; the Browser and media step; Mesa.
# Left out on purpose: openssh-server and Incus. Docker is its own step below.
# hadolint ignore=DL3008
RUN apt-get update -q \
 && apt-get install -y -q --no-install-recommends \
      ca-certificates curl wget gnupg git tmux sudo build-essential jq ripgrep unzip xz-utils \
      procps tini iproute2 iputils-ping less nano python3 python3-venv openssh-client \
      libarchive-tools \
      tigervnc-standalone-server chromium \
      openbox tint2 pcmanfm xfce4-terminal xdotool x11-utils x11-xserver-utils \
      xwallpaper adwaita-icon-theme librsvg2-common fonts-liberation fonts-dejavu-core fonts-noto-color-emoji ffmpeg \
      mesa-va-drivers mesa-vulkan-drivers libgl1-mesa-dri libegl-mesa0 vainfo vulkan-tools mesa-utils \
 && rm -rf /var/lib/apt/lists/*

# Docker Engine, the compose plugin and buildx, from Docker's apt repository
# as system.sh installs them, but pinned (the repository serves the same
# versions for amd64 and arm64). All Apache-2.0; sources in packaging/runner/
# README.md. Installed always, started only when the pod is privileged and
# AGENTBOX_RUNNER_DOCKER=1 (entrypoint.sh): the chart's runner.docker.enabled.
# The agent's user, which the runner adds later with useradd, joins the docker
# group through useradd's GROUPS default, as system.sh's usermod does locally.
# e2fsprogs (mkfs.ext4) and fuse-overlayfs are for Kata pods, where
# /var/lib/docker is on virtio-fs: entrypoint.sh's prepare_docker_storage.
# cryptsetup-bin (and mkfs.ext4) is for agentbox runner-disk, where the disk's
# own filesystem has no fscrypt.
ARG DOCKER_VERSION=5:29.10.1-1~debian.13~trixie
ARG CONTAINERD_VERSION=2.4.2-4~debian.13~trixie
ARG COMPOSE_VERSION=5.8.1-1~debian.13~trixie
ARG BUILDX_VERSION=0.39.1-1~debian.13~trixie
RUN install -m 0755 -d /etc/apt/keyrings \
 && curl -fsSL --retry 3 https://download.docker.com/linux/debian/gpg -o /etc/apt/keyrings/docker.asc \
 && echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/debian $(. /etc/os-release && echo "$VERSION_CODENAME") stable" \
      >/etc/apt/sources.list.d/docker.list \
 && apt-get update -q \
 && apt-get install -y -q --no-install-recommends \
      docker-ce="$DOCKER_VERSION" docker-ce-cli="$DOCKER_VERSION" containerd.io="$CONTAINERD_VERSION" \
      docker-compose-plugin="$COMPOSE_VERSION" docker-buildx-plugin="$BUILDX_VERSION" \
      iptables e2fsprogs fuse-overlayfs cryptsetup-bin \
 && rm -rf /var/lib/apt/lists/* \
 && getent group docker >/dev/null \
 && echo 'GROUPS=docker' >>/etc/default/useradd \
 && docker --version && docker compose version && docker buildx version

# mise, pinned, with its tools in /opt/mise for every user: the runner runs
# commands as an agent user it creates later, so nothing lives under /root.
RUN curl -fsSL --retry 3 https://mise.run | MISE_VERSION=$MISE_VERSION MISE_INSTALL_PATH=/usr/local/bin/mise sh \
 && mkdir -p /etc/mise /opt/mise /var/cache/mise

# The pinned tools. tools.txt lists one a line (component, mise spec, check
# command). Here: every image's tools ("-") and Codex and OpenCode, minus the
# ones entrypoint.sh installs at start. Keep this list of names equal to
# `unpublished` in internal/image/published.go and to entrypoint.sh's.
COPY internal/image/tools.txt /usr/local/share/agentbox/tools.txt
# hadolint ignore=SC2086
RUN specs=$(awk '!/^[[:space:]]*(#|$)/ && ($1=="-" || $1=="codex" || $1=="opencode") {print $2}' /usr/local/share/agentbox/tools.txt \
      | grep -vxE 'claude@.*|npm:@agentclientprotocol/claude-agent-acp@.*|npm:@cursor/sdk@.*|npm:@github/copilot@.*') \
 && echo "installing: $specs" \
 && mise use -g $specs \
 && mise prune --yes \
 && chmod -R a+rwX /opt/mise && chmod -R a+rX /etc/mise \
 && chmod -R a+rwX /var/cache/mise

# Quick proof that the main tools run (tools.txt's own checks run as a user).
RUN go version && node --version && pnpm --version && gh --version | head -n 1 \
 && playwright-mcp --version && chromium --version

COPY --from=gobuild /out/agentbox /usr/local/bin/agentbox
# The agent's user, which the runner adds with useradd -m, runs every command
# in a login shell (runuser -l), which drops the ENV above: it finds the tools
# through its own mise data directory, a link to /opt/mise that /etc/skel
# gives it (and the path the daemon expects, ~/.local/share/mise/shims), and
# its PATH and the credentials AgentBox writes from profile.d, as the agents'
# base image does (internal/image/system.sh). /opt/mise is writable by it
# (the pod is one agent's) for a tool it installs itself, like an ACP adapter
# tools.txt moved on.
RUN install -d /etc/skel/.local/share \
 && ln -s /opt/mise /etc/skel/.local/share/mise \
 && printf '%s\n' \
      'export LANG=C.UTF-8' \
      'export PATH="$HOME/.local/bin:$HOME/.local/share/mise/shims:$PATH"' \
      '# Credentials AgentBox writes when it sets the agent up.' \
      'if [ -f "$HOME/.config/agentbox/env" ]; then . "$HOME/.config/agentbox/env"; fi' \
      >/etc/profile.d/agentbox.sh

COPY packaging/runner/entrypoint.sh /usr/local/bin/agentbox-runner-entrypoint
RUN chmod 0755 /usr/local/bin/agentbox-runner-entrypoint \
 && install -d -m 0700 /run/agentbox/secrets \
 && install -d -m 0755 /workspace

WORKDIR /workspace
# tini is PID 1: it reaps the orphans of everything the agent runs (git, esbuild,
# dd, xargs...), which `agentbox runner` as PID 1 would leave as zombies, and
# forwards SIGTERM to the entrypoint, which execs `agentbox runner` (its WIP
# push on SIGTERM). No -g: the signal goes to that one process, not to the
# whole group, so the agent's processes aren't killed before the push.
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/agentbox-runner-entrypoint"]
