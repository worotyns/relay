# syntax=docker/dockerfile:1

# Relay production image: Vite build -> static Go binary -> Alpine runtime
# with Litestream v0.5.9. The frontend is embedded with //go:embed all:dist.

FROM node:24-alpine AS web
WORKDIR /src/web
ENV CI=true
COPY web/package.json web/package-lock.json* ./
RUN if [ -f package-lock.json ]; then npm ci; else npm install; fi
COPY web/ ./
RUN npm run build

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
ARG VERSION=0.3.0-dev
ARG COMMIT=unknown
ARG BUILD_DATE=
RUN mkdir -p /out; \
    build_date="${BUILD_DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"; \
    CGO_ENABLED=0 go build -trimpath \
      -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.buildDate=${build_date}" \
      -o /out/relay ./cmd/relay

FROM alpine:3.22 AS runtime
ARG TARGETARCH
ARG LITESTREAM_VERSION=0.5.9

RUN apk add --no-cache ca-certificates wget su-exec

# Pin Litestream by release and target architecture. The release assets use
# x86_64/arm64/armv7 names while Docker exposes amd64/arm64/arm.
RUN set -eu; \
    arch="${TARGETARCH:-$(uname -m)}"; \
    case "$arch" in \
      amd64|x86_64) litestream_arch=x86_64 ;; \
      arm64|aarch64) litestream_arch=arm64 ;; \
      arm|armv7|armv7l) litestream_arch=armv7 ;; \
      *) echo "unsupported architecture: $arch" >&2; exit 1 ;; \
    esac; \
    base="https://github.com/benbjohnson/litestream/releases/download/v${LITESTREAM_VERSION}"; \
    file="litestream-${LITESTREAM_VERSION}-linux-${litestream_arch}.tar.gz"; \
    wget -q -O "/tmp/${file}" "${base}/${file}"; \
    wget -q -O /tmp/litestream-checksums.txt "${base}/checksums.txt"; \
    expected="$(grep " ${file}\$" /tmp/litestream-checksums.txt | cut -d' ' -f1)"; \
    actual="$(sha256sum "/tmp/${file}" | cut -d' ' -f1)"; \
    [ -n "$expected" ] && [ "$expected" = "$actual" ] \
      || { echo "litestream checksum verification failed" >&2; exit 1; }; \
    tar -xzf "/tmp/${file}" -C /usr/local/bin litestream; \
    chmod 0755 /usr/local/bin/litestream; \
    rm -f "/tmp/${file}" /tmp/litestream-checksums.txt

RUN set -eu; \
    addgroup -S -g 10001 relay; \
    adduser -S -D -H -u 10001 -G relay -h /home/relay relay; \
    mkdir -p /home/relay; \
    chown relay:relay /home/relay

WORKDIR /app
COPY --from=build /out/relay /app/relay
COPY litestream.yml /etc/litestream.yml
COPY litestream-local.yml /etc/litestream-local.yml
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
COPY scripts/litestream-restore-test.sh /usr/local/bin/litestream-restore-test
RUN chmod 0755 /app/relay /usr/local/bin/docker-entrypoint.sh /usr/local/bin/litestream-restore-test; \
    chmod 0644 /etc/litestream.yml /etc/litestream-local.yml

EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=60s --retries=3 \
  CMD wget -q -T 5 -O /dev/null "http://127.0.0.1:${PORT:-8080}/healthz" || exit 1

# The entrypoint starts as root only to fix ownership of the root-owned Fly
# volume at /data, then re-executes itself as the unprivileged relay user
# (UID 10001). The application and Litestream never run as root.
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
