# syntax=docker/dockerfile:1
# Requires BuildKit. The frontend and the binary are built on the build host's
# platform and Go cross-compiles for the target.
# Renovate bumps the base image tags below and pins their digests.

# calibre and its dependencies, built from docker/calibre-base.
# Pinned by digest; Renovate updates tag and digest when the base is rebuilt.
ARG CALIBRE_BASE=ghcr.io/notnedm/bookarr-calibre-base:8.5.0@sha256:72149f4bf72eedae82ee49dba4cd13ab885d5cc62265f1d2e40c10997c8cab25

FROM --platform=$BUILDPLATFORM node:24.24.0-alpine3.24 AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
# vite.config.ts writes to ../internal/webui/static/dist
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine3.24 AS build
ARG VERSION=dev
ARG COMMIT
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=web /src/internal/webui/static/dist/ ./internal/webui/static/dist/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" -o /out/bookarr ./cmd/bookarr

# Image with calibre for EPUB to Kindle conversion:
#   docker buildx bake --load calibre
# No RUN here: the arm64 image needs no emulation. It comes before the default
# stage so that a plain build stays alpine.
FROM ${CALIBRE_BASE} AS calibre
ARG VERSION=dev
COPY --from=build /out/bookarr /usr/local/bin/bookarr
COPY --chmod=755 docker/entrypoint.sh /usr/local/bin/entrypoint.sh
LABEL org.opencontainers.image.source="https://github.com/notnedm/bookarr" \
      org.opencontainers.image.title="Bookarr (calibre)" \
      org.opencontainers.image.description="Ebook and audiobook library manager with requests, including calibre for Kindle conversion" \
      org.opencontainers.image.licenses="MIT AND GPL-3.0-only" \
      org.opencontainers.image.version="${VERSION}"
ENV BOOKARR__APP__CONFIGDIR=/config \
    PUID=1000 \
    PGID=1000 \
    UMASK=002 \
    TZ=UTC
VOLUME /config
EXPOSE 8789
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD base="${BOOKARR__SERVER__URLBASE#/}"; base="${base%/}"; wget -qO- "http://127.0.0.1:${BOOKARR__SERVER__PORT:-8789}${base:+/$base}/api/v1/status" >/dev/null || exit 1
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
CMD ["bookarr"]

# Default target: must stay the last stage.
FROM alpine:3.24.4
ARG VERSION=dev
RUN apk add --no-cache ca-certificates su-exec tzdata
COPY --from=build /out/bookarr /usr/local/bin/bookarr
COPY --chmod=755 docker/entrypoint.sh /usr/local/bin/entrypoint.sh
LABEL org.opencontainers.image.source="https://github.com/notnedm/bookarr" \
      org.opencontainers.image.title="Bookarr" \
      org.opencontainers.image.description="Ebook and audiobook library manager with requests" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="${VERSION}"
ENV BOOKARR__APP__CONFIGDIR=/config \
    PUID=1000 \
    PGID=1000 \
    UMASK=002 \
    TZ=UTC
VOLUME /config
EXPOSE 8789
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD base="${BOOKARR__SERVER__URLBASE#/}"; base="${base%/}"; wget -qO- "http://127.0.0.1:${BOOKARR__SERVER__PORT:-8789}${base:+/$base}/api/v1/status" >/dev/null || exit 1
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
CMD ["bookarr"]
