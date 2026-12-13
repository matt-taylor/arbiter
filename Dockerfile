# syntax=docker/dockerfile:1
#
# Arbiter API image for the exodus edge (arm64; built natively by the build
# poller). The screen is a separate image: frontend/Dockerfile (arbiter-web).
#
#   docker build -t arbiter --build-arg GIT_REVISION=$(git rev-parse HEAD) .
#
# cgo is on: golang-migrate's sqlite3 driver (used by runMigrations) is
# github.com/mattn/go-sqlite3, which needs cgo. The policy store itself uses
# modernc.org/sqlite (pure Go).

# golang:1.24-bookworm (multi-arch index digest)
FROM golang@sha256:1a6d4452c65dea36aac2e2d606b01b4a029ec90cc1ae53890540ce6173ea77ac AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /out/arbiter ./cmd/arbiter

# debian:bookworm-slim (multi-arch index digest); glibc for the cgo binary
FROM debian@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
ARG GIT_REVISION=unknown
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
RUN groupadd --system --gid 10001 arbiter \
 && useradd --system --uid 10001 --gid arbiter --no-create-home --shell /usr/sbin/nologin arbiter \
 && mkdir -p /var/lib/arbiter \
 && chown arbiter:arbiter /var/lib/arbiter

# runMigrations looks for <binary dir>/../migrations, then ./migrations.
# No frontend/dist: the program starts without it and serves no screen files.
WORKDIR /app
COPY --from=build /out/arbiter /app/bin/arbiter
COPY migrations /app/migrations
COPY db/migrations /app/db/migrations
COPY config/packs/exodus.yml /app/config/packs/exodus.yml
RUN test ! -e /app/frontend

# Defaults; compose may override. The SQLite file lives on the volume.
# ARBITER_BIND_ADDR, KILLSWITCH_BASE_URL and GATEKEEPER_BASE_URL have no
# default and must be set. Telemetry stays off (ARB_TELEMETRY_ENABLED unset,
# default false).
ENV DATABASE_URL=sqlite:////var/lib/arbiter/arbiter.db \
    ARBITER_PACK_FILE=/app/config/packs/exodus.yml \
    SERVICE_NAME=arbiter \
    GIT_REVISION=${GIT_REVISION}
VOLUME ["/var/lib/arbiter"]
EXPOSE 9191
USER arbiter:arbiter

# /readyz: 200 only when the database answers and every exodus pack policy is
# present.
HEALTHCHECK --interval=10s --timeout=5s --start-period=10s --retries=3 \
  CMD ["/app/bin/arbiter", "healthcheck"]

ENTRYPOINT ["/app/bin/arbiter"]
