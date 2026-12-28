# Services

First code milestone of the MarketPulse platform. Go + Rust only (see
`architecture/TECHNICAL_BLUEPRINT.md`); no Python services, no Next.js.

```
services/
  engine-rs/   Rust compute engine (deterministic, side-effect free)
  api-go/      Go HTTP API (edge, orchestration, audit)
```

## engine-rs (Rust)

Library crate `mp-engine` with:

| Module | What it does |
|---|---|
| `calendar` | NSE/BSE sessions, pre-open, weekly (NSE Tue / BSE Thu) & monthly expiries, holiday rollback |
| `indicators` | SMA, EMA, RSI (Wilder), VWAP, MACD |
| `greeks` | Black-Scholes-Merton price + delta/gamma/vega/theta/rho, implied volatility (Newton + bisection) |
| `costs` | Indian F&O cost model: brokerage, STT, exchange txn, stamp duty, SEBI fee, GST |
| `backtest` | Event-driven bar backtester: next-open execution (no look-ahead), adverse slippage, full cost model, trade log, equity curve, max drawdown |

Run tests and the demo:

```bash
cd services/engine-rs
cargo test
cargo run --example backtest_demo
```

## api-go (Go)

Stdlib-only HTTP API (`go 1.22`), no framework:

| Route | Purpose |
|---|---|
| `GET /healthz` | Liveness |
| `GET /readyz` | Readiness (dependency checks land with Postgres/engine wiring) |
| `GET /api/v1/meta` | Name, version, env, execution mode (`paper-only` in MVP) |

Middleware: panic recovery → structured request logging (`log/slog` JSON) → request ID.
Audit: append-only JSONL event log (`internal/audit`, `AUDIT_FILE`, default `audit.jsonl`).

Run tests and the server:

```bash
cd services/api-go
go build ./...
go test ./...
PORT=8080 go run ./cmd/api
curl http://localhost:8080/api/v1/meta
```

## Not done yet (next steps)

- gRPC/protobuf contract between `api-go` and `engine-rs`
- Data ingestion (Dhan / Angel One SmartAPI / broker-agnostic CSV + Parquet export)
- Backtest-run endpoint + job storage (Postgres) and Parquet tick store
- Regime engine fast-loop (see `architecture/ADAPTIVE_REGIME_ENGINE.md`)
- Auth, subscriptions, journal endpoints
