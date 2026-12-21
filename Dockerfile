# syntax=docker/dockerfile:1

# Stage 1: build the embedded React/Vite SPA with Node 22 + pnpm.
FROM --platform=$BUILDPLATFORM node:22-bookworm-slim AS web-builder
RUN npm install -g --no-fund --no-audit pnpm@9.15.5
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml ./
COPY web/patches/ ./patches/
RUN --mount=type=cache,id=pnpm-store,target=/root/.local/share/pnpm/store pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm run build

# Stage 2: compile the static CGO-free Go server with embedded web assets.
FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS go-builder
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=unknown
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY migrations/ ./migrations/
COPY plugins/ ./plugins/
COPY web/embed.go ./web/embed.go
COPY --from=web-builder /src/web/dist ./web/dist
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
      -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.buildTime=${BUILD_TIME}" \
      -o /out/relaymux ./cmd/server

FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS updater-builder
ARG TARGETOS=linux
ARG TARGETARCH=amd64
WORKDIR /src
COPY go.mod go.sum ./
COPY cmd/updater/ ./cmd/updater/
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags '-s -w' -o /out/updater ./cmd/updater

FROM scratch AS updater
COPY --from=updater-builder /out/updater /usr/local/bin/relaymux-updater
USER 0:0
EXPOSE 8090
ENTRYPOINT ["/usr/local/bin/relaymux-updater"]

# Stage 3: minimal non-root runtime with CA certs, tzdata and /data volume.
FROM debian:bookworm-slim AS runtime
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=unknown
LABEL org.opencontainers.image.title="RelayMux" \
      org.opencontainers.image.description="Model-first, white-label-ready AI gateway" \
      org.opencontainers.image.source="https://github.com/RelayMux/relaymux" \
      org.opencontainers.image.licenses="AGPL-3.0-only" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.created="${BUILD_TIME}"
RUN apt-get update \
    && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends ca-certificates tzdata \
    && rm -rf /var/lib/apt/lists/* /tmp/* /var/tmp/* \
    && groupadd --gid 65532 --system nonroot \
    && useradd --uid 65532 --gid 65532 --system --home-dir /data --no-create-home --shell /usr/sbin/nologin nonroot \
    && mkdir -p /data \
    && chown 65532:65532 /data \
    && chmod 0750 /data
COPY --link --from=go-builder --chmod=0755 /out/relaymux /usr/local/bin/relaymux
ENV RELAYMUX_ENV=production \
    RELAYMUX_ADDR=:8080 \
    RELAYMUX_DB_DRIVER=sqlite \
    RELAYMUX_DB_DSN=/data/relaymux.db
WORKDIR /data
USER 65532:65532
VOLUME ["/data"]
EXPOSE 8080
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/usr/local/bin/relaymux", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/relaymux"]
CMD ["serve"]
