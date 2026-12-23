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
    && cat /tmp/go-licenses.txt /tmp/web-licenses.txt > /out/THIRD_PARTY_LICENSES \
    && printf '\nThe image also has Debian packages, for example libvips. The licence of each\npackage is in /usr/share/doc/PACKAGE/copyright.\n' >> /out/THIRD_PARTY_LICENSES

# The programs of vips. Their package depends on Python for a script that cmsy
# does not use, so the image gets only the two programs.
FROM debian:trixie-slim AS vips
# hadolint ignore=DL3008
RUN apt-get update \
    && apt-get install --yes --no-install-recommends libvips-tools \
    && rm -rf /var/lib/apt/lists/*

FROM debian:trixie-slim
ARG VERSION=dev
LABEL org.opencontainers.image.title="cmsy" \
      org.opencontainers.image.description="Self-hosted multi-tenant headless CMS" \
      org.opencontainers.image.source="https://github.com/dusansimic/cmsy" \
      org.opencontainers.image.licenses="BSD-2-Clause" \
      org.opencontainers.image.version="$VERSION"
# vips reads and resizes the pictures. The two plugins of libheif write and read
# AVIF. The HEVC encoder x265 must not be in the image, because of the patents
# of HEVC. Without the recommended packages it does not come in, and the last
# command checks it.
# hadolint ignore=DL3008
RUN apt-get update \
    && apt-get install --yes --no-install-recommends ca-certificates \
        libvips42t64 libheif-plugin-aomenc libheif-plugin-dav1d \
    && rm -rf /var/lib/apt/lists/* \
    && x265=$(find /usr/lib /usr/local/lib -name 'libx265*' -o -name 'libheif-x265*') \
    && if [ -n "$x265" ]; then echo "x265 must not be in the image: $x265" >&2; exit 1; fi
COPY --from=vips /usr/bin/vipsthumbnail /usr/bin/vipsheader /usr/bin/
COPY --from=vips /usr/share/doc/libvips-tools/copyright /usr/share/doc/libvips-tools/copyright
COPY --from=server /out/cmsy /usr/local/bin/cmsy
COPY LICENSE /usr/share/doc/cmsy/LICENSE
COPY --from=server /out/THIRD_PARTY_LICENSES /usr/share/doc/cmsy/THIRD_PARTY_LICENSES
USER 10001:10001
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=2m --start-interval=2s \
  CMD ["cmsy", "healthcheck"]
ENTRYPOINT ["cmsy"]
CMD ["serve"]
