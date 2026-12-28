# Services

First code milestone of the MarketPulse platform. Go + Rust only (see
`architecture/TECHNICAL_BLUEPRINT.md`); no Python services, no Next.js.

```
services/
  engine-rs/   Rust compute engine (deterministic, side-effect free) + `mp-engine` sidecar binary
  api-go/      Go HTTP API (edge, orchestration, audit)
  web/         React + Vite + TypeScript SPA (backtest workbench)
```

## engine-rs (Rust)

Library crate `mp-engine` + sidecar binary `mp-engine` (`src/main.rs`):

| Module | What it does |
|---|---|
| `calendar` | NSE/BSE sessions, pre-open, weekly (NSE Tue / BSE Thu) & monthly expiries, holiday rollback |
| `indicators` | SMA, EMA, RSI (Wilder), VWAP, MACD |
| `greeks` | Black-Scholes-Merton price + delta/gamma/vega/theta/rho, implied volatility (Newton + bisection) |
| `costs` | Indian F&O cost model: brokerage, STT, exchange txn, stamp duty, SEBI fee, GST |
| `backtest` | Event-driven bar backtester: next-open execution (no look-ahead), adverse slippage, full cost model, trade log, equity curve, max drawdown |
| `regime` | Deterministic market-regime classifier (`regime-v1`): trend, volatility, participation, expiry-proximity dimensions with confidence, evidence, hysteresis (min dwell) and a timeline |
| `walkforward` | Rolling-origin walk-forward harness (`walkforward-v1`): picks the best EMA `(fast, slow)` per training window by post-cost equity, scores it once on the next untouched test slice, stitches OOS curves and compares against full-series buy & hold |
| `main.rs` | `mp-engine` sidecar: one JSON request on stdin → one JSON response line on stdout |

Run tests and the demo:

```bash
cd services/engine-rs
cargo test
cargo run --example backtest_demo
cargo build            # produces target/debug/mp-engine
```

### Sidecar protocol (interim transport)

JSON-lines over stdio, one request per process. The Go API hides it behind the
`engine.Backtester` interface so the planned gRPC contract can replace it
without touching HTTP handlers.

```jsonc
// stdin
{"action": "version"}
{"action": "backtest",
 "bars": [{"ts": 1767000000, "open": 23000, "high": 23012, "low": 22994, "close": 23005, "volume": 10000}, ...],
 "strategy": {"type": "ema_cross", "fast": 9, "slow": 21, "qty": 75},   // or {"type": "buy_and_hold", "qty": 75}
 "config": {"initial_equity": 200000, "slippage_bps": 1.0, "segment": "futures", "close_at_end": true}}

// stdout (exit 0)
{"ok": true, "report": {"trades": [...], "final_equity": ..., "total_return_pct": ..., "max_drawdown_pct": ..., "total_costs": ..., "equity_curve": [[ts, equity], ...]}}
// stdout (exit 1)
{"ok": false, "error": "strategy.slow must be > strategy.fast"}

// regime request
{"action": "regime",
 "bars": [...],
 "regime": {"min_dwell_bars": 3, "confidence_threshold": 0.55, "exchange": "nse"}}  // all optional

// stdout
{"ok": true, "report": {"version": "regime-v1", "as_of_ts": ..., "bars": 60,
  "snapshot": {"version": "regime-v1", "as_of_ts": ..., "bar_index": 59,
    "dimensions": [{"name": "trend", "state": "trend-up", "confidence": 0.92, "evidence": ["gap=+0.27%", ...]}, ...]},
  "timeline": [{"ts": ..., "trend": "...", "volatility": "...", "participation": "...", "event": "..."}, ...]}}

// walkforward request (grids optional → defaults fast [3,5,8,13] × slow [13,21,34])
{"action": "walkforward",
 "bars": [...],
 "config": {"qty": 75, "initial_equity": 200000, "slippage_bps": 1.0, "segment": "futures"},
 "walkforward": {"train_bars": 40, "test_bars": 20, "fast_grid": [2,3,5,8], "slow_grid": [8,13,21]}}

// stdout
{"ok": true, "report": {"version": "walkforward-v1", "windows": [{"index": 0, "train_start_ts": ..., "test_end_ts": ..., "fast": 2, "slow": 8, "train": {...}, "test": {...}}, ...],
  "oos": {"trades": ..., "final_equity": ..., "total_return_pct": ..., "max_drawdown_pct": ..., "total_costs": ..., "win_rate": ..., "profit_factor": ...},
  "oos_equity_curve": [[ts, equity], ...], "benchmark": {...}, "oos_bars": 80, "total_bars": 120, "candidates_per_window": 11}}
```

Walk-forward rules (`src/walkforward.rs`, pinned to `walkforward-v1`):

- Non-overlapping rolling origin: windows advance by `test_bars`; the test slice
  immediately follows its training slice and is never used for selection.
- Candidates are `(fast, slow)` pairs with `fast < slow <= train_bars`; the winner
  maximises post-cost final equity on the training slice (ties → smaller fast, then
  smaller slow).
- Test windows are evaluated once each and compound (window k+1 starts from window
  k's test close); OOS curves are stitched into one curve for drawdown and returns.
- `benchmark` is a full-series buy & hold reference (includes training periods, not
  out-of-sample). `win_rate` / `profit_factor` are `null` when undefined (no trades /
  no losing trades).

Regime classifier rules (`src/regime.rs`, pinned to `regime-v1`):

- Dimensions: `trend` (EMA gap + slope → trend-up / trend-down / range / uncertain),
  `volatility` (realized-vol percentile → low / normal / elevated / spike),
  `participation` (volume vs trailing median → thin / normal / heavy),
  `event` (NSE Tue / BSE Thu weekly-expiry proximity → normal / pre-event / event-day / post-event).
- Default to uncertainty: missing history, flat inputs or raw confidence below the
  threshold resolve to `uncertain`.
- Hysteresis: a state changes only after the raw state persists `min_dwell_bars`
  consecutive bars.
- Evidence strings for every dimension; timeline aligned one point per bar.

## api-go (Go)

Stdlib-only HTTP API (`go 1.22`), no framework:

| Route | Purpose |
|---|---|
| `GET /healthz` | Liveness |
| `GET /readyz` | Readiness (dependency checks land with Postgres/engine wiring) |
| `GET /api/v1/meta` | Name, version, env, execution mode (`paper-only`), `backtest_enabled`, `regime_enabled`, `walkforward_enabled` |
| `POST /api/v1/bars/import?symbol=NAME` | Import CSV bars (header optional; ts epoch s/ms/µs or IST datetime; merged by ts); audited as `bars_imported` |
| `GET /api/v1/bars` | List stored symbols with count and ts range |
| `GET /api/v1/bars/{symbol}` | All stored bars for a symbol |
| `POST /api/v1/backtests` | Run a backtest from inline `bars` **or** a stored `symbol`; persists the run; returns `{"run_id", "report"}`; audited as `backtest_run` |
| `GET /api/v1/backtests` | List persisted run summaries, newest first |
| `GET /api/v1/backtests/{id}` | Full persisted run (request params + report) |
| `POST /api/v1/regime` | Classify the regime vector for a stored `symbol` or inline `bars` (optional `config`: `min_dwell_bars`, `confidence_threshold`, `exchange`) and select a playbook; returns `{"symbol","report","playbook"}`; audited as `regime_evaluated` |
| `GET /api/v1/playbooks` | Playbook registry (`registry_version` `pb-2026.12-v1` + entries) |
| `POST /api/v1/walkforward` | Rolling walk-forward validation for `ema_cross` from inline `bars` **or** a stored `symbol`: `config` (`qty` required, plus equity/slippage/segment) + `walkforward` (`train_bars`, `test_bars`, optional `fast_grid`/`slow_grid`); returns `{"symbol","report"}`; audited as `walkforward_run` |

Local persistence (MVP, no external services): `DATA_DIR/bars/<symbol>.csv` (atomic
rewrite on merge) and `DATA_DIR/runs/<id>.json`. Move both to Postgres/Parquet when
multi-user accounts land.

Middleware: panic recovery → structured request logging (`log/slog` JSON) → request ID.
Audit: append-only JSONL event log (`internal/audit`, `AUDIT_FILE`, default `audit.jsonl`).

Environment:

| Var | Default | Meaning |
|---|---|---|
| `PORT` | `8080` | HTTP listen port |
| `APP_ENV` | `development` | Environment label |
| `APP_VERSION` | `0.1.0-dev` | Version exposed on `/api/v1/meta` |
| `AUDIT_FILE` | `audit.jsonl` | Append-only JSONL audit log |
| `DATA_DIR` | `data` | Root for local `bars/` and `runs/` stores |
| `ENGINE_BIN` | *(empty)* | Path to `mp-engine`; empty → backtest, regime and walk-forward endpoints return 503 |
| `ENGINE_TIMEOUT` | `10s` | Per-call timeout for the engine process |

Run tests and the server (with the engine wired in):

```bash
cd services/engine-rs && cargo build
cd ../api-go
go build ./...
go test ./...
ENGINE_BIN=../engine-rs/target/debug/mp-engine PORT=8080 go run ./cmd/api

curl -s -X POST http://localhost:8080/api/v1/backtests -H 'Content-Type: application/json' -d '{
  "bars": [
    {"ts": 100, "open": 100, "high": 101, "low": 99, "close": 100.5, "volume": 10},
    {"ts": 200, "open": 100.5, "high": 102, "low": 100, "close": 101.5, "volume": 12},
    {"ts": 300, "open": 101.5, "high": 103, "low": 101, "close": 102.0, "volume": 11},
    {"ts": 400, "open": 102.5, "high": 104, "low": 102, "close": 103.5, "volume": 15}
  ],
  "strategy": {"type": "buy_and_hold", "qty": 75},
  "config": {"initial_equity": 200000, "slippage_bps": 1.0, "segment": "futures"}
}'
```

Status codes on `POST /api/v1/backtests`: `200` `{"run_id","report"}` · `400` validation error /
unknown symbol · `422` engine rejected request · `502` engine process failure ·
`503` engine not configured · `504` engine timeout.

Typical flow with stored bars:

```bash
# 1) import a CSV (header optional; timestamps may be epoch s/ms/µs or IST "YYYY-MM-DD HH:MM")
curl -s -X POST --data-binary @nifty_5min.csv \
  'http://localhost:8080/api/v1/bars/import?symbol=NIFTY-FUT'
# {"symbol":"NIFTY-FUT","rows":75,"total":75,"first_ts":1798429500,"last_ts":1798451700}

# 2) backtest the stored symbol
curl -s -X POST http://localhost:8080/api/v1/backtests -H 'Content-Type: application/json' -d '{
  "symbol": "NIFTY-FUT",
  "strategy": {"type": "ema_cross", "fast": 5, "slow": 13, "qty": 75},
  "config": {"initial_equity": 200000, "slippage_bps": 1.0, "segment": "futures"}
}'
# {"run_id":"20261228T012626-ada1a655","report":{...}}

# 3) review later
curl -s http://localhost:8080/api/v1/backtests
curl -s http://localhost:8080/api/v1/backtests/20261228T012626-ada1a655

# 4) classify the regime vector and select a playbook for the stored symbol
curl -s -X POST http://localhost:8080/api/v1/regime -H 'Content-Type: application/json' \
  -d '{"symbol": "NIFTY-FUT"}'
# {"symbol":"NIFTY-FUT","report":{"version":"regime-v1","snapshot":{...},"timeline":[...]},"playbook":{"playbook":{"id":"event-reduced",...},"mode":"paper-proposal",...}}
curl -s http://localhost:8080/api/v1/playbooks

# 5) walk-forward validate the EMA crossover on the stored symbol
curl -s -X POST http://localhost:8080/api/v1/walkforward -H 'Content-Type: application/json' -d '{
  "symbol": "NIFTY-FUT",
  "config": {"qty": 75, "initial_equity": 200000, "slippage_bps": 1.0, "segment": "futures"},
  "walkforward": {"train_bars": 40, "test_bars": 20, "fast_grid": [2,3,5,8], "slow_grid": [8,13,21]}
}'
# {"symbol":"NIFTY-FUT","report":{"version":"walkforward-v1","windows":[...],"oos":{...},"oos_equity_curve":[...],"benchmark":{...},...}}
```

Status codes on `POST /api/v1/backtests`, `POST /api/v1/regime` and
`POST /api/v1/walkforward`: `200` report · `400` validation error (including
unknown symbol and the walk-forward workload guard) · `422` engine rejected
request · `502` engine process failure · `503` engine not configured · `504`
engine timeout. Walk-forward rejects requests whose `windows × candidates × window
bars` exceeds 50,000,000 so a single call cannot pin the sidecar.

## web (React + Vite + TypeScript)

Dark-theme workbench SPA over the API above. No charting or UI dependencies —
the equity curve is a hand-rolled SVG component.

| Tab | What it does |
|---|---|
| Backtest | Pick a stored symbol, strategy (`ema_cross` / `buy_and_hold`), qty, equity, slippage, segment → runs `POST /api/v1/backtests`, then shows the persisted run: stat cards, equity curve, trade log |
| Walk-forward | Run `POST /api/v1/walkforward` for a stored symbol (train/test bars, fast/slow EMA grids, qty, equity, slippage, segment) → OOS stat cards vs full-series buy & hold benchmark, stitched OOS equity curve, per-window parameter choices and test metrics |
| Regime | Evaluate `POST /api/v1/regime` for a stored symbol: playbook selection (mode, bounds, controls, rationale) + the 4-dimension regime vector with confidence/evidence + stabilized state timeline |
| Data | Import CSV bars (file picker or paste) into `POST /api/v1/bars/import`, auto-fills the symbol from the filename; lists stored symbols with bar counts and IST range |
| Runs | Lists saved runs (`GET /api/v1/backtests`) newest first; View fetches `GET /api/v1/backtests/{id}` and renders the full report |

All timestamps render in `Asia/Kolkata`. The header shows `execution`, version,
env and engine online/offline from `GET /api/v1/meta`.

```bash
cd services/web
npm install
npm run dev      # http://localhost:5173 — proxies /api to http://localhost:8080
npm run build    # tsc --noEmit && vite build → dist/
```

Start the Go API (with `ENGINE_BIN` set) on `:8080` first. Override the dev
proxy target with `MP_API_URL=http://localhost:18080 npm run dev` if the API
runs on another port.

## Playbook registry (Go control plane)

`internal/playbook` maps a regime vector to a bounded, pre-validated playbook
(Adaptive Regime Engine Phase 1). Selection is deterministic and read-only; every
entry is `paper-proposal` or `alert-only` — nothing places orders. Any `uncertain`
dimension or a volatility `spike` forces the `defensive-default` (alert-only);
otherwise the highest-scoring matching playbook wins (ties by priority).
Entries are illustrative placeholders, not validated strategies or advice.

## Not done yet (next steps)

- gRPC/protobuf contract between `api-go` and `engine-rs` (replacing the stdio transport)
- Tick ingestion from broker feeds (Dhan / Angel One SmartAPI) and Parquet tick store
- Postgres for users/runs/regime snapshots; auth, subscriptions, journal endpoints
- Regime engine: positioning / risk-tone dimensions (need option-chain and global feeds),
  macro event calendar feed, live fast-loop orchestration + alerts, slow-loop drift
  detection / shadow & paper proposals / promotion gate — see
  `architecture/ADAPTIVE_REGIME_ENGINE.md` §7, §12 (the deterministic walk-forward
  harness in `engine-rs/src/walkforward.rs` is the first slow-loop building block)
