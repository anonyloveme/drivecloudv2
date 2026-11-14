# ============================================================
# Stage 1: Build the Vue 3 SPA (web-next)
# ============================================================
# main.go embeds `web-next/dist` via go:embed. `web-next/dist` is gitignored, so
# the image MUST build it here — copying a stale directory from the host would
# produce an image with an empty or outdated UI.
FROM --platform=$BUILDPLATFORM node:22-alpine AS web

WORKDIR /src

# Dependency layer first so code edits do not invalidate the npm cache.
COPY web-next/package.json web-next/package-lock.json ./
RUN npm ci --no-audit --no-fund

COPY web-next/ ./
# `npm run build` runs `vue-tsc --noEmit && vite build` → type errors fail the image.
RUN npm run build


# ============================================================
# Stage 2: Compile the Go binary for the target architecture
# ============================================================
FROM --platform=$BUILDPLATFORM golang:1.26-bookworm AS builder

ARG TARGETARCH
ARG BUILDPLATFORM
WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Replace the (gitignored, host-built) dist with the freshly built SPA so the
# go:embed directive has real files to embed.
RUN rm -rf web-next/dist
COPY --from=web /src/dist ./web-next/dist

ARG VERSION=dev
ARG DEFAULT_API_ID="0"
ARG DEFAULT_API_HASH=""
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build \
    -p 2 \
    -ldflags="-s -w -X main.version=${VERSION} -X telecloud/config.DefaultAPIIDStr=${DEFAULT_API_ID} -X telecloud/config.DefaultAPIHash=${DEFAULT_API_HASH}" \
    -o telecloud .

# Create data subdirectories and hand them to the nonroot user. Doing this at
# build time means an empty named volume inherits the right ownership.
RUN mkdir -p /app/data/thumbs /app/data/temp && chown -R 65532:65532 /app/data


# ============================================================
# Stage 3: Minimal runtime image
# ============================================================
# Pin alpine major.minor for reproducible builds. Bump deliberately.
FROM alpine:3.21

WORKDIR /app

# Create a non-root user
RUN addgroup -g 65532 nonroot && adduser -u 65532 -G nonroot -D nonroot

# Install required packages: ca-certificates, tzdata, ffmpeg, python3, aria2, nodejs.
# yt-dlp is downloaded from upstream and SHA-256 verified against the
# checksum file published alongside the same release tag.
# nodejs is installed as yt-dlp's JS runtime (required for YouTube extraction).
RUN apk add --no-cache ca-certificates tzdata ffmpeg python3 aria2 wget nodejs \
    && set -eux \
    && wget -qO /tmp/yt-dlp        https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp \
    && wget -qO /tmp/yt-dlp.sha256 https://github.com/yt-dlp/yt-dlp/releases/latest/download/SHA2-256SUMS \
    && (cd /tmp && grep -E '  yt-dlp$' yt-dlp.sha256 | sha256sum -c -) \
    && install -m 0755 /tmp/yt-dlp /usr/local/bin/yt-dlp \
    && rm -f /tmp/yt-dlp /tmp/yt-dlp.sha256

# Point the app at the bundled tools. tgclient passes cfg.FFMPEGPath to yt-dlp as
# --ffmpeg-location, so these paths are the single source of truth; without them
# the features stay "disabled" and the endpoints answer 503.
ENV TORRENT_PATH=/usr/bin/aria2c
ENV YTDLP_PATH=/usr/local/bin/yt-dlp
ENV FFMPEG_PATH=/usr/bin/ffmpeg

# Data paths MUST point inside /app/data, the only directory the nonroot user can
# write to (/app itself is root-owned 755). Without these, `docker run` without
# extra -e flags dies on startup with "unable to open database file".
ENV DATABASE_PATH=/app/data/database.db
ENV THUMBS_DIR=/app/data/thumbs
ENV TEMP_DIR=/app/data/temp

# Copy the compiled binary (assets are embedded via go:embed)
COPY --from=builder /app/telecloud /app/telecloud

# Copy the data directory with correct ownership
COPY --from=builder --chown=nonroot:nonroot /app/data /app/data

USER nonroot:nonroot

EXPOSE 8091

ENTRYPOINT ["/app/telecloud"]
