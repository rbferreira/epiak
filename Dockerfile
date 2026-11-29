# Copyright The Epiak Authors
# SPDX-License-Identifier: Apache-2.0

# Epiak in a container (spec 029). Built from source:
#   docker build -t epiak .
#   docker build --build-arg VERSION=v0.1.0 -t epiak:v0.1.0 .
# The image carries the server and the agents of its own version (both architectures), so the
# install command a host runs is served from here, not downloaded from elsewhere.

# 1. The web interface.
FROM node:22-bookworm-slim AS ui
WORKDIR /src/web/app
COPY web/app/package.json web/app/package-lock.json ./
RUN npm ci --no-fund --no-audit
COPY web/app/ ./
RUN npm run build

# 2. The agents, their checksums embedded in the server, then the server (as `make release`).
FROM golang:1.27.4-bookworm AS build
RUN apt-get update && apt-get install -y --no-install-recommends libcap2-bin && rm -rf /var/lib/apt/lists/*
ARG VERSION=dev
ARG REVISION=unknown
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=ui /src/web/app/dist/ /src/internal/webui/dist/
ENV CGO_ENABLED=0 GOOS=linux
RUN set -e; \
    LDFLAGS="-s -w -X github.com/rbferreira/epiak/internal/version.Version=${VERSION} -X github.com/rbferreira/epiak/internal/version.Revision=${REVISION}"; \
    mkdir -p /out/agents /out/data; \
    for arch in amd64 arm64; do \
      GOARCH=$arch go build -trimpath -ldflags "$LDFLAGS" -o /out/agents/epiak-agent-linux-$arch ./cmd/epiak-agent; \
    done; \
    (cd /out/agents && sha256sum epiak-agent-linux-* > /src/internal/agentdist/checksums.txt); \
    GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags "$LDFLAGS" -o /out/epiak ./cmd/epiak; \
    setcap cap_net_raw=p /out/epiak

# 3. The runtime: no shell, no package manager, not root. The binary holds NET_RAW as permitted only
# (no effective bit): ping raises it when the runtime grants it, and a runtime that dropped it still
# starts the binary, which then pings through the sysctl of the compose file.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/epiak /usr/local/bin/epiak
COPY --from=build /out/agents/ /usr/share/epiak/agents/
COPY --from=build --chown=65532:65532 /out/data/ /var/lib/epiak/
ENV EPIAK_DATA_DIR=/var/lib/epiak \
    EPIAK_AGENTS_DIR=/usr/share/epiak/agents
VOLUME /var/lib/epiak
EXPOSE 8443
HEALTHCHECK --interval=30s --timeout=6s --start-period=30s --retries=3 CMD ["/usr/local/bin/epiak", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/epiak"]
