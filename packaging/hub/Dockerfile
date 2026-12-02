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

ARG GO_VERSION=1.27.4

# ---- the hub, built natively and cross-compiled for the target ----
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-trixie AS build
ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
# The hub imports only hubapi, of this module (TestHubImportsOnlyHubapi).
COPY hub ./hub
COPY hubapi ./hubapi
# modernc.org/sqlite and pgx are pure Go: no cgo, so a static binary. /out/data
# is the default data directory: a volume mounted there keeps the database, and
# one that isn't is writable by the user below all the same.
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/agentbox-hub ./hub/cmd/agentbox-hub \
 && mkdir -p /out/data

# ---- the hub image: CA certificates, tzdata, the unprivileged user (65532) ----
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/agentbox-hub /agentbox-hub
COPY --from=build --chown=65532:65532 /out/data /data
ENV AGENTBOX_HUB_DB=sqlite:/data/hub.db
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/agentbox-hub"]
CMD ["--listen", "0.0.0.0:8080"]
