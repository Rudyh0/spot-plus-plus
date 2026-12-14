# syntax=docker/dockerfile:1

# --- Web app -----------------------------------------------------------------
# Built once on the build machine's own architecture; the output is plain files.
FROM --platform=$BUILDPLATFORM node:25-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN mkdir -p /src/internal/web/dist && npm run build

# --- Server ------------------------------------------------------------------
# Built for each target architecture, with cgo for the SQLite driver (FTS5).
# Go 1.27: only the two newest Go releases get security fixes.
FROM golang:1.27-alpine3.24 AS server
RUN apk add --no-cache build-base
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY --from=web /src/internal/web/dist/ internal/web/dist/
ARG VERSION=dev
ARG COMMIT=none
ARG DATE=unknown
RUN CGO_ENABLED=1 go build -tags sqlite_fts5 -trimpath \
      -ldflags "-s -w \
        -X github.com/rudyh0/spot-plus-plus/internal/version.Version=${VERSION} \
        -X github.com/rudyh0/spot-plus-plus/internal/version.Commit=${COMMIT} \
        -X github.com/rudyh0/spot-plus-plus/internal/version.Date=${DATE}" \
      -o /out/spotpp ./cmd/spotpp

# --- Runtime -----------------------------------------------------------------
# Same Alpine release as the build image, so the binary links against the same musl.
FROM alpine:3.24
RUN apk add --no-cache ca-certificates tzdata su-exec
COPY --from=server /out/spotpp /usr/local/bin/spotpp
COPY docker/entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod 0755 /usr/local/bin/entrypoint.sh /usr/local/bin/spotpp

ENV SPOTPP_DATA_DIR=/data \
    SPOTPP_PORT=8384 \
    PUID=1000 \
    PGID=1000

VOLUME ["/data"]
EXPOSE 8384

HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
  CMD ["spotpp", "healthcheck"]

# The entrypoint drops root for the user in PUID/PGID before starting.
ENTRYPOINT ["entrypoint.sh"]
CMD ["serve"]
