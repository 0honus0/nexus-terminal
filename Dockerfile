# syntax=docker/dockerfile:1
ARG WEB_SOURCE=web
FROM --platform=$BUILDPLATFORM node:26.13.1-bookworm-slim AS web
WORKDIR /app
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY scripts/format ./scripts/format
RUN npm install --global "$(node -p "require('./package.json').packageManager")" \
    && pnpm config set store-dir /pnpm/store
RUN --mount=type=cache,target=/pnpm/store pnpm install --frozen-lockfile
COPY frontend ./frontend
COPY tsconfig.json vite.config.ts ./
COPY scripts/bundle.mjs ./scripts/bundle.mjs
RUN pnpm build:frontend && node scripts/bundle.mjs

FROM scratch AS prepared
COPY dist/bundle /app/dist/bundle
FROM ${WEB_SOURCE} AS assets

FROM golang:1.27.5-bookworm AS build
WORKDIR /app
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY *.go ./
COPY cmd ./cmd
COPY internal ./internal
COPY sdk/native/nexus.h ./sdk/native/
COPY --from=assets /app/dist/bundle ./dist/bundle
ARG RELEASE_CHANNEL=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    case "$RELEASE_CHANNEL" in \
        dev) tags=bundled,netgo,osusergo ;; \
        latest) tags=bundled,netgo,osusergo,nexus_release ;; \
        *) echo "Unknown release channel: $RELEASE_CHANNEL" >&2; exit 1 ;; \
    esac && \
    CGO_ENABLED=1 go build -trimpath -tags "$tags" -ldflags="-s -w" -o /nexus ./cmd/nexus \
    && mkdir -m 700 /data

# Keep only the glibc loader and the shared libraries needed by the host
# and the official native plugins. Build on the target architecture for cgo.
RUN set -eu; \
    arch="$(gcc -print-multiarch)"; \
    mkdir /runtime; \
    for lib in libc.so.6 libgcc_s.so.1 libm.so.6; do \
        cp --parents -L "/lib/$arch/$lib" /runtime; \
    done; \
    loader="$(readelf -l /nexus | sed -n 's/.*interpreter: \([^]]*\).*/\1/p')"; \
    cp --parents -L "$loader" /runtime

FROM scratch
COPY --from=build /runtime/ /
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build --chown=1000:1000 /data /app/data
COPY --from=build /nexus /nexus
ENV HOST=0.0.0.0 PORT=8080 DATA_DIRECTORY=/app/data
USER 1000:1000
EXPOSE 8080
HEALTHCHECK --interval=15s --timeout=3s --start-period=5s CMD ["/nexus", "healthcheck"]
ENTRYPOINT ["/nexus"]
