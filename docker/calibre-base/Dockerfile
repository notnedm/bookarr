# syntax=docker/dockerfile:1
# calibre runtime for the Bookarr calibre image, published as
# ghcr.io/notnedm/bookarr-calibre-base by .github/workflows/calibre-base.yml.
# Installing calibre under emulation takes many minutes, so it happens here,
# separately from Bookarr builds. No Bookarr files belong in this image.
FROM debian:13.8-slim
# upgrade: the scheduled rebuild picks up security fixes newer than the base tag.
RUN apt-get update \
    && apt-get upgrade -y \
    && apt-get install -y --no-install-recommends ca-certificates calibre tzdata util-linux wget \
    && rm -rf /var/lib/apt/lists/*
ENV QT_QPA_PLATFORM=offscreen
LABEL org.opencontainers.image.source="https://github.com/notnedm/bookarr" \
      org.opencontainers.image.title="Bookarr calibre base" \
      org.opencontainers.image.description="Debian with calibre, the base of the Bookarr calibre image"
