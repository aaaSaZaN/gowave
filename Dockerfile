# syntax=docker/dockerfile:1

# Stage 1: Build frontend
# Frontend output is architecture-independent: build it once, natively.
ARG BUN_VERSION=1.4.5
FROM --platform=$BUILDPLATFORM docker.io/oven/bun:${BUN_VERSION}-alpine AS frontend

WORKDIR /src
RUN apk add --no-cache just
COPY justfile ./
COPY frontend/package.json frontend/bun.lock ./frontend/
COPY frontend/patches/ ./frontend/patches/
RUN just install

COPY frontend/ ./frontend/
ARG TELEGRAM_CHAT_URL=https://telegram.org
ENV TELEGRAM_CHAT_URL=${TELEGRAM_CHAT_URL}
# The Xray validator runtime is fetched (hash-pinned) and shipped precompressed.
RUN just build-frontend-release

# Stage 2: Build Go backend (same entrypoint and version flag as release.yml).
# Cross-compile natively instead of running the compiler under QEMU.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS backend

ARG VERSION=dev
# CHANNEL=dev marks builds of the dev channel (Docker tag "dev"); see dev.yml.
ARG CHANNEL=stable
ARG COMMIT_SHA=
ARG TARGETOS TARGETARCH
WORKDIR /src

COPY backend/go.mod backend/go.sum ./
RUN go mod download

COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags="-s -w -X gowave/internal/system.AppVersion=${VERSION} -X gowave/internal/system.Channel=${CHANNEL} -X gowave/internal/system.CommitSha=${COMMIT_SHA}" \
    -o /out/gowave ./cmd/server

# Stage 3: Minimal runtime
FROM alpine:3.25 AS final

RUN apk upgrade --no-cache \
    && apk add --no-cache ca-certificates tzdata \
    && addgroup -S -g 10001 gowave \
    && adduser -S -D -H -u 10001 -G gowave gowave

WORKDIR /app

COPY --from=backend /out/gowave /app/gowave
# `docker exec -it gowave cli` (or `rescue`) opens the rescue menu.
RUN printf '#!/bin/sh\nexec /app/gowave rescue "$@"\n' > /usr/local/bin/cli \
    && chmod 755 /usr/local/bin/cli \
    && ln -s cli /usr/local/bin/rescue
COPY --from=frontend /src/frontend/dist /app/frontend/dist

ENV APP_HOST=0.0.0.0 \
    APP_PORT=3000 \
    METRICS_PORT=3001 \
    IN_DOCKER=true \
    TZ=UTC

EXPOSE 3000 3001

USER 10001:10001

ENTRYPOINT ["/app/gowave"]
