# syntax=docker/dockerfile:1

# ---- Web SPA ----
FROM node:22-bookworm-slim AS web
WORKDIR /src/services/web
COPY services/web/package.json services/web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY services/web/ ./
RUN npm run build

# ---- Rust engine sidecar ----
FROM rust:1-bookworm AS engine
WORKDIR /src/services/engine-rs
COPY services/engine-rs/Cargo.toml services/engine-rs/Cargo.lock ./
COPY services/engine-rs/src ./src
COPY services/engine-rs/tests ./tests
COPY services/engine-rs/examples ./examples
RUN cargo build --release --locked

# ---- Go API ----
FROM golang:1.23-bookworm AS api
WORKDIR /src/services/api-go
COPY services/api-go/go.mod services/api-go/go.sum ./
RUN go mod download
COPY services/api-go/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w" -o /out/mp-api ./cmd/api \
 && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w" -o /out/mp-fetch-bars ./cmd/fetch-bars

# ---- Runtime ----
FROM debian:bookworm-slim AS runtime
ARG APP_VERSION=0.1.0-dev
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --gid 10001 marketpulse \
 && useradd --uid 10001 --gid 10001 --home-dir /app --shell /usr/sbin/nologin --no-create-home marketpulse \
 && mkdir -p /app/bin /app/web /data \
 && chown marketpulse:marketpulse /data

WORKDIR /app
COPY --from=api /out/mp-api /app/bin/mp-api
COPY --from=api /out/mp-fetch-bars /app/bin/mp-fetch-bars
COPY --from=engine /src/services/engine-rs/target/release/mp-engine /app/bin/mp-engine
COPY --from=web /src/services/web/dist /app/web
RUN chmod 0755 /app/bin/mp-api /app/bin/mp-fetch-bars /app/bin/mp-engine

ENV PORT=8080 \
    APP_ENV=production \
    APP_VERSION=${APP_VERSION} \
    DATA_DIR=/data \
    AUDIT_FILE=/data/audit.jsonl \
    ENGINE_BIN=/app/bin/mp-engine \
    WEB_DIR=/app/web

EXPOSE 8080
VOLUME ["/data"]
USER marketpulse

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
  CMD curl -fsS "http://127.0.0.1:${PORT:-8080}/healthz" || exit 1

ENTRYPOINT ["/app/bin/mp-api"]
