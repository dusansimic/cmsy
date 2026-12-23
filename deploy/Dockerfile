# syntax=docker/dockerfile:1
# Build from the repository root:
#   docker build --file deploy/Dockerfile --tag cmsy:dev .
# The versions are the same as in mise.toml and mise.lock.

# The web app is the same for all CPU types, so it is built only one time.
FROM --platform=$BUILDPLATFORM node:26.15.1-trixie-slim AS web
RUN npm install --global pnpm@12.30.1
WORKDIR /src
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY web web
COPY packages packages
RUN --mount=type=cache,id=cmsy-pnpm,target=/pnpm/store \
    pnpm install --frozen-lockfile --store-dir /pnpm/store --filter './web...' \
    && pnpm --dir web build \
    && mv web/dist/.licenses.txt /web-licenses.txt

FROM --platform=$BUILDPLATFORM golang:1.27.5-trixie AS server
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN --mount=type=cache,id=cmsy-gomod,target=/go/pkg/mod go mod download
COPY server ./
COPY --from=web /src/web/dist internal/webui/dist
COPY --from=web /web-licenses.txt /tmp/
RUN --mount=type=cache,id=cmsy-gomod,target=/go/pkg/mod \
    --mount=type=cache,id=cmsy-gobuild,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/cmsy ./cmd/cmsy \
    && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH sh scripts/licenses.sh > /tmp/go-licenses.txt \
    && cat /tmp/go-licenses.txt /tmp/web-licenses.txt > /out/THIRD_PARTY_LICENSES

FROM debian:trixie-slim
ARG VERSION=dev
LABEL org.opencontainers.image.title="cmsy" \
      org.opencontainers.image.description="Self-hosted multi-tenant headless CMS" \
      org.opencontainers.image.source="https://github.com/dusansimic/cmsy" \
      org.opencontainers.image.licenses="BSD-2-Clause" \
      org.opencontainers.image.version="$VERSION"
# hadolint ignore=DL3008
RUN apt-get update \
    && apt-get install --yes --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY --from=server /out/cmsy /usr/local/bin/cmsy
COPY LICENSE /usr/share/doc/cmsy/LICENSE
COPY --from=server /out/THIRD_PARTY_LICENSES /usr/share/doc/cmsy/THIRD_PARTY_LICENSES
USER 10001:10001
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=2m --start-interval=2s \
  CMD ["cmsy", "healthcheck"]
ENTRYPOINT ["cmsy"]
CMD ["serve"]
