# Acorn server image (ghcr.io/ac40/acorn-app). Use it with compose.yaml, which
# gives the bot sandbox the rights it needs.
#
# The base images are fixed by their digest, so that a release can be built
# again from the same parts. For new ones, before a release:
#   docker buildx imagetools inspect node:24-bookworm-slim
FROM --platform=$BUILDPLATFORM golang:1.27-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS build
ARG VERSION=0.0.0-dev TARGETOS TARGETARCH
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X acorn/internal/api.Version=$VERSION" -o /out/acorn ./cmd/acorn

FROM ghcr.io/astral-sh/uv:0.14.0@sha256:63f073253f2826c7776cfd6072c08003422c4ada0ed87c7edc734ad2358f2c7f AS uv

FROM node:24-bookworm-slim@sha256:57701ab7c5e907b8a28c043c4ae5dad66156fc2016bc05602f07d688cf2c0202
# bubblewrap is the sandbox of the bots; the rest are tools they often need.
RUN apt-get update && apt-get install -y --no-install-recommends \
      bubblewrap ca-certificates curl git python3 ripgrep jq unzip tini \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --uid 7777 --home-dir /data/home --shell /usr/sbin/nologin acorn \
    && install -d -o acorn -g acorn -m 700 /data
COPY --from=uv /uv /uvx /usr/local/bin/
COPY --from=build /out/acorn /usr/local/bin/acorn
COPY deploy/docker-start.sh /usr/local/bin/docker-start
RUN acorn version && uv --version
USER acorn
ENV ACORN_DATA=/data/acorn HOME=/data/home ACORN_SANDBOX=bwrap ACORN_IN_IMAGE=1
VOLUME /data
EXPOSE 7777
ENTRYPOINT ["/usr/bin/tini", "--"]
CMD ["docker-start"]
