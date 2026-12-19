# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM node:22-bookworm-slim AS frontend-builder
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-fund --no-audit
COPY frontend/index.html frontend/tsconfig.json frontend/vite.config.js ./
COPY frontend/src ./src
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26-bookworm AS go-builder
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG RELEASE_VERSION=dev
ENV GOTOOLCHAIN=auto
WORKDIR /src
COPY go.mod go.sum ./
COPY third_party ./third_party
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY pkg ./pkg
RUN mkdir -p /out \
    && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w -X hyperrelay/internal/master/service.BuildVersion=${RELEASE_VERSION}" -o /out/master ./cmd/master \
    && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/node_linux_amd64 ./cmd/node \
    && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o /out/node_linux_arm64 ./cmd/node

FROM debian:bookworm-slim
ENV TZ=Asia/Shanghai
WORKDIR /app

RUN apt-get update -qq \
    && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends ca-certificates curl openssl tzdata \
    && rm -rf /var/lib/apt/lists/*

COPY --from=go-builder /out/master /app/master
COPY public /app/public
COPY --from=frontend-builder /src/frontend/dist /app/public/console
COPY docs/manual/site /app/public/docs
COPY --from=go-builder /out/node_linux_amd64 /app/public/download/node_linux_amd64
COPY --from=go-builder /out/node_linux_arm64 /app/public/download/node_linux_arm64
COPY scripts/release/offline.sh /app/offline.sh
COPY scripts/release/docker-entrypoint.sh /app/entrypoint.sh

RUN chmod 0755 /app/master /app/offline.sh /app/entrypoint.sh \
    /app/public/download/hyperrelay-install.sh \
    /app/public/download/node_linux_amd64 \
    /app/public/download/node_linux_arm64 \
    && mkdir -p /app/data /etc/hyperrelay

EXPOSE 18888
VOLUME ["/app/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
    CMD curl -fsSk https://127.0.0.1:18888/api/v1/system/info >/dev/null 2>&1 || curl -fsS http://127.0.0.1:18888/api/v1/system/info >/dev/null || exit 1

ENTRYPOINT ["/app/entrypoint.sh"]
