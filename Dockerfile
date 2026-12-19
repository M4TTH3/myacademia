# syntax=docker/dockerfile:1

ARG GO_VERSION=1.27
ARG ALPINE_VERSION=3.25
ARG NODE_VERSION=26

# ---- build the frontend (web/ into web/dist), the same for every platform ----
FROM --platform=$BUILDPLATFORM node:${NODE_VERSION}-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --ignore-scripts
COPY web/ ./
RUN npm run check && npm run build

# ---- build the server (pure Go, cross-compiled for the target) ----
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/academia ./cmd/academia

# ---- fetch jj (static musl build), pinned and checksummed ----
FROM alpine:${ALPINE_VERSION} AS jj
ARG JJ_VERSION=0.48.0
ARG JJ_SHA256_X86_64=8b9f6a597d9c06a6e12cc4462438ce0b19c8bf493344423f8d66a099601ffd2e
ARG JJ_SHA256_AARCH64=70e76772b37f5ef6bab8f896958b9bff9c9ace880b7219f7ca22a31887603dd9
ARG TARGETARCH
RUN set -eu; \
    case "${TARGETARCH:-$(uname -m)}" in \
      amd64|x86_64)  arch=x86_64;  sum="$JJ_SHA256_X86_64" ;; \
      arm64|aarch64) arch=aarch64; sum="$JJ_SHA256_AARCH64" ;; \
      *) echo "no jj build for ${TARGETARCH:-$(uname -m)}" >&2; exit 1 ;; \
    esac; \
    wget -qO /tmp/jj.tar.gz "https://github.com/jj-vcs/jj/releases/download/v${JJ_VERSION}/jj-v${JJ_VERSION}-${arch}-unknown-linux-musl.tar.gz"; \
    echo "${sum}  /tmp/jj.tar.gz" | sha256sum -c -; \
    mkdir /tmp/jj; tar -xzf /tmp/jj.tar.gz -C /tmp/jj; \
    install -m 0755 "$(find /tmp/jj -type f -name jj | head -n 1)" /usr/local/bin/jj; \
    /usr/local/bin/jj --version

# ---- final image ----
FROM alpine:${ALPINE_VERSION}
# poppler-utils reads slide pages for the Claude tools (milestone 4).
RUN apk add --no-cache ca-certificates tzdata poppler-utils \
 && addgroup -S -g 10001 academia \
 && adduser -S -D -H -u 10001 -G academia academia \
 && mkdir -p /data \
 && chown academia:academia /data
COPY --from=jj /usr/local/bin/jj /usr/local/bin/jj
COPY --from=build /out/academia /usr/local/bin/academia
COPY --from=web /web/dist /app/web

USER academia
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=60s --timeout=5s --start-period=10s \
  CMD wget -qO /dev/null http://127.0.0.1:8080/api/health || exit 1
# ACADEMIA_USERNAME and ACADEMIA_PASSWORD come from the environment.
# Extra flags (for example -trusted-proxies) can be appended as the command.
ENTRYPOINT ["academia", "-listen", ":8080", "-data", "/data", "-frontend", "/app/web"]
