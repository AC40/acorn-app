# Acorn server image. Use it with compose.yaml, which gives the bot sandbox the
# rights it needs.
FROM golang:1.27-bookworm AS build
ARG VERSION=0.0.0-dev
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X acorn/internal/api.Version=$VERSION" -o /out/acorn ./cmd/acorn

FROM node:24-bookworm-slim
# bubblewrap is the sandbox of the bots; the rest are tools they often need.
RUN apt-get update && apt-get install -y --no-install-recommends \
      bubblewrap ca-certificates curl git python3 ripgrep jq unzip tini \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --uid 7777 --home-dir /data/home --shell /usr/sbin/nologin acorn \
    && install -d -o acorn -g acorn -m 700 /data
COPY --from=ghcr.io/astral-sh/uv:latest /uv /uvx /usr/local/bin/
COPY --from=build /out/acorn /usr/local/bin/acorn
COPY deploy/docker-start.sh /usr/local/bin/docker-start
USER acorn
ENV ACORN_DATA=/data/acorn HOME=/data/home ACORN_SANDBOX=bwrap ACORN_IN_IMAGE=1
VOLUME /data
EXPOSE 7777
ENTRYPOINT ["/usr/bin/tini", "--"]
CMD ["docker-start"]
