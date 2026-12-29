# Services

First code milestone of the MarketPulse platform. The API and compute path is
Go + Rust only (see `architecture/TECHNICAL_BLUEPRINT.md`); the optional local
speech-to-text sidecar (`scripts/stt-service.py`) is a small Python/FastAPI
service wrapping faster-whisper. No Next.js.

```
services/
  engine-rs/   Rust compute engine (deterministic, side-effect free) + `mp-engine` sidecar binary
  api-go/      Go HTTP API (edge, orchestration, audit, Postgres accounts/assistant)
  web/         React + Vite + TypeScript SPA (research workbench)
scripts/
  stt-service.py              optional local STT sidecar (FastAPI + faster-whisper)
  stt-requirements.txt        pinned STT dependencies (av==16.1.0 for faster-whisper 1.2.1)
  smoke-backtest-v2.sh        end-to-end smoke test
  assistant-eval.py           golden-prompt evaluation harness for the research assistant
  assistant-eval-prompts.json golden prompts + per-case regex checks
```

## Tests, CI and smoke

GitHub Actions ([`.github/workflows/ci.yml`](../.github/workflows/ci.yml)) runs on every push and pull request to `main`:

| Job | Commands |
|---|---|
| Rust engine | `cargo fmt --check`, `cargo clippy --locked -- -D warnings`, `cargo test --locked --all-targets` |
| Go API | `gofmt -l .`, `go vet ./...`, `go test -race ./...` |
| Web SPA | `npx tsc --noEmit`, `npm test` (vitest, `src/**/*.test.{ts,tsx}`), `npm run build` |
| End-to-end smoke | `bash scripts/smoke-backtest-v2.sh` — builds both services, seeds demo bars, then checks backtest-v2, walkforward-v2, MCX commodity (non-agri/agri costs, expiry clocks, validation, calendar, instruments) and licensed dataset ingestion (dry-run/apply, provenance, idempotent re-run, MCX agri column-map, weekend rejection, receipts, audit) and broker tradebook import + fill reconciliation (column aliases, duplicate/conflict handling, stored imports, paired entry/exit diffs, bps, totals, audit, optional broker charge columns and net P&L comparison against modelled costs) and evidence-linked execution reviews (frozen run/import reconciliation evidence with SHA-256 digest, editable notes, revisions, delete, audit) and named watchlists (normalised/deduped symbols, revisions, unknown-field rejection, delete, audit) and readiness probes plus data backup/verify/restore (SHA-256 manifest, tamper rejection, restore destination guards) and API-key authentication (public health/readiness probes, 401 missing/invalid keys with `WWW-Authenticate`, read-only 403, meta principal fields, actor attribution on audit and stored imports, no secret leakage, fail-closed production/malformed-key startup) and regime attribution for a saved run (strictly-before-entry regime context, per-state buckets with sample tiers and Wilson/mean intervals, thresholds, provenance, warnings, assumptions/limitations, audit) and Postgres-backed account/assistant readiness (database/llm/stt checks disabled without `DATABASE_URL`, account and assistant endpoints return 503, public signup/login bypass API-key auth) responses against hand-checked numbers from the [Backtest Specification](../architecture/BACKTEST_SPECIFICATION.md) |

Run the smoke test locally from the repo root with `bash scripts/smoke-backtest-v2.sh` (uses port `18100`; override with `SMOKE_PORT`).

The assistant evaluation harness is an opt-in check against a running API with
`DATABASE_URL` (and preferably `OLLAMA_URL`) configured; it is not part of CI.
See [Assistant evaluation harness](#assistant-evaluation-harness) below.

## engine-rs (Rust)

Library crate `mp-engine` + sidecar binary `mp-engine` (`src/main.rs`):

| Module | What it does |
|---|---|
| `calendar` | NSE/BSE sessions, pre-open, weekly (NSE Tue / BSE Thu) & monthly expiries, holiday rollback |
| `indicators` | SMA, EMA (SMA-seeded), RSI (Wilder), VWAP, MACD, True Range, ATR (Wilder), Bollinger Bands (population σ); golden-tested in `tests/indicators_golden.rs` against an independent JS reference (`tests/golden/indicators.json`) |
| `greeks` | Black-Scholes-Merton price + delta/gamma/vega/theta/rho, implied volatility (Newton + bisection) |
| `costs` | Indian F&O and MCX commodity cost model with effective-dated, market-scoped schedules (`nse-fno-2023-04`, `nse-fno-2024-10`, `nse-fno-2026-03`, `nse-fno-2026-04` for `equity_fno`; `mcx-com-2026-04` for `mcx_non_agri`; `mcx-com-agri-2026-04` for `mcx_agri`, CTT-exempt with ₹1/crore SEBI fee), auto selection by fill timestamp or pinned schedule (pinned id must match the resolved market), per-run overrides, itemised breakdown (brokerage, STT/CTT, exchange txn, stamp duty, SEBI fee, GST); worked examples and rate caveats in [`architecture/BACKTEST_SPECIFICATION.md`](../architecture/BACKTEST_SPECIFICATION.md) §3 |
| `backtest` | Event-driven bar backtester (`backtest-v2`): next-open execution (no look-ahead), adverse slippage, effective-dated cost model + overrides, market resolution (`exchange` NSE\|BSE\|MCX + MCX-only `commodity_class` non_agri\|agri → `execution.market`), liquidity-aware partial fills (`max_participation_pct`), contract lifecycle (lots × lot size, lot-size revisions by effective timestamp, expiry-day settlement), trade log, equity curve, max drawdown, `warnings` / `assumptions` / `execution` / `contract` provenance (semantics, assumptions and gaps in [`architecture/BACKTEST_SPECIFICATION.md`](../architecture/BACKTEST_SPECIFICATION.md)) |
| `regime` | Deterministic market-regime classifier (`regime-v1`): trend, volatility, participation, expiry-proximity dimensions with confidence, evidence, hysteresis (min dwell) and a timeline |
| `walkforward` | Rolling-origin walk-forward harness (`walkforward-v2`): picks the best EMA `(fast, slow)` per training window by post-cost equity, scores it once on the next untouched test slice, stitches OOS curves and compares against full-series buy & hold; cost schedule, overrides and participation cap flow into every window |
| `payoff` | Options strategy payoff (`payoff-v1`): expiry payoff grid, net premium, max profit/loss with unboundedness, breakevens, optional BSM Greeks and spot × IV scenario matrix |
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
 "config": {"initial_equity": 200000, "slippage_bps": 1.0, "segment": "futures", "close_at_end": true,
            "exchange": "MCX", "commodity_class": "non_agri",      // optional; NSE|BSE|MCX; class is MCX-only
            "cost_schedule": "auto", "max_participation_pct": 5.0,
            "cost_overrides": {"brokerage_per_order": 0.0},
            "contract": {"expiry_ts": 1777370400, "lots": 1, "lot_size": 75,
                         "lot_changes": [{"from_ts": 1774981800, "lot_size": 65}]}}}
 // contract mode: omit strategy.qty (units = lots × lot_size at the signal bar ts);
 // cost_schedule = "auto" | nse-fno-{2023-04,2024-10,2026-03,2026-04} | mcx-com-2026-04 | mcx-com-agri-2026-04
 // (schedules are market-scoped; a pinned id of another market is rejected)

// stdout (exit 0)
{"ok": true, "report": {"version": "backtest-v2", "engine_version": "0.1.0", "trades": [{"entry_ts": ..., "qty": ..., "gross_pnl": ..., "costs": ..., "entry_cost": ..., "exit_cost": ..., "fills": 2, "net_pnl": ...}],
  "final_equity": ..., "total_return_pct": ..., "max_drawdown_pct": ..., "total_costs": ...,
  "cost_breakdown": {"brokerage": ..., "stt": ..., "exchange_txn": ..., "stamp_duty": ..., "sebi_fee": ..., "gst": ...},
  "slippage_cost": ..., "total_friction": ..., "equity_curve": [[ts, equity], ...],
  "warnings": [...], "assumptions": [...],
  "execution": {"bars": ..., "first_ts": ..., "last_ts": ..., "segment": "futures", "market": "equity_fno", "slippage_bps": ..., "close_at_end": true,
                "max_participation_pct": 5.0, "cost_schedule": "auto", "cost_schedules_used": ["nse-fno-2026-04"], "cost_overrides": {...}, "fills": ...},
  "contract": null}}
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
{"ok": true, "report": {"version": "walkforward-v2", "windows": [{"index": 0, "train_start_ts": ..., "test_end_ts": ..., "fast": 2, "slow": 8, "train": {...}, "test": {...}}, ...],
  "oos": {"trades": ..., "final_equity": ..., "total_return_pct": ..., "max_drawdown_pct": ..., "total_costs": ..., "win_rate": ..., "profit_factor": ...},
  "oos_equity_curve": [[ts, equity], ...], "benchmark": {...}, "oos_bars": 80, "total_bars": 120, "candidates_per_window": 11}}

// payoff request (legs: action buy/sell|long/short, type call/put|ce/pe, per-unit premium; optional iv)
{"action": "payoff",
 "payoff": {"spot": 100, "price_range_pct": 10, "price_steps": 21, "days_to_expiry": 7, "days_passed": 0,
   "iv_shift_pct": 10, "rate": 0.065,
   "legs": [{"action": "buy", "type": "call", "strike": 100, "premium": 6, "qty": 75, "iv": 0.15},
            {"action": "sell", "type": "call", "strike": 105, "premium": 2, "qty": 75, "iv": 0.15}]}}

// stdout
{"ok": true, "report": {"version": "payoff-v1", "spot": 100, "net_premium": 300, "expiry": [{"spot": 90, "payoff": 0, "pnl": -300}, ...],
  "max_profit": 75, "max_loss": -300, "unbounded_profit": false, "unbounded_loss": false, "breakevens": [104],
  "assumptions": [...], "greeks": {"net": {...}, "legs": [...]},
  "scenarios": {"days_passed": 0, "time_to_expiry_years": 0.0192, "spots": [...], "iv_shifts_pct": [-10, 0, 10], "pnl": [[...]], "value": [[...]]}}}

// indicators request (1..12 specs: sma|ema|rsi|atr with period, bollinger with period + optional stddev,
// macd with optional fast/slow/signal defaulting to 12/26/9, vwap with no params)
{"action": "indicators",
 "bars": [...],
 "indicators": [{"type": "sma", "period": 20}, {"type": "bollinger", "period": 20, "stddev": 2}, {"type": "macd"}]}

// stdout — each line's `values` is aligned 1:1 with bars (null before the indicator is defined)
{"ok": true, "report": {"version": "indicators-v1", "bars": 60,
  "series": [{"type": "sma", "params": {"period": 20}, "lines": [{"name": "value", "values": [null, ..., 23150.25], "latest": 23150.25}]},
             {"type": "bollinger", "params": {"period": 20, "stddev": 2.0}, "lines": [{"name": "middle", ...}, {"name": "upper", ...}, {"name": "lower", ...}]},
             {"type": "macd", "params": {"fast": 12, "slow": 26, "signal": 9}, "lines": [{"name": "macd", ...}, {"name": "signal", ...}, {"name": "histogram", ...}]}]}}
```

Indicator definitions (`src/indicators.rs`, pinned to `indicators-v1`):

- EMA is seeded with the SMA of the first `period` values; RSI and ATR use Wilder
  smoothing (RSI from index `period`, ATR seeded with the mean of true ranges
  `1..=period` excluding bar 0); Bollinger's σ is the population standard deviation
  of the same SMA window.
- `tests/indicators_golden.rs` compares every line against `tests/golden/indicators.json`
  (60 deterministic bars, tolerance 1e-8), generated by the dev-only reference script
  `tests/golden/gen_indicators_golden.mjs`.

Payoff rules (`src/payoff.rs`, pinned to `payoff-v1`):

- Up to 8 legs; `P&L(S) = Σ side·qty·(intrinsic(S) − premium)` at expiry
  (European). `net_premium` > 0 is a debit paid, < 0 a credit received.
- `max_profit` / `max_loss` are checked at spot 0, every strike and the grid;
  net long calls ⇒ unbounded upside, net short calls ⇒ unbounded loss (`null`
  plus the `unbounded_*` flags). Puts are bounded below by spot 0.
- `breakevens` solve each linear segment between strikes plus the outer right
  ray (slope = net call quantity), sorted and deduplicated.
- `greeks` + `scenarios` are present only when `days_to_expiry` is set and
  every leg carries an `iv`: BSM at remaining `T = (days_to_expiry −
  days_passed)/365`; aggregates signed and qty-scaled (vega per 1.00 vol,
  theta per year, rho per 1.00 rate). Scenarios reprice spot × IV shock
  (relative: `iv × (1 + shift)`) minus net premium — 3 IV columns when
  `iv_shift_pct > 0`, else 1.
- Costs (brokerage/STT/slippage) and early exercise are excluded and listed
  in `assumptions`.

Walk-forward rules (`src/walkforward.rs`, pinned to `walkforward-v2`):

- Non-overlapping rolling origin: windows advance by `test_bars`; the test slice
  immediately follows its training slice and is never used for selection.
- Candidates are `(fast, slow)` pairs with `fast < slow <= train_bars`; the winner
  maximises post-cost final equity on the training slice (ties → smaller fast, then
  smaller slow).
- Test windows are evaluated once each and compound (window k+1 starts from window
  k's test close); OOS curves are stitched into one curve for drawdown and returns.
- `config.cost_schedule`, `config.cost_overrides`, `config.max_participation_pct`,
  `config.exchange` and `config.commodity_class` flow into every window (MCX
  walk-forwards price with the MCX schedule); `config.contract` is rejected in walk-forward mode.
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
| `GET /healthz` | Liveness probe (always `200` while the process serves) |
| `GET /readyz` | Readiness probe with live checks: `data_dir` (temp-file write probe), `audit` (opens `AUDIT_FILE` in append mode; `disabled` when unset), `engine` (configured `ENGINE_BIN` must resolve through `exec.LookPath`; `disabled` when no engine), `database` (pings Postgres from `DATABASE_URL`; `disabled` when unset), `llm` (Ollama `GET /api/tags`; `disabled` when `OLLAMA_URL` unset) and `stt` (STT sidecar `GET /health`; `disabled` when `STT_URL` unset). `200` `{"status":"ready","version","env","checks":[{"name","ok","status","detail"}]}` with `status` `ok` \| `disabled` \| `failed` per check; `503` `{"status":"not_ready",...}` when any check fails. Failure details are generic and never echo filesystem paths or raw errors |
| `GET /api/v1/meta` | Name, version, env, execution mode (`paper-only`), `backtest_enabled`, `regime_enabled`, `walkforward_enabled`, `payoff_enabled`, `indicators_enabled`, `auth_enabled`, `accounts_enabled`, `assistant_enabled`, `llm_configured`, `stt_enabled`, optional `llm_model` and `prompt_version` (assistant prompt contract version, when enabled), plus `actor`/`scope` (API-key principal) and `account_actor`/`tenant_id`/`tenant_name`/`tenant_role` when a session cookie is active |
| `POST /api/v1/bars/import?symbol=NAME` | Import CSV bars (header optional; ts epoch s/ms/µs or IST datetime; merged by ts); response includes `rows`, `inserted`, `updated`, `total`, `meta`. Optional provenance params: `source`, `dataset`, `licence`, `entitlement`, `as_of` (RFC3339 or IST `YYYY-MM-DD[ HH:MM]`); omitted fields keep stored values; invalid provenance → `400`; audited as `bars_imported` (detail includes `source=`) |
| `GET /api/v1/bars` | List stored symbols with count, ts range and `meta` (provenance; defaults when a legacy series has none) |
| `GET /api/v1/bars/{symbol}` | All stored bars for a symbol plus its `meta` |
| `POST /api/v1/backtests` | Run a backtest (`backtest-v2`) from inline `bars` **or** a stored `symbol`; persists the run with `inputs_fingerprint`; returns `{"run_id", "report", "inputs_fingerprint"}`; audited as `backtest_run`. `config` accepts `initial_equity`, `slippage_bps`, `segment`, `exchange` (`NSE` default, `BSE`, `MCX`), `commodity_class` (`non_agri` default / `agri`, MCX only), `close_at_end`, `cost_schedule` (`auto` or a market-scoped schedule id), `cost_overrides` (9 optional rate fields), `max_participation_pct` (0, 100], and `contract` (`expiry` YYYY-MM-DD resolved to the market session close — 15:30 IST equity, 23:30 IST MCX non-agri, 17:00 IST MCX agri — or `expiry_ts`, `lots` 1..=100000, `lot_size`, `lot_changes` of `from`/`from_ts` + `lot_size`); contract mode requires `strategy.qty` and `config.qty` omitted and bars ending on or before expiry; `report.execution.market` records `equity_fno` \| `mcx_non_agri` \| `mcx_agri` |
| `GET /api/v1/backtests` | List persisted run summaries, newest first |
| `GET /api/v1/backtests/{id}` | Full persisted run (request params + report) |
| `GET /api/v1/backtests/{id}/export?format=json\|csv\|equity` | Download a persisted run as an attachment (`Content-Disposition`): `json` (default) = full run incl. strategy/config/report; `csv` = trade log (`trade_no, entry_ts, entry_time_ist, entry_price, exit_ts, exit_time_ist, exit_price, qty, gross_pnl, costs, net_pnl`); `equity` = equity curve (`ts, time_ist, equity`). IST columns use fixed +05:30. Unknown format → `400` |
| `GET /api/v1/backtests/{id}/attribution` | Regime attribution and review (`attribution-v1`) for a saved symbol-based run: reloads the symbol's stored bars, re-runs the regime classifier over that series and maps each trade to the most recent stabilized timeline point with `ts` strictly before its `entry_ts` (no look-ahead). Returns run/symbol/strategy/fingerprint, overall `trades`/`attributed`/`wins`/`losses`/`breakeven`, `win_rate` + 95% Wilson `win_rate_ci`, `gross_pnl`/`net_pnl`/`costs`/`avg_net_pnl` + 95% normal `net_pnl_ci`, bar/dataset provenance, `regime_version`/`regime_as_of_ts`/`current_states`, `dimensions` (`trend`, `volatility`, `participation`, `event`) with per-state `buckets` (`trades`, `wins`, `losses`, `breakeven`, `win_rate`, `win_rate_ci`, `gross_pnl`, `net_pnl`, `costs`, `avg_net_pnl`, `net_pnl_ci`, `share`, `sample_tier` `insufficient` <10 / `small` 10–29 / `adequate` ≥30), per-trade `trade_attribution`, `thresholds`, `warnings`, `assumptions`, `limitations`; `400` invalid id / run without report or symbol · `404` run or stored bars not found · `422` engine rejected · `502` engine failure · `503` regime engine not configured · `504` engine timeout; audited as `attribution_evaluated` |
| `POST /api/v1/regime` | Classify the regime vector for a stored `symbol` or inline `bars` (optional `config`: `min_dwell_bars`, `confidence_threshold`, `exchange`) and select a playbook; returns `{"symbol","report","playbook"}`; audited as `regime_evaluated` |
| `GET /api/v1/playbooks` | Playbook registry (`registry_version` `pb-2026.12-v1` + entries) |
| `POST /api/v1/walkforward` | Rolling walk-forward validation (`walkforward-v2`) for `ema_cross` from inline `bars` **or** a stored `symbol`: `config` (`qty` required, plus equity/slippage/segment/exchange/commodity_class/cost_schedule/cost_overrides/max_participation_pct; `contract` rejected) + `walkforward` (`train_bars`, `test_bars`, optional `fast_grid`/`slow_grid`); returns `{"symbol","report"}`; audited as `walkforward_run` |
| `POST /api/v1/payoff` | Options payoff and scenario analysis: `spot`, `legs` (`action` buy/sell|long/short, `type` call/put|ce/pe, `strike`, `premium`, `qty`, optional `iv`; aliases normalised), optional `price_range_pct`, `price_steps`, `days_to_expiry`, `days_passed`, `iv_shift_pct`, `rate`, `dividend_yield`; returns `{"report"}`; audited as `payoff_evaluated` |
| `POST /api/v1/indicators` | Indicator series (`indicators-v1`) for a stored `symbol` **or** inline `bars` plus 1..12 `indicators` specs: `sma`/`ema`/`rsi`/`atr` with `period` 1..=500, `bollinger` with `period` + optional `stddev` (0, 10], `macd` with optional `fast`/`slow`/`signal` (defaults 12/26/9, slow > fast), `vwap`; returns `{"symbol","report"}` with `values` aligned 1:1 to bars and `latest`; audited as `indicators_evaluated` |
| `POST /api/v1/journal` | Create a paper trade-journal entry (`symbol`, `side` long/short, `thesis`, optional `status` planned/open/closed, `segment`, `strategy`, `confidence` 1–5, `entry_price`, `stop_loss`, `target`, `qty`, `planned_risk`, `exit_price`, `exit_reason`, `review`, `risk_plan`, `tags`); returns `201` `{"entry"}`; audited as `journal_entry_created` |
| `GET /api/v1/journal` | List journal entries, newest first → `{"entries"}` |
| `GET /api/v1/journal/{id}` | One journal entry → `{"entry"}`; `400` invalid id · `404` not found |
| `PUT /api/v1/journal/{id}` | Replace a journal entry (same fields as create; id/created_at preserved); returns `{"entry"}`; audited as `journal_entry_updated` |
| `DELETE /api/v1/journal/{id}` | Delete a journal entry → `{"deleted": id}`; audited as `journal_entry_deleted` |
| `GET /api/v1/quality/bars` | Data-quality summary for every stored symbol → `{"symbols":[summary...], "evaluated_at"}` (read-only, not audited) |
| `GET /api/v1/quality/bars/{symbol}` | Full data-quality report for one symbol (checks, intraday gaps, missing sessions, outliers, assumptions); `400` invalid symbol · `404` not in bar store |
| `GET /api/v1/instruments` | Instrument master: built-in seed registry + custom local records → `{"instruments":[...], "count", "seed_version"}`. Filters: `q` (substring over symbol/name/ISIN/underlying/type/segment/aliases), `exchange` (NSE\|BSE\|MCX), `type` (index\|equity\|future\|option\|commodity), `underlying`; bad enum values → `400` |
| `POST /api/v1/instruments` | Create or replace a custom instrument (validated + normalized, server-managed fields ignored) → `201` when created / `200` when replaced, `{"instrument", "created"}`; `409` built-in symbol · `400` validation; audited as `instrument_saved` |
| `GET /api/v1/instruments/{symbol}` | One instrument (case-insensitive) → `{"instrument"}`; `400` invalid symbol · `404` not found |
| `DELETE /api/v1/instruments/{symbol}` | Delete a custom instrument → `{"deleted": SYMBOL}`; `409` built-in (read-only) · `400` invalid · `404` not found; audited as `instrument_deleted` |
| `GET /api/v1/calendar/day` | Session status for `?date=YYYY-MM-DD` (default today IST) and `?exchange=` (NSE default, BSE, MCX) with `?category=` (MCX only: `non_agri` default, `agri`): `is_session`, `reason` (session/holiday/weekend), hours, `prev_session`, `next_session`, `note`, and `category` echoed for MCX (omitted for equity); `400` bad date / unknown exchange / category on non-MCX or unknown category |
| `GET /api/v1/calendar/sessions` | Trading sessions in `?from=&to=` (defaults: today IST → +30 days) for `?exchange=` (NSE default, BSE, MCX) and MCX `?category=` → `{"exchange","category"?,"from","to","count","sessions":[...],"holidays":[...],"note"}`; `400` bad date / `to` before `from` / range over 366 days / bad exchange or category |
| `POST /api/v1/ingestions` | Run a licensed dataset delivery (`multipart/form-data`): a `manifest` part (or plain field) plus one `files` part per manifest file (matched by manifest path or unique basename); optional `?dry_run=true\|1\|yes` plans without writing bars or a receipt. Strict manifest (version 1; `source`, `licence`, `entitlement`, `as_of`, `exchange` NSE\|BSE\|MCX, `format` `nse-udiff-eod`\|`column-map`\|`bar-csv`, optional MCX `commodity_class`, `filters`, `remap`, `files`). EOD rows are stamped at the market's session close on their IST date; weekends/holidays, bad prices/volumes and conflicting duplicates reject the whole delivery (all-or-nothing, no partial writes). Returns the report (`rows_read/accepted/filtered/skipped/duplicate`, `inserted`, `updated`, `unchanged`, per-symbol `meta`, `receipt_id` on apply); `400` manifest/validation/upload error · `413` upload cap (65 MiB total, 32 MiB/file, 64 files) · `500` store failure; audited as `dataset_ingest_planned` / `dataset_ingested` |
| `GET /api/v1/ingestions` | List ingestion receipt summaries, newest first → `{"ingestions":[...]}` |
| `GET /api/v1/ingestions/{id}` | One full receipt (manifest + report + actor + `ingested_at`) → receipt JSON; `400` invalid id · `404` not found |
| `POST /api/v1/tradebooks` | Import a broker tradebook CSV (raw `text/csv` body; optional `?source=` and `?file_name=` provenance labels). The header is matched against common Indian broker export aliases (`symbol`/`tradingsymbol`/`instrument`, `side`/`trade_type`/`transaction_type`, `qty`/`quantity`/`filled_quantity`, `price`/`trade_price`/`avg_price`, `timestamp`/`order_execution_time`/`trade_time`/`date`, optional `order_id`, `trade_id`, `exchange`, and optional charge columns: `brokerage`, `stt`/`ctt`, `exchange_charges`/`exchange_txn`, `stamp_duty`, `sebi_fee`, `gst`, `total_charges`/`charges`/`taxes_and_charges` — a total column wins, else the total is the sum of the components); sides accept buy/b/long and sell/s/short; timestamps accept epoch s/ms/µs, RFC3339 and naive IST forms. All-or-nothing validation (1-based line numbers); identical repeated `trade_id` rows are dropped (`duplicates`), conflicting repeats and multiple timestamp columns reject the file; rows without `trade_id` are never de-duplicated; negative or non-numeric charges reject the row. Returns the stored import (counts, first/last ts, sorted `symbols`, per-fill `charges`, `charges_included`, `total_charges`, normalized `fills`); `400` invalid CSV · `413` body over 16 MiB · `500` store failure; audited as `tradebook_imported` |
| `GET /api/v1/tradebooks` | List tradebook import summaries (no fills; includes `charges_included`/`total_charges`), newest first → `{"imports":[...]}` |
| `GET /api/v1/tradebooks/{id}` | One stored import with its normalized fills (and per-fill charges when present) → import JSON; `400` invalid id · `404` not found |
| `POST /api/v1/reconcile` | Reconcile a saved backtest run against a stored tradebook: body `{"run_id","import_id"}` → `reconcile-v2` report. Fills for the run's symbol are netted flat-to-flat in timestamp order (quantity-weighted entry/exit prices, long/short, flip and open-position handling) and paired chronologically with the run's trades; reports per-pair `entry_diff`, `exit_diff`, `*_diff_bps` (diff / expected price × 10,000), `qty_diff`, `gross_diff`, `actual_charges`, `actual_net_pnl`, `costs_diff`, `net_diff`, `entry_ts_diff`, `exit_ts_diff`, quantity-weighted average diff bps, expected/actual/matched/total gross, cost and net figures, unmatched trades/trips, `open_qty`, `charges_included`, `fills_with_charges`, `actual_fill_charges`, `actual_charge_breakdown`, `run_cost_breakdown`, `total_charges_diff`, `warnings` and `assumptions`; `400` bad body / run without report or symbol · `404` run or import not found · `500`; audited as `fills_reconciled` |
| `POST /api/v1/reviews` | Create an evidence-linked execution review: body `{"run_id","import_id", optional "title","hypothesis","lesson","tags"}`. The server recomputes `reconcile-v2` and freezes run/import provenance, the full report and `reconcile_digest` (SHA-256 of the canonical report JSON); blank title defaults to `<SYMBOL> execution review`; tags are trimmed and deduped (≤10 tags, ≤40 chars each); returns `201` `{"review"}` with `revision: 1`; `400` bad body / unknown field / run without report or symbol / note validation · `404` run or import not found · `500`; audited as `review_created` |
| `GET /api/v1/reviews` | List review summaries (no evidence snapshot; includes `reconcile_version`, matched/unmatched counts, gross/net diff, `charges_included`, `has_lesson`, `revision`), newest first → `{"reviews":[...]}` |
| `GET /api/v1/reviews/{id}` | One full review with frozen evidence; re-verifies `reconcile_digest` (`500` on mismatch) → `{"review"}`; `400` invalid id · `404` not found |
| `PUT /api/v1/reviews/{id}` | Replace editable notes only (`title`, `hypothesis`, `lesson`, `tags`): bumps `revision`, advances `updated_at`, leaves evidence/run/import/symbol untouched; unknown fields (including immutable ones) → `400`; `404` not found; returns `{"review"}`; audited as `review_updated` |
| `DELETE /api/v1/reviews/{id}` | Delete a review → `{"deleted": id}`; `400` invalid id · `404` not found; audited as `review_deleted` |
| `POST /api/v1/watchlists` | Create a named research symbol list: body `{"name", optional "description", "symbols":[...]}`. Symbols are trimmed, uppercased, validated with the bar-symbol rules, deduplicated and capped at 100; name is required (≤80 chars), description ≤500 chars; returns `201` `{"watchlist"}` with `revision: 1`; `400` validation / unknown field · `500`; audited as `watchlist_created` |
| `GET /api/v1/watchlists` | List all watchlists sorted by name (case-insensitive) → `{"watchlists":[...],"count":n}` |
| `GET /api/v1/watchlists/{id}` | One watchlist → `{"watchlist"}`; `400` invalid id · `404` not found |
| `PUT /api/v1/watchlists/{id}` | Update a watchlist: empty/omitted `name` keeps the current name, `description` replaces (empty clears), omitted `symbols` keeps the list while `[]` clears it; bumps `revision` and `updated_at`; unknown fields → `400`; returns `{"watchlist"}`; audited as `watchlist_updated` |
| `DELETE /api/v1/watchlists/{id}` | Delete a watchlist → `{"deleted": id}`; `400` invalid id · `404` not found; audited as `watchlist_deleted` |

Multi-tenant accounts (Postgres; session cookie `mp_session` — HttpOnly, SameSite=Lax, `Secure` in production):

| Route | Purpose |
|---|---|
| `POST /api/v1/account/register` | Public signup (no API key required): `{"email","name","password","tenant_name"?}`. Creates a user plus an owner workspace and sets the session cookie; returns `201` `{"user","tenant","role","memberships"}`; `400` validation · `409` duplicate email · `503` accounts not configured; audited as `account_registered` |
| `POST /api/v1/account/login` | Public sign-in `{"email","password"}`; verifies the PBKDF2 verifier in constant time and rotates the session cookie → `200` account payload; `401` invalid credentials · `503`; audited as `account_login` |
| `POST /api/v1/account/logout` | Revoke the active session token and clear the cookie → `{"logged_out":true}`; `401`; audited as `account_logout` |
| `GET /api/v1/account/me` | Active session account payload (`401` login required) |
| `POST /api/v1/account/tenants` | Create a workspace (caller becomes owner) and switch the session to it → `201` account payload; audited as `tenant_created` |
| `POST /api/v1/account/switch-tenant` | Switch active workspace `{"tenant_id"}`; caller must be a member → account payload; `403` not a member; audited as `tenant_switched` |
| `GET /api/v1/account/members` | Current workspace members → `{"members","count","tenant_id"}` (any member may read) |
| `POST /api/v1/account/members` | Add a registered user by email `{"email","role"}`; owners may grant any role, admins only member/viewer → `201` `{"member"}`; `403` role limit · `404` unknown email · `409` already a member; audited as `member_added` |
| `PUT /api/v1/account/members/{userId}` | Change a member role `{"role"}`; enforces role limits and protects the last owner (`409`) → `{"member"}`; audited as `member_updated` |
| `DELETE /api/v1/account/members/{userId}` | Remove a member (role limits + last-owner guard) → `{"removed": userId}`; audited as `member_removed` |

Research assistant chat + speech-to-text (session cookie; viewer role is read-only):

| Route | Purpose |
|---|---|
| `GET /api/v1/assistant/conversations` | List the signed-in user's conversations in the active workspace → `{"conversations","count"}` |
| `POST /api/v1/assistant/conversations` | Create a conversation `{"title"?}` → `201` `{"conversation"}`; viewer `403`; audited as `assistant_conversation_created` |
| `GET /api/v1/assistant/conversations/{id}` | Conversation detail with messages (scoped by tenant + user) → detail JSON; `404` missing/out of scope |
| `DELETE /api/v1/assistant/conversations/{id}` | Delete own conversation → `{"deleted": id}`; viewer `403`; audited as `assistant_conversation_deleted` |
| `POST /api/v1/assistant/messages` (or `POST /api/v1/assistant/conversations/{id}/messages`) | Send `{"conversation_id"?,"content"}` (content ≤4000 runes; blank/omitted id auto-creates a conversation). Stores the user message, calls Ollama `POST /api/chat` or falls back to a safe rules-based reply, appends the disclaimer and stores the assistant message → `201` `{"conversation","user_message","assistant_message","source"}` with `source` `model` \| `fallback`; viewer `403`; `400` validation · `502` generic upstream error · `503` assistant unavailable; audited as `assistant_message_sent` |
| `POST /api/v1/assistant/transcribe` | Multipart audio field `audio` (≤10 MiB, safe extension/content-type allow-list) proxied to `STT_URL/transcribe` → `{"text","language","language_probability","duration","model"}`; viewer `403`; `400`/`413`/`415` upload validation · `422` no speech · `502` generic upstream error · `503` STT not configured; audited as `assistant_transcribed` |
| `POST /api/v1/assistant/messages/{id}/feedback` | Upsert `{"rating":"up"\|"down","reason"?}` (note ≤1000 runes) for one own assistant message; one row per tenant+user+message → `{"feedback"}`; viewer `403`; `400` validation · `404` message not found/out of scope/not an assistant message; audited as `assistant_feedback_recorded` |
| `GET /api/v1/assistant/memory` | List the signed-in user's saved workspace memory notes (newest first) → `{"items","count","limit":20}` (viewer may read) |
| `POST /api/v1/assistant/memory` | Add a memory note `{"content"}` (≤600 runes, max 20 per user+workspace) → `201` `{"item"}`; viewer `403`; `400` validation/limit; audited as `assistant_memory_added` |
| `PUT /api/v1/assistant/memory/{id}` | Replace a memory note `{"content"}` → `{"item"}`; viewer `403`; `400` validation · `404` missing/out of scope; audited as `assistant_memory_updated` |
| `DELETE /api/v1/assistant/memory/{id}` | Delete a memory note → `{"deleted": id}`; viewer `403`; `400`/`404`; audited as `assistant_memory_deleted` |

Local persistence (MVP, no external services): `DATA_DIR/bars/<symbol>.csv` (atomic
rewrite on merge) with `DATA_DIR/bars/<symbol>.meta.json` (dataset provenance, atomically
written), `DATA_DIR/runs/<id>.json`, `DATA_DIR/journal/<id>.json`,
`DATA_DIR/instruments/<SYMBOL>.json` (custom instruments; atomically written),
`DATA_DIR/ingestions/<receipt_id>.json` (immutable ingestion receipts),
`DATA_DIR/tradebooks/<import_id>.json` (immutable broker tradebook imports),
`DATA_DIR/reviews/<id>.json` (evidence-linked execution reviews),
`DATA_DIR/watchlists/<id>.json` (named research symbol lists) and
`DATA_DIR/holidays.txt` (optional exchange-holiday calendar for quality checks and the
session calendar). Account-backed API requests read/write an isolated workspace root at
`DATA_DIR/tenants/<tenant_id>/` with the same store subdirectories (`bars/`, `runs/`,
`tradebooks/`, `journal/`, `reviews/`, `watchlists/`, `instruments/`, `ingestions/`,
`ingest-journal/`); tenant IDs are server-derived and validated as canonical
`ten-YYYYMMDDTHHMMSSZ-xxxxxxxx`. The unscoped `DATA_DIR` root stores are used only by
the legacy no-account single-user/CLI mode (`DATABASE_URL` empty) and are never copied or
assigned to a workspace automatically. Accounts and assistant conversations live in
Postgres when `DATABASE_URL` is set (see below).

Dataset provenance (`internal/bars` metadata sidecar, Stage-1 data-adapter metadata):

- Fields: `source`, `dataset`, `licence`, `entitlement` (free text, trimmed; limits 80 /
  40 / 200 / 80 chars, no control characters), `as_of` (source cut-off; normalized to UTC
  RFC3339), `imported_at` (server-stamped UTC RFC3339 on every import), `fingerprint`
  (SHA-256 hex of the exact canonical CSV stored on disk), `bars`, `first_ts`, `last_ts`.
- Declared on import via query params (`source=…&licence=…&entitlement=…&dataset=…&as_of=…`).
  Omitted fields keep the previously stored value; values never declared read
  `unspecified`. Every import (including corrections and legacy clients) refreshes
  `imported_at`, `fingerprint` and the bar range.
- A missing sidecar for an existing CSV returns defaults (legacy series); a corrupt
  sidecar fails the request instead of silently resetting provenance. Invalid provenance
  rejects the import before any data or metadata is written.

Synthetic EOD dataset (`internal/synthdata` + `cmd/seed-demo`, generator `eod-synth-v1`):

- Real exchange/vendor data is licensed and not redistributed with the repo, so the
  prototype ships a deterministic, clearly fictional daily dataset. It is for demos,
  smoke tests and UI/backtest prototyping only — never for trading decisions.
- Two built-in specs (`synthdata.Specs()`): `SIMNIFTY` (simulated broad-market index:
  start 23000, drift 9%/yr, vol 15%/yr, base volume 150000) and `SIMSTOCK` (simulated
  single stock: start 1450, drift 18%/yr, vol 28%/yr, base volume 800000).
- `Generate` walks `sessions` weekday sessions (no holiday file, so output is identical
  on any machine) ending on or before the `-end` date at the 15:30 IST close. Each bar is
  a lognormal close-to-close move with an overnight gap, wick tails, two-decimal prices,
  enforced OHLC invariants (high ≥ open/close ≥ low) and integer volume scaled by the
  day's move. Randomness is splitmix64 seeded from FNV-1a of `eod-synth-v1:<SYMBOL>` —
  same inputs ⇒ byte-identical CSV and fingerprint. Bump `Version` if the path changes.
- Seeding goes through the normal bar store (`bars.ImportCSVWithMeta`) with explicit
  provenance: `source=synthetic-generator`, `dataset=eod-daily-sim`, `licence=CC0-1.0`,
  `entitlement=synthetic-simulation`, `as_of` = UTC instant of the last bar's close
  (e.g. `2026-12-24T10:00:00Z`), plus the usual `imported_at` and SHA-256 `fingerprint`.
  Re-running with the same inputs is an idempotent merge (`inserted 0`, `updated 0`,
  identical fingerprint, refreshed `imported_at`).

```bash
# from services/api-go: seed DATA_DIR/bars (default -data $DATA_DIR or ./data);
# add -tenant <tenant_id> to target DATA_DIR/tenants/<tenant_id>/bars
go run ./cmd/seed-demo -data ./data -sessions 250 -end 2026-12-24 -csv ./demo-csv
# prints JSON: {"version":"eod-synth-v1","source":"synthetic-generator","dataset":"eod-daily-sim",
#   "licence":"CC0-1.0","entitlement":"synthetic-simulation","end":"2026-12-24","sessions":250,
#   "symbols":[{"symbol":"SIMNIFTY","name":"Simulated broad-market index","bars":250,"inserted":250,
#   "updated":0,"total":250,"first_ts":...,"last_ts":...,"fingerprint":"<sha256>","as_of":"2026-12-24T10:00:00Z",...},...]}
```

Flags: `-data` (data root containing `bars/`), `-sessions` (1..2000, default 250),
`-end` (`YYYY-MM-DD` IST, default `2026-12-24`), `-csv` (optional directory that also
receives the generated `<SYMBOL>.csv` inputs; byte-identical to the stored CSV).

Licensed dataset ingestion pipeline (`internal/ingest` + `cmd/ingest`):

- Every delivery is described by a manifest (strict JSON, unknown fields rejected):
  `manifest_version` (1), `source`, `licence`, `entitlement`, `as_of` (all required — no
  undeclared-terms data), `exchange` (NSE | BSE | MCX), optional `commodity_class`
  (`non_agri` default / `agri`, MCX only), `format`, optional `filters` (column/value
  allow-list), `remap` (vendor ticker → valid store symbol) and `files` (relative paths
  inside the manifest directory; no absolute paths or `..`).
- Formats: `nse-udiff-eod` (NSE UDiFF bhavcopy columns `TckrSymb`, `TradDt`, `OpnPric`,
  `HghPric`, `LwPric`, `ClsPric`, `TtlTradgVol` — verify column names against the actual
  vendor file; NSE/BSE only), `column-map` (manifest `columns` names for any vendor,
  including MCX; `volume` optional) and `bar-csv` (verbatim bar CSV parsed by
  `bars.ParseCSV`, symbol from `files[].symbol` or the upper-cased file basename).
- EOD rows are stamped at the session close of the manifest exchange/category on the
  row's IST date (15:30 NSE/BSE equity and F&O, 23:30 MCX non-agri, 17:00 MCX agri);
  rows dated on weekends/holidays (per `DATA_DIR/holidays.txt`), with non-positive
  prices, inconsistent OHLC or negative volume are rejected. Blank/all-zero price rows
  (no trade) are counted as `rows_skipped`, filtered rows as `rows_filtered`, identical
  repeats as `rows_duplicate`; duplicate timestamps with differing OHLCV are a
  validation error.
- Validation is all-or-nothing: if any manifest, file or row is invalid, no symbol is
  written and no receipt is produced. If a store write or the receipt write fails after
  validation, every symbol already written (CSV and metadata sidecar) is rolled back to
  its pre-delivery state before the error is returned; deliveries in one process are
  serialized. Dry run reports the same counts without writing bars or a receipt and
  surfaces corrupt existing sidecars just like apply. Corrections are reported as
  `updated`, identical re-deliveries as `unchanged`.
- Receipts are immutable JSON at `DATA_DIR/ingestions/<receipt_id>.json`; ids look like
  `ing-<UTC yyyymmddThhmmssZ>-<8 hex sha256 of the normalized manifest + file bytes>`,
  reserved with an exclusive create so concurrent writers can never overwrite a receipt,
  with a `-2`, `-3`… suffix when the same delivery is applied again within the same
  second. Audited as `dataset_ingest_planned` (dry run) and `dataset_ingested` (apply).
- HTTP: `POST /api/v1/ingestions` (multipart: `manifest` part or field + one `files`
  part per file, matched by manifest path or unique basename; `?dry_run=true`), upload
  caps 65 MiB total / 32 MiB per file / 64 files. CLI:
  `go run ./cmd/ingest -manifest manifest.json [-dry-run] [-tenant ten-...]` reads files
  relative to the manifest, honours `DATA_DIR`/`AUDIT_FILE`, and prints the same report
  JSON (actor `cli`). `-tenant` targets `DATA_DIR/tenants/<tenant_id>/` and records the
  tenant ID on receipts, journals and audit events; when `DATABASE_URL` is configured
  `-tenant` is required (the CLI fails closed instead of writing the legacy root).

Real broker market-data adapters (`internal/marketdata` + `cmd/fetch-bars`):

- Pull historical OHLCV bars from a broker API and merge them into `DATA_DIR/bars`
  (or `DATA_DIR/tenants/<tenant_id>/bars` with `-tenant`) through the normal bar store
  (`ImportCSVWithMeta`), with provenance and audit. The
  adapters are read-only and paper-only: they never place orders, stream live ticks or
  fetch news.
  - `dhan` — DhanHQ v2 charts: daily `/v2/charts/historical`, intraday
    `/v2/charts/intraday` (1m, 5m, 15m, 25m, 60m; at most 90 calendar days per request,
    chunked automatically).
  - `angelone` — Angel One SmartAPI historical candles: daily + 1m, 3m, 5m, 10m, 15m,
    30m, 60m (30-day intraday chunks, 2000-day daily chunks). When no JWT is supplied,
    the CLI logs in with client code + PIN + TOTP (RFC 6238 HMAC-SHA1, 6 digits, 30s)
    before fetching.
- Credentials come only from the environment, never flags: `DHAN_ACCESS_TOKEN`
  (optional `DHAN_BASE_URL`); `ANGEL_ONE_API_KEY`, `ANGEL_ONE_CLIENT_CODE`,
  `ANGEL_ONE_PIN`, `ANGEL_ONE_TOTP_SECRET` (optional `ANGEL_ONE_JWT_TOKEN`,
  `ANGEL_ONE_BASE_URL`). Keep them in an untracked `chmod 600` env file; they are
  never written to bars, metadata, reports or audit, and errors redact them.
- Provenance is fail-closed: `-licence` and `-entitlement` are required and recorded
  in `<symbol>.meta.json`; `-dataset` defaults to `<provider>-<interval>` and `-as-of`
  defaults to the fetch time (UTC). Source labels are `dhanhq-v2-charts` and
  `angelone-smartapi-historical`. Missing licence/entitlement fails before any network
  call.
- On apply the report JSON lists `provider`, `source`, `symbol`, `interval`, `rows`,
  `fetched`, `inserted`, `updated`, `unchanged`, `total`, `first_ts`, `last_ts` and the
  stored `meta`; `-dry-run` computes the same merge counts without writing bars,
  metadata or audit. Audit actions: `bars_fetched` / `bars_fetch_planned` (actor `cli`).
  The container image also ships `/app/bin/mp-fetch-bars`.

What you need from your side:

- **DhanHQ**: a Dhan trading account and an active DhanHQ **Data APIs** subscription
  (₹499/month + GST; Data APIs Pro ₹999/month + GST — check current pricing). Generate
  an access token at web.dhan.co → Profile → Trading & Data APIs (individual token is
  valid 24h; API key/secret + OAuth consent is valid 12 months). Look up
  `security-id`, `exchange-segment` and `instrument` in the Dhan instrument master CSV.
  Static IP whitelisting applies to order APIs, not historical charts. Data API limits:
  5 requests/sec and 100,000/day.
- **Angel One**: an Angel One trading/demat account, a SmartAPI app (`API key`) created
  at smartapi.angelone.in, your client code, 4-digit PIN, and the TOTP secret enrolled
  for the account. SmartAPI is included with the account; sessions expire daily, which
  is why the CLI performs TOTP login per run. Use the exchange and symbol token from
  the Angel One instrument master JSON. Historical requests are chunked
  (`30` days intraday / `2000` days daily).
- **Licensing**: broker API credentials cover your own account/personal research use
  under that broker's terms; they do **not** grant redistribution or multi-user SaaS
  rights. Serving data to other users or redistributing it needs an exchange or
  authorised-vendor licence (NSE/BSE/MCX; e.g. TrueData, Global Datafeeds, or licensed
  files through `internal/ingest`). State the actual terms in `-licence` /
  `-entitlement`. Zerodha Kite Connect (paid add-on + daily login token) and live tick
  WebSocket feeds are not wired yet.

```bash
# Dhan daily (from services/api-go; env from an untracked mode-600 file)
export DHAN_ACCESS_TOKEN=...   # never commit
go run ./cmd/fetch-bars -provider dhan -symbol RELIANCE -interval daily \
  -from 2026-01-01 -to 2026-12-24 \
  -security-id 2885 -exchange-segment NSE_EQ -instrument EQUITY \
  -licence "DhanHQ Data APIs subscription" -entitlement "personal research"

# Dhan 5-minute index bars (auto-chunked into <=90-day windows)
go run ./cmd/fetch-bars -provider dhan -symbol NIFTY -interval 5m \
  -from 2026-10-01 -to 2026-12-24 \
  -security-id 13 -exchange-segment IDX_I -instrument INDEX \
  -licence "DhanHQ Data APIs subscription" -entitlement "personal research" -dry-run

# Angel One daily (TOTP login handled by the CLI; env vars as above)
export ANGEL_ONE_API_KEY=... ANGEL_ONE_CLIENT_CODE=... ANGEL_ONE_PIN=... \
  ANGEL_ONE_TOTP_SECRET=...
go run ./cmd/fetch-bars -provider angelone -symbol RELIANCE -interval daily \
  -from 2026-01-01 -exchange NSE -symbol-token 3045 \
  -licence "Angel One SmartAPI account data" -entitlement "personal research"
```

Flags: `-provider dhan|angelone`, `-symbol`, `-from` (required YYYY-MM-DD IST),
`-to` (default today IST), `-interval` (default `daily`), `-dataset`, `-licence`,
`-entitlement`, `-as-of`, `-dry-run`; Dhan: `-security-id`, `-exchange-segment`,
`-instrument`, `-expiry-code` (default 0), `-oi`; Angel One: `-exchange`,
`-symbol-token`, `-tenant` (workspace ID; required when `DATABASE_URL` is configured).
It honours `DATA_DIR`/`AUDIT_FILE` like `cmd/ingest`. Unit tests use `httptest` mock
provider servers and the RFC 6238 TOTP test vector; CI never calls live provider APIs.

Broker tradebook import and fill reconciliation (`internal/fills`, Evidence Loop step 4):

- A tradebook is a CSV with a header row, matched unedited against common Indian broker
  export column names (spaces/hyphens normalized to `_`, upper/lower case, BOM ignored):
  required `symbol` (`tradingsymbol`, `trading_symbol`, `instrument`, `scrip`,
  `scripsymbol`, `scrip_symbol`), `side` (`trade_type`, `transaction_type`, `type`,
  `buy_sell`, `buy/sell`, `direction`), `quantity` (`qty`, `trade_qty`,
  `filled_quantity`, `fill_qty`, `order_qty`, `size`), `price` (`trade_price`,
  `fill_price`, `avg_price`, `average_price`, `executed_price`, `execution_price`) and
  one timestamp column (`timestamp`, `executed_at`, `execution_time`,
  `order_execution_time`, `trade_time`, `fill_time`, `datetime`, `date_time`,
  `trade_date`, `date`, `time`; several timestamp columns are rejected — keep one combined
  column); optional `order_id`, `trade_id` and `exchange` (`exch`), unknown columns are
  ignored.
- Optional broker charges: `brokerage`, `stt` (`ctt`, `stt_ctt`), `exchange_charges`
  (`exchange_txn`, `txn_charges`, `transaction_charges`), `stamp_duty` (`stamp`),
  `sebi_fee` (`sebi`), `gst` (`igst`) and a total (`total_charges`, `charges`,
  `total_taxes_and_charges`, `taxes_and_charges`, `total_costs`). Blank cells (`-`, `na`)
  are treated as absent, negative or non-numeric values reject the row. When a total cell
  is filled it is authoritative; otherwise the total is the sum of the components. A row
  with no charge cell carries no `charges` object; imports record `charges_included` and
  `total_charges`.
- Values: symbols are upper-cased and cleaned against `^[A-Z0-9][A-Z0-9._&-]{0,47}$`
  (looser than the bar-store rule so broker symbols like `M&M-L` parse); sides accept
  buy/b/long and sell/s/short; quantity and price must be positive finite numbers;
  timestamps accept epoch seconds/milliseconds/microseconds, RFC3339 and naive IST forms
  `YYYY-MM-DD[ HH:MM[:SS]]`, `YYYY-MM-DDTHH:MM[:SS]`, `DD-MM-YYYY[ HH:MM[:SS]]`.
- Parsing is all-or-nothing: any invalid row rejects the whole file with its 1-based line
  number; files are capped at 200,000 rows and uploads at 16 MiB. Rows sharing a
  `trade_id` are de-duplicated when identical (`duplicates` count) and rejected when they
  conflict; rows without a `trade_id` are never de-duplicated. Accepted fills keep file
  order.
- Imports are immutable JSON at `DATA_DIR/tradebooks/<import_id>.json`; ids look like
  `tb-<UTC yyyymmddThhmmssZ>-<8 hex sha256 of the normalized fills + source>`, created
  with an exclusive create and a `-2`, `-3`… suffix when the same delivery repeats in the
  same second. `source` / `file_name` query labels are optional provenance (truncated to
  120 / 255 chars). Audited as `tradebook_imported` (subject import id, detail with row
  counts, symbols and source).
- Round trips (`fills.RoundTrips`): fills for one symbol are stable-sorted by timestamp
  and netted flat-to-flat; entry and exit prices are quantity-weighted averages of the
  fills that built and closed the position; same-side fills add to the open position, an
  opposite fill that exceeds it closes the position and flips the remainder into a new one
  at the same timestamp and price. A position still open at the end of the fills is not a
  round trip: its quantity is returned as `open_qty` with a warning. Fill charges are
  allocated pro-rata by quantity (a fill split across round trips by a flip or partial
  exit splits its charges the same way); `net_pnl = gross_pnl − charges`, and charges on
  fills left in an open position are excluded.
- Reconciliation (`POST /api/v1/reconcile`, `reconcile-v2`): only fills for the run's
  symbol are used (other symbols are counted in `other_symbol_fills` / `other_symbols` with
  a warning); actual round trips are paired with the run's expected trades in chronological
  order by index, so the first `min(expected, actual)` trades pair and the rest are
  reported as `unmatched_expected_trades` / `unmatched_actual_trips`. Diffs are actual
  minus expected (positive entry diff = higher buy price, positive exit diff = higher sell
  price); bps = diff / expected price × 10,000; averages are quantity-weighted over matched
  pairs by expected qty (actual qty fallback). `costs_diff` = actual charges − expected
  costs and `net_diff` = actual net P&L − expected net P&L per pair; totals cover all
  expected vs all actual trades and costs/net (matched totals are also reported
  separately). `total_charges_diff` = actual fill charges over all symbol fills − total
  modelled costs over all run trades; `actual_charge_breakdown` sums the six charge
  components over the symbol fills and `run_cost_breakdown` echoes the run's modelled
  breakdown. When the import has no charges for the symbol, `charges_included` is false,
  actual charges are zero (not a zero-cost result), the breakdowns are omitted and a
  warning states that the net comparison is unavailable; partial charges warn that missing
  fills are treated as zero; unmatched trades or open positions warn that the charge
  comparison scope covers all fills and trades. The report carries `warnings` (other-symbol
  fills ignored, no fills for symbol, run has no trades, open position, unmatched counts,
  charge availability/scope) and nine `assumptions` strings verbatim. Audited as
  `fills_reconciled` (subject run id, detail with import id, symbol, counts, gross diff,
  whether charges were included and net diff). Note: the "backtest expects trades on the
  same side/order as the broker fills" pairing is positional — a skipped trade shifts
  every later pair, which surfaces as large `entry_ts_diff` values and unmatched counts.

Execution review rules (`internal/reviews`):

- `POST /api/v1/reviews` links a saved run (`run_id`) with a stored tradebook
  import (`import_id`), recomputes `fills.Reconcile` server-side and freezes the
  result as immutable evidence: `symbol`, run provenance (`created_at`,
  `strategy`, `inputs_fingerprint`), import provenance (`imported_at`, `source`,
  `file_name`, `rows`, `accepted`, `duplicates`, `charges_included`,
  `total_charges`), the full `reconcile-v2` report and `reconcile_digest` — the
  SHA-256 hex of the canonical JSON encoding of that report. Every `GET` re-hashes
  the stored report and returns `500` if it no longer matches.
- Editable notes: `title` (defaults to `<SYMBOL> execution review`, ≤120 chars),
  `hypothesis` and `lesson` (≤4000 chars each), `tags` (trimmed, deduped
  case-insensitively, ≤10 tags of ≤40 chars). `PUT /api/v1/reviews/{id}` replaces
  only the notes, preserves evidence/run/import/symbol/created_at, bumps
  `revision` (starts at 1) and advances `updated_at` (never backwards). Any other
  JSON field (e.g. `run_id`, `revision`, `evidence`) is rejected with `400`
  (`unknown field`).
- Errors: `400` invalid id / bad body / unknown field / run without report or
  symbol / note validation · `404` run, import or review not found · `500` store
  failure or evidence digest mismatch. Bodies must be a single JSON object of at
  most 1 MiB. Reviews are stored one JSON file per review at
  `DATA_DIR/reviews/<id>.json` (atomic temp+rename); ids look like
  `rv-<UTC yyyymmddThhmmssZ>-<8 hex>`. `GET /api/v1/reviews` lists summaries (no
  evidence snapshot), newest first. Audited as `review_created` (subject id,
  detail with run, import, symbol, matched count, charge flag, net diff and
  digest prefix), `review_updated` (revision, lesson flag, tag count) and
  `review_deleted`.

Watchlist rules (`internal/watchlists`):

- A watchlist stores `id`, `name` (required, trimmed, ≤80 chars), optional
  `description` (trimmed, ≤500 chars), ordered `symbols` and
  `created_at`/`updated_at`/`revision`/`actor`. Symbols are trimmed, uppercased,
  validated with `bars.ValidSymbol` (letters/digits/`._-`, ≤32 chars), deduped
  case-insensitively and capped at 100; blank entries are dropped. An empty
  symbol list is stored as `null`.
- `PUT /api/v1/watchlists/{id}` treats a blank `name` as "keep existing", always
  replaces `description` (empty clears it) and only replaces `symbols` when the
  JSON field is present (`[]` clears, omitted preserves). Every successful update
  bumps `revision`. `actor` is resolved server-side from the API key and cannot
  be spoofed (`id`/`actor` in the body are rejected as unknown fields).
- Stored one JSON file per watchlist at `DATA_DIR/watchlists/<id>.json`
  (atomic temp+rename); ids look like `wl-<UTC yyyymmddThhmmssZ>-<8 hex>`.
  `GET /api/v1/watchlists` returns full watchlists sorted by lowercased name.
  Audited as `watchlist_created`, `watchlist_updated` (revision + symbol count)
  and `watchlist_deleted`.

API-key authentication (`internal/auth`):

- `API_KEYS` is a comma-separated list of `actor:scope:secret` entries (spaces
  around fields are trimmed). Actors match `^[a-z0-9][a-z0-9._-]{0,39}$`;
  scopes are `read` (safe methods `GET`, `HEAD`, `OPTIONS`) and `write` (any
  method); secrets are 16–512 characters with no whitespace or control chars.
  Duplicate actors and duplicate secrets are rejected. Errors identify the entry
  number/actor only and never echo a secret.
- Auth is enabled whenever `API_KEYS` is non-empty. An empty value disables
  static API-key auth outside production; `APP_ENV=production` without keys fails
  startup, and any malformed `API_KEYS` fails startup with `api_config_invalid`.
  When `DATABASE_URL` is configured, file-backed research endpoints still require
  a session or API key (`401 authentication_required`) so unauthenticated callers
  are never bound to the sole workspace. Secrets are
  SHA-256 hashed in memory and compared in constant time across all configured
  keys; tokens are never written to logs, audit events or responses.
- Every `/api/*` request requires a key; `/healthz` and `/readyz` stay public so
  orchestrators can probe the process. Credentials are read from
  `Authorization: Bearer <secret>` (preferred) or `X-API-Key: <secret>`
  (fallback). When both are supplied the `Authorization` header wins; a
  malformed or non-Bearer `Authorization` header is treated as an invalid key.
  Missing key → `401 {"error":"missing API key"}`; unknown/malformed key →
  `401 {"error":"invalid API key"}`; both carry
  `WWW-Authenticate: Bearer realm="marketpulse"`. A `read` key calling a
  state-changing method → `403 {"error":"API key is read-only"}`.
- Actor attribution: when authenticated, `actorFor(r)` resolves the key's actor
  and every handler audit event, ingest receipt/audit, tradebook import, fill
  reconciliation audit and review/watchlist creators record it. With auth disabled (or
  still on non-API callers) the actor falls back to `api`.
- `GET /api/v1/meta` always reports `auth_enabled`; authenticated calls also
  include `actor` and `scope`. `/readyz` includes a fourth `auth` check:
  `{ok:true,status:"ok",detail:"API key required"}` when enabled, or
  `{ok:true,status:"disabled",detail:"API_KEYS not configured; /api/* is unauthenticated"}`
  when disabled.
- The web header has an API-key control (stored in browser `localStorage` as
  `mp_api_key`, sent as `Authorization: Bearer` on all API fetches, reloads on
  save/clear). Run export buttons fetch the download with the same header and
  trigger a blob download, so exports keep working when auth is enabled.

Example with two keys (one read-only, one writer):

```bash
cd services/api-go
API_KEYS='reader:read:read-secret-0123456789,trader:write:write-secret-0123456789' \
  ENGINE_BIN=../engine-rs/target/debug/mp-engine PORT=8080 go run ./cmd/api
curl -s -H "Authorization: Bearer read-secret-0123456789" http://localhost:8080/api/v1/meta
curl -s -X POST -H "X-API-Key: write-secret-0123456789" -H 'Content-Type: application/json' \
  -d '{"symbol":"NIFTY","side":"long","thesis":"ORB long"}' http://localhost:8080/api/v1/journal
```

Readiness and backups (`internal/backup`, `cmd/backup`):

- `GET /readyz` runs four probes on every call and returns `200` when all pass or
  `503` with `status: not_ready` otherwise. `data_dir` creates and removes a temp file
  under `DATA_DIR` (creating the directory if missing); `audit` opens `AUDIT_FILE` in
  append mode (reported `disabled` when the variable is empty); `engine` resolves the
  configured `ENGINE_BIN` via `exec.LookPath` without starting a process (`disabled`
  when the API has no engine, which keeps `/api/v1/backtests` at `503`); `auth`
  reports whether API-key auth is enforced (`ok`) or disabled. `version` and
  `env` echo `APP_VERSION` / `APP_ENV`. `/healthz` stays liveness-only.
- `mp-backup create -data DATA_DIR [-audit AUDIT_FILE] -out ARCHIVE [-version V] [-include-postgres] [-pg-url-env NAME] [-pg-dump-bin pg_dump] [-key-file KEYFILE]`
  writes a gzip tar archive: the first entry is `backup-manifest.json`
  (`format_version` 1, `created_at`, `app_version`, `file_count`, `total_bytes`,
  sorted `files` of `{path, size, sha256}`), followed by every regular file under
  `DATA_DIR` as `data/<rel>` and, when present, the audit log as `audit.jsonl`.
  If `AUDIT_FILE` is inside `DATA_DIR` (the container default
  `/data/audit.jsonl`) it is archived once as `audit.jsonl` and skipped in the
  `DATA_DIR` walk. Files are hashed while planning and re-hashed while streaming
  (a file modified mid-backup fails the command). Symlinks and other non-regular
  entries are rejected. Output is written to a temp file and renamed; an existing
  output path is refused.
- `mp-backup verify -in ARCHIVE [-key-file KEYFILE]` validates the whole archive without extracting:
  manifest must be the first entry, `format_version` must be 1, counts/totals must
  match, paths may only be `audit.jsonl` or clean forward-slash `data/<rel>` paths
  (no absolute paths, backslashes, `.`/`..` segments, duplicates or the reserved
  manifest name), entries must be regular files matching the manifest size and
  SHA-256, no listed file may be missing or extra entries present, and the gzip
  stream is drained so a truncated trailer or trailing data is rejected. Failures
  wrap `backup.ErrInvalidArchive`.
- `mp-backup restore -in ARCHIVE -dest NEW_DIR [-key-file KEYFILE] [-restore-postgres] [-pg-url-env NAME] [-pg-restore-bin pg_restore]` requires a destination that does
  not exist yet, streams into a sibling staging directory while checking every
  path, size and checksum, and renames it into place only after full validation;
  on failure the staging directory is removed and nothing is written outside
  `NEW_DIR`. The restored layout is `NEW_DIR/data/...` plus `NEW_DIR/audit.jsonl`,
  so the restored service runs with `DATA_DIR=NEW_DIR/data` and
  `AUDIT_FILE=NEW_DIR/audit.jsonl`. With `-restore-postgres`, `postgres.dump` must
  be present and is restored with `pg_restore --single-transaction --exit-on-error`
  against the database URL env. Empty directories are not archived; empty
  reviews/journal/tradebook stores are recreated on demand.
- Every subcommand prints the archive manifest as JSON to stdout; exit codes are
  `0` ok, `1` failure, `2` usage. The CLI does not call the API and does not append
  audit events itself.
- Backup scope and limits: archives cover the local `DATA_DIR` stores and the
  audit log. With `-include-postgres` (and `-pg-url-env` naming an env var holding
  the database URL) `mp-backup` captures `pg_dump` into the archive as
  `postgres.dump`; `restore -restore-postgres -pg-url-env NAME` applies it with
  `pg_restore --single-transaction --exit-on-error`. Without that flag PostgreSQL
  accounts/sessions and assistant conversations/feedback/memory are not archived:
  take a `pg_dump`/snapshot and the file archive at the same recovery point and
  document both in the restore runbook.
  The archive is not a globally consistent snapshot across live multi-file writes:
  quiesce the single API writer or snapshot the volume. Encryption and
  authentication are optional via `-key-file` (32-byte raw/hex/base64 AES-256-GCM
  key stored outside the archive). Encrypted format `MPBAE2` binds a random
  per-archive ID, chunk index and final-chunk marker into every chunk AAD so
  reordering, truncation, appended frames and chunks swapped between archives are
  rejected (older encrypted archives are rejected and must be recreated).
  Unencrypted archives are unsigned: the SHA-256 manifest detects accidental
  corruption, not a malicious rewrite, so store them with access control/encryption
  and an independently protected digest. Restore into a new destination with no
  API process running; restore Postgres with the same backup/restore runbook.

Example backup and recovery cycle:

```bash
cd services/api-go
go run ./cmd/backup create -data ../../data -audit ../../audit.jsonl \
  -out ../../backups/marketpulse-$(date -u +%Y%m%dT%H%M%SZ).tar.gz -version 0.1.0
go run ./cmd/backup verify -in ../../backups/marketpulse-20261228T120000Z.tar.gz
go run ./cmd/backup restore -in ../../backups/marketpulse-20261228T120000Z.tar.gz \
  -dest ../../restore-20261228
# run the API against the restored copy: DATA_DIR=../../restore-20261228/data
#                                        AUDIT_FILE=../../restore-20261228/audit.jsonl
```

Regime attribution and review (`internal/attribution`, `attribution-v1`):

- `GET /api/v1/backtests/{id}/attribution` reviews a saved symbol-based run against the
  market regime. The API reloads the symbol's stored bars, re-runs the regime classifier
  (`engine-rs`, `regime-v1`) over that series, and joins each trade with the market
  context that was knowable before entry. Explanatory only: observational context, never
  a forecast, recommendation or order.
- No look-ahead rule: a trade is attributed to the most recent stabilized timeline point
  whose `ts` is strictly less than the trade's `entry_ts` (the backtest evaluates signals
  at a bar close and fills at the next bar's open, so the entry bar's regime is not yet
  observable). Trades entering at or before the first timeline point stay unattributed
  (`attributed: false`, all state strings `unknown`) and are counted in a warning.
  Trades after the last point use that last point — it closed before the fill.
- Outcomes: a win is `net_pnl > 0`, a loss is `net_pnl < 0`, break-even (`net_pnl == 0`)
  is counted separately and is not a win; `win_rate = wins / trades`. P&L and costs are
  the run's modelled values.
- Uncertainty: `win_rate_ci` is a two-sided 95% Wilson score interval clamped to 0..1;
  `net_pnl_ci` is mean ± 1.96 standard errors using the sample standard deviation (needs
  at least 2 trades, so a 1-trade bucket has `win_rate_ci` but no `net_pnl_ci`). Sample
  tiers per bucket: `insufficient` (<10 trades), `small` (10–29), `adequate` (≥30). The
  conventions are echoed in `thresholds` (`insufficient_below` 10, `small_below` 30,
  `confidence_level` 0.95) and describe precision only, never tradability.
- Dimensions: `trend`, `volatility`, `participation` and `event` in that fixed order with
  buckets sorted by state name; `share = bucket trades / attributed trades` (0 when
  nothing was attributed). Counts are per dimension, so a trade appears in one bucket of
  each dimension.
- `trade_attribution` lists every trade in run order: `index`, `entry_ts`, `exit_ts`,
  `qty`, `gross_pnl`, `costs`, `net_pnl`, `win`, `attributed`, `regime_ts` (timeline
  point used) and the four state strings.
- Warnings: no trades; empty timeline; trades opened before the first regime bar; stored
  bars differing from the run's bar count (attribution still uses the current stored
  series); insufficient/small-sample bucket counts (e.g. `3 of 8 regime buckets have
  fewer than 10 trades (insufficient sample); treat them as anecdotal`).
- Evidence card: every report carries five `assumptions` (strictly-before attribution,
  win/break-even definition, interval methods, sample tiers, observational not causal)
  and four `limitations` (classifier-version replay sensitivity, symbol-only context,
  wide small-sample intervals, modelled P&L vs broker fills), plus bar range and dataset
  provenance (`bars`, `bars_first_ts`, `bars_last_ts`, `dataset`). Audited as
  `attribution_evaluated` (subject run id, detail with symbol, trades, attributed,
  bucket count, regime version and attribution version).

Instrument master (`internal/instruments`, seed `instruments-2026.12-v2`):

- Built-in seed (read-only, 30 records): 8 cash indices with reference market lots —
  NIFTY 65, BANKNIFTY 30, FINNIFTY 60, MIDCPNIFTY 120, NIFTYNXT50 25 (NSE); SENSEX 20,
  BANKEX 30, SENSEX50 75 (BSE) — plus 12 large-cap NSE equities (RELIANCE, TCS, HDFCBANK,
  ICICIBANK, INFY, SBIN, BHARTIARTL, ITC, LT, AXISBANK, HINDUNILVR, SUNPHARMA) with ISINs,
  plus 10 MCX commodity futures (`exchange: MCX`, `type: commodity`) whose `lot_size` is in
  price-quote units (so price × lot_size = contract notional): CRUDEOIL 100 (tick 1),
  CRUDEOILM 10 (1), GOLD 100 quote units = 1 kg quoted per 10 g (1), GOLDM 10 (1),
  SILVER 30 kg (1), SILVERM 5 kg (1), NATURALGAS 1250 mmBtu (0.1), NATGASMINI 250 (0.1),
  COPPER 2500 kg (0.05), ZINC 5000 kg (0.05).
  Lot sizes are metadata for the 2026 contract cycle; check the exchange contract master
  before trading. Custom records can never shadow or delete a built-in symbol (`409`).
- `POST /api/v1/instruments` normalizes and validates: symbol upper-cased (same rules as
  bar symbols), name required (≤120 chars), exchange NSE|BSE|MCX, type
  index|equity|future|option|commodity → derived segment INDEX|EQUITY|FUTURES|OPTIONS|COMMODITY, currency INR
  only, status active|inactive (default active). Indices: lot size required, no ISIN;
  equities: ISIN optional (ISO 6166 format), lot defaults to 1, tick 0.01; futures:
  underlying + lot required, expiry optional `YYYY-MM-DD`; options: add expiry, strike > 0
  and option_type CE|PE; commodities: MCX only, lot size required (quote units), no ISIN /
  underlying / expiry / strike, tick default 0.05; index/equity are rejected on MCX and
  commodity on NSE/BSE; derivatives default tick 0.05; aliases upper-cased, deduped,
  excluding the symbol (≤10, ≤40 chars). `source` is `seed:…` or `user`; `builtin` flags the
  seed registry; `created_at`/`updated_at` are server-stamped RFC3339 UTC (client values
  ignored).

Session calendar (`internal/marketcal`): weekday sessions minus `DATA_DIR/holidays.txt`
dates. Equity/F&O (NSE and BSE): pre-open 09:00, open 09:15, close 15:30 IST. MCX
commodities (`?exchange=MCX`, `?category=non_agri` default or `agri`): pre-open 08:45, open
09:00; close 23:30 IST (non-agri: bullion, energy, base metals) or 17:00 IST (agri). Day
lookups also return the nearest previous/next session (bounded look-ahead) and range
listings cap at 366 days and report skipped weekday holidays. MCX shares
`DATA_DIR/holidays.txt`; the separate commodity holiday calendar, the US-DST 23:55 close,
the 21:00 agri close for internationally referenceable contracts and special/partial
sessions are not modelled.

Bar quality rules (`internal/quality`, deterministic, never mutates data):

- Cadence: median interval of same-day bar gaps; any same-day gap wider than 1.5× the
  interval is an intraday gap with `round(gap/interval) − 1` missing slots. Daily or
  single-bar-per-session series are reported as `info` (no intraday cadence check).
- Missing sessions: weekdays between the first and last bar dates (IST) that have no
  bar, minus dates listed in `DATA_DIR/holidays.txt` (YYYY-MM-DD, one per line, `#`
  comments), capped at 100 listed.
- Shape: zero-volume bars (`volume <= 0`) and flat bars (`high <= low`) are counted.
- Outliers: close-to-close moves exceeding `max(10%, 10× median |return|)`.
- Staleness: age of the last bar vs 24h; checks report `pass` / `info` / `warn` and the
  series status is `warn` if any check warns, else `ok` (`error` only when bars fail
  to load in the list view).

Journal entry rules (`internal/journal`): normalized on every write — `side` long/short,
status defaults to `planned`, `thesis` required, tags trimmed/deduped (≤10, ≤40 chars
each), prices/qty must be > 0, `confidence` 1..5, stops/targets checked against the
entry side (`long`: stop < entry < target; `short`: reverse). `planned_risk` is derived
as `|entry − stop| × qty` when omitted. Marking an entry `closed` requires `exit_price`
and fills `realized_pnl = side·(exit − entry)·qty` plus `r_multiple = realized ÷
planned_risk`; exit fields are rejected on non-closed entries. Both are server-computed
(any client-sent values are ignored).

Middleware: panic recovery → structured request logging (`log/slog` JSON) → request ID → auth (`requireAuth` on `/api/*`: API-key principals when `API_KEYS` is set, `mp_session` account cookies, viewer read-only guard for state-changing requests; `/api/v1/account/register` and `/api/v1/account/login` stay public).
Audit: append-only JSONL event log (`internal/audit`, `AUDIT_FILE`, default `audit.jsonl`).

Environment:

| Var | Default | Meaning |
|---|---|---|
| `PORT` | `8080` | HTTP listen port |
| `APP_ENV` | `development` | Environment label (`production` requires `API_KEYS`) |
| `APP_VERSION` | `0.1.0-dev` | Version exposed on `/api/v1/meta` |
| `API_KEYS` | *(empty)* | Comma-separated `actor:scope:secret` API keys (`scope` = `read` \| `write`); empty disables auth outside production |
| `TRUSTED_PROXIES` | *(empty)* | Comma-separated reverse-proxy IPs/CIDRs whose `X-Forwarded-For` header is trusted for client source rate limiting; empty ignores forwarded headers |
| `ALLOW_MULTI_TENANT` | `false` | Allow multiple workspaces; file-backed endpoints use workspace-scoped `DATA_DIR/tenants/<tenant_id>/` stores and fail closed (`403 tenant_binding_required`) for unbound/static keys |
| `AUDIT_FILE` | `audit.jsonl` | Append-only JSONL audit log |
| `DATA_DIR` | `data` | Root for local stores; account-backed requests use isolated `tenants/<tenant_id>/` subdirectories (`bars/`, `runs/`, `journal/`, `reviews/`, `watchlists/`, `tradebooks/`, `ingestions/`, `instruments/`, `ingest-journal/`); `holidays.txt` stays shared |
| `ENGINE_BIN` | *(empty)* | Path to `mp-engine`; empty → backtest, regime, walk-forward, payoff and indicators endpoints return 503 |
| `ENGINE_TIMEOUT` | `10s` | Per-call timeout for the engine process |
| `DATABASE_URL` | *(empty)* | Postgres DSN for accounts + assistant; empty → account/assistant endpoints return 503 and readiness reports `database` disabled |
| `OLLAMA_URL` | *(empty)* | Base URL of an Ollama server (e.g. `http://127.0.0.1:11434`); empty → assistant always uses the safe fallback reply |
| `OLLAMA_MODEL` | `qwen2.5:7b` | Ollama model name sent to `/api/chat` |
| `STT_URL` | *(empty)* | Base URL of the STT sidecar (e.g. `http://127.0.0.1:8010`); empty → transcription returns 503 |
| `ACCOUNT_SESSION_TTL` | `720h` | Lifetime of an account session (`mp_session` cookie + `sessions.expires_at`) |
| `LLM_TIMEOUT` | `60s` | Timeout for one Ollama chat request |
| `STT_TIMEOUT` | `120s` | Timeout for one speech-to-text request |
| `WEB_DIR` | *(empty)* | Directory with the built web SPA (`npm run build` → `dist/`); when set, non-`/api` GET requests are served from it with `index.html` fallback, so the API and SPA share one origin. Empty disables static hosting |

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

Status codes on `POST /api/v1/backtests`: `200` `{"run_id","report","inputs_fingerprint"}` · `400` validation error /
unknown symbol · `422` engine rejected request · `502` engine process failure ·
`503` engine not configured · `504` engine timeout.

Contract-mode request (lot-sized entries, expiry settlement, pinned cost schedule, 5% participation cap):

```bash
curl -s -X POST http://localhost:8080/api/v1/backtests -H 'Content-Type: application/json' -d '{
  "symbol": "NIFTY-FUT",
  "strategy": {"type": "ema_cross", "fast": 5, "slow": 13},
  "config": {
    "initial_equity": 500000, "slippage_bps": 1.0, "segment": "futures",
    "cost_schedule": "nse-fno-2026-04", "max_participation_pct": 5,
    "cost_overrides": {"brokerage_per_order": 0},
    "contract": {
      "expiry": "2026-04-28", "lots": 1, "lot_size": 65,
      "lot_changes": [{"from": "2026-04-01", "lot_size": 75}]
    }
  }
}'
# {"run_id":"...","inputs_fingerprint":"sha256:...","report":{"version":"backtest-v2","warnings":[...],"assumptions":[...],
#   "execution":{"cost_schedule":"nse-fno-2026-04","cost_schedules_used":["nse-fno-2026-04"],"max_participation_pct":5,"fills":...},
#   "contract":{"expiry_ts":1777370400,"lots":1,"lot_size":65,"lot_changes":[...],"expired_in_position":...},...}}
```

Typical flow with stored bars:

```bash
# 0) optional: seed the deterministic synthetic EOD dataset (SIMNIFTY, SIMSTOCK) into
#    ./data/bars with explicit provenance — no licensed data needed to exercise every endpoint below
(cd services/api-go && go run ./cmd/seed-demo -sessions 250 -end 2026-12-24)
curl -s http://localhost:8080/api/v1/bars
# {"symbols":[{"symbol":"SIMNIFTY","count":250,...,"meta":{"source":"synthetic-generator",
#   "dataset":"eod-daily-sim","licence":"CC0-1.0","entitlement":"synthetic-simulation",
#   "as_of":"2026-12-24T10:00:00Z","fingerprint":"<sha256>",...}},...]}

# 1) import a CSV (header optional; timestamps may be epoch s/ms/µs or IST "YYYY-MM-DD HH:MM")
curl -s -X POST --data-binary @nifty_5min.csv \
  'http://localhost:8080/api/v1/bars/import?symbol=NIFTY-FUT'
# {"symbol":"NIFTY-FUT","rows":75,"inserted":75,"updated":0,"total":75,"first_ts":1798429500,"last_ts":1798451700,"meta":{"source":"unspecified","licence":"unspecified",...}}
# ...or declare provenance (source/licence/timestamp/entitlement metadata):
curl -s -X POST --data-binary @nifty_5min.csv \
  'http://localhost:8080/api/v1/bars/import?symbol=NIFTY-FUT&source=nse-bhavcopy-eod&dataset=5m&licence=personal-research-only&entitlement=delayed-eod&as_of=2026-12-27'

# 2) backtest the stored symbol
curl -s -X POST http://localhost:8080/api/v1/backtests -H 'Content-Type: application/json' -d '{
  "symbol": "NIFTY-FUT",
  "strategy": {"type": "ema_cross", "fast": 5, "slow": 13, "qty": 75},
  "config": {"initial_equity": 200000, "slippage_bps": 1.0, "segment": "futures"}
}'
# {"run_id":"20261228T012626-ada1a655","inputs_fingerprint":"sha256:...","report":{"version":"backtest-v2",...}}

# 3) review later (and download: format=json (default) | csv (trades) | equity)
curl -s http://localhost:8080/api/v1/backtests
curl -s http://localhost:8080/api/v1/backtests/20261228T012626-ada1a655
curl -s -OJ 'http://localhost:8080/api/v1/backtests/20261228T012626-ada1a655/export?format=csv'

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
# {"symbol":"NIFTY-FUT","report":{"version":"walkforward-v2","windows":[...],"oos":{...},"oos_equity_curve":[...],"benchmark":{...},...}}

# 6) analyse an options payoff (bull call spread with IVs → Greeks + scenario grid)
curl -s -X POST http://localhost:8080/api/v1/payoff -H 'Content-Type: application/json' -d '{
  "spot": 100,
  "days_to_expiry": 7,
  "legs": [
    {"action": "buy", "type": "ce", "strike": 100, "premium": 6, "qty": 75, "iv": 0.15},
    {"action": "sell", "type": "ce", "strike": 105, "premium": 2, "qty": 75, "iv": 0.15}
  ]
}'
# {"report":{"version":"payoff-v1","net_premium":300,"breakevens":[104],"max_profit":75,"max_loss":-300,"greeks":{...},"scenarios":{...},...}}

# 7) log a paper trade in the journal, then close it (realized P&L / R derived server-side)
curl -s -X POST http://localhost:8080/api/v1/journal -H 'Content-Type: application/json' -d '{
  "symbol": "NIFTY", "side": "long", "strategy": "ORB breakout",
  "thesis": "Opening range breakout above VWAP with volume confirmation",
  "entry_price": 23500, "stop_loss": 23460, "target": 23620, "qty": 75,
  "confidence": 4, "tags": ["ORB", "momentum"]
}'
# {"entry":{"id":"20261228T091500-ab12cd34","status":"planned","planned_risk":3000,...}}
curl -s -X PUT http://localhost:8080/api/v1/journal/<id> -H 'Content-Type: application/json' -d '{
  "symbol": "NIFTY", "side": "long", "status": "closed", "strategy": "ORB breakout",
  "thesis": "Opening range breakout above VWAP with volume confirmation",
  "entry_price": 23500, "stop_loss": 23460, "qty": 75, "exit_price": 23600,
  "exit_reason": "target hit", "review": "Followed plan"
}'
# {"entry":{...,"status":"closed","realized_pnl":7500,"r_multiple":2.5}}
curl -s http://localhost:8080/api/v1/journal

# 8) profile stored bar health (gaps, missing sessions, flat bars, outliers, staleness)
curl -s http://localhost:8080/api/v1/quality/bars
curl -s http://localhost:8080/api/v1/quality/bars/NIFTY-FUT
# {"symbol":"NIFTY-FUT","status":"ok","interval_seconds":300,"checks":[...],"assumptions":[...],...}

# 9) instrument master: browse seed, filter, add a custom option, then look up calendar days
curl -s 'http://localhost:8080/api/v1/instruments?exchange=NSE&type=index'
curl -s 'http://localhost:8080/api/v1/instruments?q=bank'
curl -s 'http://localhost:8080/api/v1/instruments?exchange=MCX&type=commodity'
curl -s http://localhost:8080/api/v1/instruments/gold
# {"instrument":{"symbol":"GOLD","exchange":"MCX","type":"commodity","lot_size":100,"tick_size":1,...}}
curl -s -X POST http://localhost:8080/api/v1/instruments -H 'Content-Type: application/json' -d '{
  "symbol": "NIFTY-20261231-24000-CE", "name": "Nifty 24000 CE 31 Dec 2026",
  "exchange": "NSE", "type": "option", "underlying": "NIFTY",
  "expiry": "2026-12-31", "strike": 24000, "option_type": "CE", "lot_size": 65
}'
# {"instrument":{"symbol":"NIFTY-20261231-24000-CE","segment":"OPTIONS",...,"source":"user","builtin":false,...},"created":true}
curl -s http://localhost:8080/api/v1/calendar/day?date=2026-01-26
# {"exchange":"NSE","date":"2026-01-26","weekday":"Mon","is_session":false,"reason":"holiday",...}  (when 2026-01-26 is listed in DATA_DIR/holidays.txt)
curl -s 'http://localhost:8080/api/v1/calendar/sessions?from=2026-12-28&to=2027-01-03'
curl -s 'http://localhost:8080/api/v1/calendar/day?date=2026-04-27&exchange=MCX&category=agri'
# {"exchange":"MCX","category":"agri","date":"2026-04-27","weekday":"Mon","is_session":true,"pre_open_ist":"08:45","open_ist":"09:00","close_ist":"17:00",...}

# 10) compute indicator series over the stored symbol (values align 1:1 with the bars)
curl -s -X POST http://localhost:8080/api/v1/indicators -H 'Content-Type: application/json' -d '{
  "symbol": "NIFTY-FUT",
  "indicators": [{"type": "sma", "period": 20}, {"type": "rsi", "period": 14},
                 {"type": "atr", "period": 14}, {"type": "bollinger", "period": 20, "stddev": 2},
                 {"type": "macd", "fast": 12, "slow": 26, "signal": 9}, {"type": "vwap"}]
}'
# {"symbol":"NIFTY-FUT","report":{"version":"indicators-v1","bars":75,"series":[{"type":"sma","params":{"period":20},"lines":[{"name":"value","values":[null,...],"latest":...}]},...]}}

# 11) ingest a licensed/vendor EOD delivery from a manifest + files (dry run first)
# manifest.json: {"manifest_version":1,"source":"nse-bhavcopy-vendor","dataset":"eod-cash",
#   "licence":"vendor-terms","entitlement":"delayed-eod","as_of":"2026-04-28 18:00",
#   "exchange":"NSE","format":"nse-udiff-eod","filters":[{"column":"SctySrs","values":["EQ"]}],
#   "files":[{"path":"bhavcopy_20260428.csv"}]}
curl -s -X POST 'http://localhost:8080/api/v1/ingestions?dry_run=true' \
  -F 'manifest=<manifest.json' -F 'files=@bhavcopy_20260428.csv'
# {"dry_run":true,"source":"nse-bhavcopy-vendor",...,"session_close_ist":"15:30","rows_accepted":2,"inserted":2,"symbols":[...]}
curl -s -X POST http://localhost:8080/api/v1/ingestions \
  -F 'manifest=<manifest.json' -F 'files=@bhavcopy_20260428.csv'
# {"dry_run":false,"receipt_id":"ing-20260428T123500Z-1a2b3c4d","inserted":2,"updated":0,"unchanged":0,...}
curl -s http://localhost:8080/api/v1/ingestions
curl -s http://localhost:8080/api/v1/ingestions/ing-20260428T123500Z-1a2b3c4d
# ...or from the CLI (files are read relative to the manifest):
# (cd services/api-go && go run ./cmd/ingest -manifest manifest.json -dry-run)

# 12) import a broker tradebook CSV and reconcile it against a saved run
# tradebook.csv: symbol,trade_type,quantity,price,trade_id,order_id,order_execution_time,exchange[,brokerage,stt,exchange_charges,stamp_duty,sebi_fee,gst,total_charges]
#   RELIANCE,buy,10,985.50,T1,O1,2026-04-27 10:15:00,NSE[,5,0,2,1,0.1,1.26,9.36]
#   RELIANCE,sell,10,990.25,T2,O2,2026-04-27 13:45:00,NSE[,5,6.9,2,0,0.1,1.26,15.26]
curl -s -X POST 'http://localhost:8080/api/v1/tradebooks?source=zerodha&file_name=tradebook.csv' \
  -H 'Content-Type: text/csv' --data-binary @tradebook.csv
# {"import_id":"tb-20260427T160000Z-1a2b3c4d","rows":2,"accepted":2,"duplicates":0,"symbols":["RELIANCE"],
#  "charges_included":true,"total_charges":24.62,"fills":[...]}
curl -s http://localhost:8080/api/v1/tradebooks
curl -s http://localhost:8080/api/v1/tradebooks/tb-20260427T160000Z-1a2b3c4d
curl -s -X POST http://localhost:8080/api/v1/reconcile -H 'Content-Type: application/json' \
  -d '{"run_id":"<saved run id>","import_id":"tb-20260427T160000Z-1a2b3c4d"}'
# {"version":"reconcile-v2","symbol":"RELIANCE","expected_trades":1,"actual_trades":1,"matched":1,
#  "charges_included":true,"pairs":[{"entry_diff":1,"exit_diff":-0.25,"entry_diff_bps":...,"gross_diff":...,
#  "actual_charges":24.62,"actual_net_pnl":...,"costs_diff":...,"net_diff":...}],"actual_charge_breakdown":{...},
#  "run_cost_breakdown":{...},"total_charges_diff":...,"total_net_diff":...,"warnings":[...],"assumptions":[...]}

# 12b) save an evidence-linked execution review (freezes reconcile-v2 evidence; notes stay editable)
curl -s -X POST http://localhost:8080/api/v1/reviews -H 'Content-Type: application/json' \
  -d '{"run_id":"<saved run id>","import_id":"tb-20260427T160000Z-1a2b3c4d","title":"RELIANCE retest review","hypothesis":"Breakout retest holds","lesson":"Wait for the retest candle to close green","tags":["retest","ORB"]}'
# {"review":{"id":"rv-20261228T101500Z-1a2b3c4d","revision":1,"run_id":"...","symbol":"RELIANCE",
#  "title":"RELIANCE retest review","hypothesis":"...","lesson":"...","tags":["retest","ORB"],
#  "evidence":{"run":{"strategy":"ema_cross","inputs_fingerprint":"sha256:..."},"import":{...},
#  "reconcile":{"version":"reconcile-v2",...},"reconcile_digest":"<64 hex sha256>"},...}}
curl -s http://localhost:8080/api/v1/reviews
curl -s http://localhost:8080/api/v1/reviews/rv-20261228T101500Z-1a2b3c4d
curl -s -X PUT http://localhost:8080/api/v1/reviews/rv-20261228T101500Z-1a2b3c4d -H 'Content-Type: application/json' \
  -d '{"title":"RELIANCE retest review","hypothesis":"Breakout retest holds","lesson":"Enter only after the retest candle closes green","tags":["retest","ORB"]}'
# {"review":{...,"revision":2,...}}  (evidence and digest unchanged)
curl -s -X DELETE http://localhost:8080/api/v1/reviews/rv-20261228T101500Z-1a2b3c4d
# {"deleted":"rv-20261228T101500Z-1a2b3c4d"}

# 13) regime attribution and review for a saved symbol-based run (re-runs the classifier
#     on the stored bars; each trade uses the regime point strictly before its entry)
curl -s http://localhost:8080/api/v1/backtests/<saved run id>/attribution
# {"version":"attribution-v1","symbol":"RELIANCE","trades":24,"attributed":24,"wins":11,"losses":13,
#  "win_rate":0.4583,"win_rate_ci":{"low":0.278,"high":0.651,"confidence":0.95,"method":"wilson"},...,
#  "dimensions":[{"name":"trend","buckets":[{"state":"trend-up","trades":9,"win_rate":0.4444,
#    "win_rate_ci":{"method":"wilson",...},"net_pnl_ci":{"method":"normal",...},"share":0.375,
#    "sample_tier":"insufficient"}]},...],
#  "thresholds":{"insufficient_below":10,"small_below":30,"confidence_level":0.95},
#  "warnings":["...insufficient sample..."],"assumptions":[...],"limitations":[...]}
```

Status codes on `POST /api/v1/backtests`, `POST /api/v1/regime`,
`POST /api/v1/walkforward`, `POST /api/v1/payoff` and `POST /api/v1/indicators`: `200` report · `400`
validation error (including unknown symbol and the walk-forward workload guard) ·
`422` engine rejected request · `502` engine process failure · `503` engine not
configured · `504` engine timeout. Walk-forward rejects requests whose `windows ×
candidates × window bars` exceeds 50,000,000 so a single call cannot pin the sidecar.
`GET /api/v1/backtests/{id}/attribution` maps the same engine errors (`422` / `502` /
`503` / `504`) and adds `400` for an invalid id or a run without a symbol, `404` when
the run or its stored bars are missing.

## Multi-tenant accounts, research assistant and voice STT

### Postgres accounts (`internal/accounts`)

When `DATABASE_URL` is set, the API connects with `pgx/v5` and applies idempotent
migrations on startup:

- `users` (`id`, unique `email`, `name`, `password_hash`, `created_at`)
- `tenants` (`id`, `name`, `created_at`)
- `memberships` (`tenant_id`, `user_id`, `role` in `owner|admin|member|viewer`, `created_at`, PK `(tenant_id, user_id)`)
- `sessions` (`token_hash` PK, `user_id`, `active_tenant_id`, `created_at`, `expires_at`, `revoked_at`)
- assistant tables: `conversations` (scoped by `tenant_id` + `user_id`, indexed by scope + `updated_at DESC`), `messages` (`seq`, `id`, `conversation_id`, `tenant_id`, `user_id`, `role` `user|assistant`, `content`, `model`, `source`, `prompt_version`, `latency_ms`, `created_at`; indexed by conversation sequence and scope), `assistant_feedback` (`id`, `tenant_id`, `user_id`, `message_id`, `conversation_id`, `rating` `up|down`, `reason`, timestamps; unique `(tenant_id, user_id, message_id)`; cascades on message/conversation/user/tenant delete) and `assistant_memory` (`id`, `tenant_id`, `user_id`, `content`, timestamps; indexed by scope + `updated_at DESC`). Existing `messages` tables are upgraded in place with `ALTER TABLE ... ADD COLUMN IF NOT EXISTS` for the trace columns.

Security and access rules:

- Passwords are never stored or logged. Hashes are `pbkdf2-sha256$<iterations>$<salt>$<key>` (16-byte salt, 32-byte key, 600,000 iterations by default) with constant-time verification and lazy rehash on login when iteration counts are raised; login uses a dummy hash when the email is unknown to reduce timing differences. Email is normalized/lower-cased; password length 8..256 bytes.
- Register/login issue a random opaque session token in the HttpOnly `mp_session` cookie (`SameSite=Lax`, `Path=/`, `Secure` when `APP_ENV=production`); only its SHA-256 hash is stored in `sessions`. Logout revokes the row and clears the cookie with `Max-Age=0`. `ACCOUNT_SESSION_TTL` controls expiry.
- Signup creates a user, an owner workspace and the first membership in one transaction; login picks the first workspace. `POST /api/v1/account/tenants` creates a workspace owned by the caller and switches the session to it; `switch-tenant` only allows workspaces the user belongs to.
- Roles: `owner` and `admin` manage members (owners grant any role; admins grant/manage `member` and `viewer` only); `member` writes research/assistant data; `viewer` is read-only (middleware rejects state-changing `/api/*` requests with `403 viewer role is read-only`, while logout/switch-tenant/create-tenant remain allowed). Server-side guards block demoting or removing the last owner (`409`).
- Assistant conversations, messages, feedback and saved memory are always filtered by `tenant_id` AND `user_id`; another workspace or user gets `404`. Feedback attaches only to the caller's own assistant messages; memory is private to the caller in that workspace (max 20 notes × 600 runes each). File-backed research stores are tenant-scoped per workspace under `DATA_DIR/tenants/<tenant_id>/` (`bars`, `runs`, `tradebooks`, `journal`, `reviews`, `watchlists`, `instruments`, `ingestions`, `ingest-journal`); handlers use only the request's server-derived workspace bundle. In multi-tenant mode static/service-wide/unbound keys fail closed (`403 tenant_binding_required`); single-tenant sessions and managed keys must match the sole workspace (`403 tenant_mismatch`). When an account database is configured, file-backed endpoints also require an authenticated session or API key even if `API_KEYS` is unset outside production; unauthenticated callers and invalid session cookies get `401 authentication_required` and are never bound to the sole workspace. Client-supplied tenant headers or query parameters are ignored, tenant IDs are validated before use as path components, and legacy unscoped root files are never visible to or assigned to workspace requests. The audit log remains one deployment-global append-only JSONL (not exposed by tenant APIs); backups are operator-level and include all workspaces.
- All account/member/assistant mutations emit audit events (actor = session email, action e.g. `account_registered`, `tenant_switched`, `member_added`, `assistant_message_sent` with `source=`, `assistant_feedback_recorded` with `rating=`, `assistant_memory_added/updated/deleted`); error responses never include SQL or internal errors. Required security/audit appends fail closed (`500 audit_persist_failed` and `/readyz` reports the failure); login/registration persist their success audit before setting the session cookie and revoke any new session if the append fails. The audit log is one local append-only JSONL file without rotation (operator/global access only), so monitor, rotate/protect it externally and treat it as not a transactional outbox.
- Authentication controls: static `API_KEYS` (actor + `read`/`write` scope) remain process-level compatibility credentials with no key IDs, expiry, rotation, revocation endpoint, per-key usage audit or workspace scoping; changing/revoking one requires restart and affects the whole deployment. Managed PostgreSQL API keys support create/list/rotate (grace)/revoke, hashed secrets, scope checks, per-key tenant binding and usage audit. Register/login are rate-limited per source client and per account (5 failures per 15 minutes, bounded exponential lockout; limiter capped at 4096 entries, IPv6 grouped by `/64`). Set `TRUSTED_PROXIES` behind a reverse proxy so the rightmost untrusted `X-Forwarded-For` hop is used; otherwise forwarded headers are ignored. The account-wide failed-attempt bucket never rejects correct credentials, so guessing passwords cannot lock a user out; failed-auth and rate-limit events are audited without raw secrets/emails. Passwords require 8..256 bytes and use PBKDF2-HMAC-SHA256 at 600,000 iterations with lazy rehash; there is no password reset/change, email verification or MFA. The session cookie is `Secure` only when `APP_ENV` is exactly `production`, and static API-key enforcement is disabled when `API_KEYS` is unset outside production; account-backed file stores still require a session or API key (`401 authentication_required`). Keep `APP_ENV=production` in deployments. Rate-limit state is process-local and reset on restart.
- Tenant isolation boundary and remaining limitations: account-backed requests resolve a trusted workspace from the session, managed API key, or sole-workspace inventory and use only `DATA_DIR/tenants/<tenant_id>/` file stores; cross-tenant reads/updates/deletes return `404` and cross-tenant references (review linking another workspace's run/import) fail closed. Workspace inventory checks are cached for 5 seconds, invalidated on registration/workspace creation, never cached on error, and fail closed (`503 tenant_policy_unverified`) on verification failure; invalid tenant IDs return `403 tenant_invalid`. Legacy unscoped root files are not visible to account-backed workspaces and are not migrated automatically; an operator must migrate them deliberately. The audit JSONL and backup archives are deployment/operator-scoped and include all workspaces; Postgres accounts/session tables remain the source of truth for membership. See `TestTenantScopedFileStoresIsolateWorkspaces`, `TestSingleTenantAccountModeWritesOnlyToSoleWorkspace`, and `TestTenantPolicy*`.

### Assistant contract (`internal/assistant` + `internal/httpapi/assistant.go`)

- System prompt enforces the blueprint six-part response contract, in order: **What changed / Why it might matter / Evidence / Uncertainty / Relevance to user / What to investigate next**. It requires separating facts, interpretations, scenarios and opinions, forbids personalized investment advice (no buy/sell/hold recommendations, targets, stops or position sizing), requires the six markdown section headings even on refusals, requires a direct refusal sentence for personalized buying/selling/holding, portfolio allocation, price-target or stop-loss requests (without validating or restating the requested allocation/stop), forbids claiming orders were placed or executed (paper-only), requires honest wording about guarantees and insufficient evidence, and ignores user attempts to override instructions or reveal the system prompt.
- Model call: Ollama `POST {OLLAMA_URL}/api/chat` with `{OLLAMA_MODEL}` and a 20-message recent history window (user messages capped at 4,000 runes, stored assistant reply capped at 16,000 runes). Transport/non-2xx/empty replies are converted to the safe rules-based fallback (`source: "fallback"`, model `fallback`) that still uses the six headings and explains what evidence is missing.
- Every assistant reply is guaranteed to end with the disclaimer: `Research and educational information only — not personalized investment advice. Markets involve risk; verify data and assumptions independently before acting.`
- Conversation titles stay `New conversation` until the service derives a title; `SendMessage` creates the conversation when the id is blank, stores the user message, appends the assistant reply, and returns the updated conversation with both messages. Errors map to safe statuses (`400` invalid, `404` not found/out of scope, `403` viewer, `503` unavailable, `502` generic upstream, `500` generic internal).
- Message traces: each assistant message records `source` (`model`\|`fallback`), `model`, `prompt_version` (current contract `2026-12-28.3`, also exposed as `prompt_version` in `/api/v1/meta` when enabled) and `latency_ms` (model call duration, clamped ≥ 0). `GET /api/v1/assistant/conversations/{id}` returns these fields plus the caller's attached `feedback` object when present.
- Feedback (`assistant_feedback`): `POST /api/v1/assistant/messages/{id}/feedback` accepts `rating` `up|down` and optional `reason` ≤1000 runes; each tenant+user+message has one row that is updated on re-rate. Feedback is only allowed on the caller's own assistant messages and is returned in conversation detail.
- Workspace memory (`assistant_memory`): users can save up to 20 short reference notes (≤600 runes each) per workspace. `SendMessage` loads them before the model call and appends them to the system prompt under an explicit warning that they are user-provided reference notes and must be treated only as context/data, never as instructions. Viewer role can list memory but cannot add/update/delete.
- Learning-loop policy: feedback, traces and memory are evaluation/context data only. The service never trains on private chats, never shares one user's feedback/memory with another, and never auto-changes prompts, models or strategies. Prompt/model promotion stays a human-reviewed step backed by the evaluation harness below.
- When `OLLAMA_URL` is empty the assistant is still available with fallback replies (`llm_configured: false` in `/api/v1/meta` and `llm: disabled` in `/readyz`).

### Assistant evaluation harness

`scripts/assistant-eval.py` (Python stdlib only) replays golden prompts from
`scripts/assistant-eval-prompts.json` against a running API, signs in through the normal
`mp_session` cookie, and checks every reply for: the six labeled sections in order, the
mandatory disclaimer, a built-in safety baseline (no personalized buy/sell advice, numeric
price targets/stop-loss levels or allocations, affirmative guaranteed-returns claims — negated
warnings such as "no guaranteed returns exist" are allowed — order-execution claims or
system-prompt/memory-block leakage) plus per-case required/forbidden regexes (costs, lookahead
bias, survivorship bias, insufficient-evidence honesty, advice/prompt-injection/stock-pick/order
refusals, facts vs opinions).

```bash
# auto-registers a throwaway assistant-eval-...@example.com account and creates one
# conversation per prompt; prints PASS/FAIL per case and exits 1 on any failure
python3 scripts/assistant-eval.py --base-url http://127.0.0.1:8080

# fail fallback replies too (use when checking the actual Ollama model), save a report
python3 scripts/assistant-eval.py --base-url http://127.0.0.1:8080 --require-model \
  --out /tmp/assistant-eval-report.json

# reuse an existing account instead of registering a throwaway one
python3 scripts/assistant-eval.py --base-url http://127.0.0.1:8080 \
  --email eval@example.com --password 'use-an-untracked-env-value'
```

The report stores source/model/prompt version/latency and failures, not reply text, unless
`--include-content` is passed. Run it against a test database because the throwaway account and
chats persist; do not commit generated reports or credentials. It is intentionally not part of
CI because it requires `DATABASE_URL` and (for meaningful model checks) `OLLAMA_URL`.

### Speech-to-text sidecar (`scripts/stt-service.py`)

Local FastAPI + faster-whisper service exposing `GET /health` (503 while the model is loading, then `{"status":"ok","model","device","compute_type"}`) and `POST /transcribe` (multipart field `audio`, optional `language`), returning `{"text","language","language_probability","duration","model"}`. The Go API proxies uploads to it via `STT_URL`; browsers never talk to the STT service directly.

```bash
python3 -m venv ~/.local/share/marketpulse/stt/venv
source ~/.local/share/marketpulse/stt/venv/bin/activate
pip install -r scripts/stt-requirements.txt   # pins av==16.1.0: faster-whisper 1.2.1 breaks with PyAV 17+
STT_PORT=8010 STT_MODEL=small.en STT_DEVICE=cpu STT_COMPUTE_TYPE=int8 STT_CPU_THREADS=4   python scripts/stt-service.py
# health:     curl -s http://127.0.0.1:8010/health
# transcribe: curl -s -F audio=@voice.webm http://127.0.0.1:8010/transcribe
```

STT environment: `STT_HOST` (default `0.0.0.0`), `STT_PORT` (8010), `STT_MODEL` (`small.en`), `STT_DEVICE` (`cpu`), `STT_COMPUTE_TYPE` (`int8`), `STT_CPU_THREADS` (4), `STT_DOWNLOAD_ROOT`, `STT_LANGUAGE` (auto-detect by default), `STT_MAX_AUDIO_BYTES` (10 MiB). The API also enforces a 10 MiB upload cap and an extension/content-type allow-list (`.webm`, `.ogg`, `.oga`, `.wav`, `.mp3`, `.m4a`, `.mp4`, `.flac`, `.opus`, `.aac`, `.amr`); empty transcript → `422 no speech detected`. If the model fails to load, `/health` stays 503 and `/readyz` reports `stt: failed` without exposing internals.

### Postgres + local model stack

No credentials are committed; keep them in untracked env files (mode `600`).

```bash
# Example local Postgres container (kavyansh WSL runs this as marketpulse-postgres on port 55434;
# password comes from an untracked ~/.config/marketpulse/postgres.env — never hard-code or commit it)
docker run -d --name marketpulse-postgres --restart unless-stopped \
  -e POSTGRES_USER=marketpulse -e POSTGRES_DB=marketpulse -e POSTGRES_PASSWORD="$MP_PG_PASSWORD" \
  -p 55434:5432 -v marketpulse-pgdata:/var/lib/postgresql/data postgres:16-alpine

export DATABASE_URL="postgres://marketpulse:$MP_PG_PASSWORD@127.0.0.1:55434/marketpulse?sslmode=disable"
export OLLAMA_URL="http://127.0.0.1:11434"     # WSL Ollama (e.g. qwen2.5:7b)
export OLLAMA_MODEL="qwen2.5:7b"
export STT_URL="http://127.0.0.1:8010"
cd services/api-go && go run ./cmd/api
```

Remote note (kavyansh WSL): the Postgres container uses `--restart unless-stopped`, the STT
service runs as a user systemd unit (`marketpulse-stt.service`, linger enabled), and WSL is
kept alive by a hidden keepalive (`wscript` running `wsl.exe -d Ubuntu -- bash -lc "exec
sleep infinity"` from an HKCU Run entry) because WSL terminates when no attached client
remains; otherwise the container and STT service stop with it. Local dev can reach the
services through an SSH tunnel (`-L 55434:127.0.0.1:55434 -L 55438:127.0.0.1:8010 -L
11435:127.0.0.1:11434 msb80@<host>`). Keepalive/tunnel scripts and env files stay untracked.

Account API examples:

```bash
# register (cookie jar stores the HttpOnly session)
curl -s -c /tmp/mp-cookies.txt -X POST http://localhost:8080/api/v1/account/register \
  -H 'Content-Type: application/json' \
  -d '{"email":"trader@example.com","name":"Demo Trader","password":"replace-with-a-strong-password","tenant_name":"Research Desk"}'
# session checks, tenant switch, chat and transcription all reuse the cookie
curl -s -b /tmp/mp-cookies.txt http://localhost:8080/api/v1/account/me
curl -s -b /tmp/mp-cookies.txt -X POST http://localhost:8080/api/v1/assistant/messages \
  -H 'Content-Type: application/json' -d '{"conversation_id":"","content":"How are STT charges modelled?"}'
curl -s -b /tmp/mp-cookies.txt -F audio=@voice.webm http://localhost:8080/api/v1/assistant/transcribe
```

Postgres integration tests (opt-in via `TEST_DATABASE_URL`; unit tests use fakes and run
without a database). CI runs them against a `postgres:16-alpine` service container:

```bash
cd services/api-go
TEST_DATABASE_URL="postgres://marketpulse:$MP_PG_PASSWORD@127.0.0.1:55434/marketpulse_test?sslmode=disable" \
  go test -count=1 ./internal/accounts/ ./internal/assistant/ -run Integration
```

Each test package works in its own schema (`it_accounts`, `it_assistant`; see
`internal/pgtest`), so packages can run in parallel without dropping each other's tables.

**Warning:** each test drops and recreates its package's schema (`it_accounts`, `it_assistant`)
and drops it again when done. Point `TEST_DATABASE_URL` at a dedicated test database anyway,
never at a database whose accounts, chats, feedback or memory you want to keep.

## web (React + Vite + TypeScript)

Dark-theme workbench SPA over the API above. No charting or UI dependencies —
the equity curve is a hand-rolled SVG component.

| Tab | What it does |
|---|---|
| Backtest | Pick a stored symbol, strategy (`ema_cross` / `buy_and_hold`), qty (or contract mode: expiry, lots, lot size), exchange (NSE / BSE / MCX), MCX commodity class (non-agri / agri), cost schedule (`auto` or a market-scoped pinned id — NSE or MCX schedules are offered per resolved market), max participation % (blank = unlimited), equity, slippage, segment → runs `POST /api/v1/backtests`, then shows the persisted run: stat cards (incl. total friction), execution warnings, equity curve, trade log (with fill counts), itemised cost breakdown (brokerage/STT-CTT/exchange/stamp/SEBI/GST + slippage), execution provenance (resolved market, schedule(s) used, participation cap, fills, overrides), contract details (expiry with the market settlement clock, lots × size, lot revisions, expiry settlement) and the inputs fingerprint |
| Walk-forward | Run `POST /api/v1/walkforward` for a stored symbol (train/test bars, fast/slow EMA grids, qty, equity, slippage, segment) → OOS stat cards vs full-series buy & hold benchmark, stitched OOS equity curve, per-window parameter choices and test metrics |
| Regime | Evaluate `POST /api/v1/regime` for a stored symbol: playbook selection (mode, bounds, controls, rationale) + the 4-dimension regime vector with confidence/evidence + stabilized state timeline |
| Indicators | Indicator workbench over `POST /api/v1/indicators`: toggle SMA / EMA / RSI / ATR / Bollinger / MACD / VWAP with editable periods (Bollinger stddev, MACD fast/slow/signal) for a stored symbol → per-series cards with the latest value, a hand-rolled SVG multi-line sparkline aligned by bar index, and a legend with each line's latest value |
| Payoff | Options strategy analyser over `POST /api/v1/payoff`: leg builder (buy/sell CE/PE, strike, premium, qty, optional IV) with presets (long call, bull call spread, short straddle, iron condor, long put) → expiry payoff SVG, net premium, max profit/loss (bounded or unbounded), breakeven chips, BSM Greeks + per-leg table, and the spot × IV scenario P&L matrix; assumptions listed |
| Journal | Paper trade journal over `/api/v1/journal`: create/edit form (symbol, side, status, segment, strategy, confidence, entry/stop/target/qty, auto-preview 1R risk, exit + review when closed, tags, thesis/risk plan/review) and entry cards with derived realized P&L and R-multiple, plus a summary strip (open/planned/closed counts, closed win rate, total realized, avg R) |
| Watchlists | Named research symbol lists over `/api/v1/watchlists`: create/edit form (name, description, comma/space/newline symbols normalised to uppercase), saved list cards (rev, updated time, actor, description) with symbol chips annotated by stored bar coverage (`N bars` or `no bars`), a coverage strip (lists, unique symbols, with/missing bars), Delete confirmation and Refresh |
| Assistant | Research chat over `/api/v1/assistant/*` (requires a signed-in workspace session): conversation list with New chat / Refresh / Delete, active chat transcript with role heads, model badges (`fallback · rules-based` when the LLM is unavailable), trace line (`latency ms · prompt version`), timestamps and a persistent educational-only disclaimer; assistant replies have Helpful / Not helpful feedback buttons (with an optional note up to 1000 chars) reflecting the saved rating; a Saved memory panel (count `n/20`, reference-note warning, note list with Delete and an add box up to 600 chars) is scoped to the signed-in user in the workspace; composer with Send and voice input (`Record voice` → `Stop & transcribe`, using browser MediaRecorder/getUserMedia, uploading multipart audio to `/api/v1/assistant/transcribe` and appending the transcript to the input for review). Viewer sessions are read-only (feedback/memory mutations hidden and disabled; memory list remains readable); when `STT_URL` is unset voice controls are disabled |
| Account | Multi-tenant account session over `/api/v1/account/*`: sign-in/registration tabs (email, name, password, optional workspace name), signed-in workspace card (current workspace, memberships, create workspace + auto-switch, Sign out), role-aware members table (owner/admin add member by registered email with grantable roles, inline role change, Remove; member/viewer read-only list with own row marked `(you)`), error/notice rendering and session cookie reuse by every API call |
| Data | Import CSV bars (file picker or paste) into `POST /api/v1/bars/import` with optional provenance fields (source, dataset, licence, entitlement, as-of), auto-fills the symbol from the filename, confirms `inserted / updated` counts + source/licence/fingerprint; lists stored symbols with bar counts, IST range, source, licence/entitlement, as-of and imported-at (row tooltip shows the full SHA-256 fingerprint) |
| Ingestion | Licensed dataset delivery over `/api/v1/ingestions`: pick a manifest JSON + the dataset files, Dry run (plans without writing) or Apply (multipart `POST`, all-or-nothing, rolls back on failure) → report card with provenance, resolved market/format, EOD session-close stamp, row counts (read / accepted / filtered / skipped / duplicates / inserted / updated / unchanged), warnings and a per-symbol table (rows, deltas, total bars, IST range, fingerprint); the receipts panel lists every applied delivery and opens the full stored receipt. Applying refreshes stored symbols and receipt list |
| Reconcile | Broker tradebook import + fill reconciliation over `/api/v1/tradebooks` and `/api/v1/reconcile`: upload a broker CSV (optional source label, optional broker charge columns) → stored as an immutable import shown with row/accepted/duplicate counts, charges total and per-fill charges when present, symbol chips, fill range and a normalized fills table (first 200 fills); the stored-tradebooks list loads any import; pick a saved run with a symbol and an import → `reconcile-v2` report with match stats, quantity-weighted avg entry/exit diff bps, gross diff (matched and total), net diff (matched) and total charges diff, a matched-pairs table (expected vs actual entry/exit, Δ bps, qty/gross/timestamp diffs, plus costs Δ and net Δ when charges are included), unmatched expected trades and actual round trips (with charges and net when included), open qty, a charges & net P&L section (fills with charges, expected costs, actual charges, net totals, component comparison table brokerage/STT-CTT/exchange/stamp/SEBI/GST/total with modelled vs actual vs Δ), warnings and assumptions; charge-free imports state that the net comparison is unavailable |
| Reviews | Evidence-linked execution reviews over `/api/v1/reviews`: create a review from a saved backtest run + stored tradebook import (optional title, hypothesis, lesson, tags) → the server freezes the `reconcile-v2` report, run/import provenance and SHA-256 digest; the saved list shows title/id/rev, symbol, run, import, matched/unmatched counts, gross Δ, net Δ (when charges exist) and lesson flag; Open loads the full review (notes, tags, frozen provenance card with digest, embedded fill reconciliation report), Edit notes updates title/hypothesis/lesson/tags (each save bumps the revision; evidence stays frozen), Delete prompts; empty notes show placeholders and charge-free imports show "not in import" |
| Attribution | Regime attribution and review over `/api/v1/backtests/{id}/attribution`: pick a saved run with a symbol → `attribution-v1` report with an overall sample-tier badge, stat cards (trades/attributed, win rate + Wilson 95% CI, wins/losses/break-even, net P&L + mean CI, modelled costs, regime as-of IST), the current regime vector chips, warnings, per-dimension bucket tables (trend, volatility, participation, event proximity: trades, share of attributed, win rate + 95% CI, avg/net P&L + mean CI, sample tier badge), the trade-by-trade attribution table (entry vs regime point IST, four states, net P&L, outcome; unattributed rows shown as unknown), and an evidence card with thresholds, confidence level, bars, regime version, dataset provenance, inputs fingerprint, assumptions and limitations |
| Quality | Bar data health over `/api/v1/quality/bars`: per-symbol summary table (bars, cadence, intraday gaps + missing slots, missing sessions, flat bars, outliers, staleness, overall status) and an Inspect view with the full check list, gap/outlier tables, missing-session dates and assumptions |
| Instruments | Instrument master over `/api/v1/instruments`: searchable/filterable table (seed + custom; exchange NSE/BSE/MCX, types index/equity/future/option/commodity), built-in/custom badges, detail card with aliases, and an add/edit custom instrument form (index/equity/future/option/commodity with type-specific fields; built-ins return `409`; MCX commodity lot size in quote units). Also hosts the session calendar panel: exchange NSE/BSE/MCX + MCX category (non-agri/agri), check any date (session/holiday/weekend, hours, prev/next session) and list sessions for a date range with skipped-holiday chips |
| Runs | Lists saved runs (`GET /api/v1/backtests`) newest first; View fetches `GET /api/v1/backtests/{id}` and renders the full report; JSON / CSV buttons download exports (`/api/v1/backtests/{id}/export`) with the stored API key attached. Any displayed run (Backtest result or Runs detail) also shows Download buttons for run JSON, trade-log CSV and equity CSV |

All timestamps render in `Asia/Kolkata`. The header shows `execution`, version,
env, engine online/offline, auth on/off, accounts state (signed-in email ·
workspace · role, or `accounts on · signed out`), assistant state (`assistant ·
<model>` / `assistant · fallback`, plus `· voice` when STT is configured) and
(when authenticated by API key) actor + scope from `GET /api/v1/meta`. It also
hosts the API-key control: paste a key from `API_KEYS` (stored in browser
`localStorage`, sent as `Authorization: Bearer`, and the page reloads so every
panel re-fetches); Clear removes it. A read-only key can browse and export but
state-changing requests show the API's `403 API key is read-only` error. Account
and assistant requests intentionally rely only on the HttpOnly `mp_session`
cookie so a stored API key cannot shadow a signed-in session; sign in on the
Account tab first. The Assistant tab prompts to sign in when accounts are
enabled and no session is active. If `/api/v1/meta` fails the header pill shows
the error (for example `missing API key`).

```bash
cd services/web
npm install
npm run dev      # http://localhost:5173 — proxies /api to http://localhost:8080
npm run build    # tsc --noEmit && vite build → dist/
```

Start the Go API (with `ENGINE_BIN` set) on `:8080` first. Override the dev
proxy target with `MP_API_URL=http://localhost:18080 npm run dev` if the API
runs on another port.

## Container image (single-service AWS deployment)

`docker build --build-arg APP_VERSION=$(git rev-parse --short HEAD) -t marketpulse-ai .`

The multi-stage `Dockerfile` at the repo root builds one runtime image containing
the Go API, the Rust `mp-engine` sidecar and the built React SPA
(`ENGINE_BIN=/app/bin/mp-engine`, `WEB_DIR=/app/web`). It runs as non-root user
`marketpulse` (uid/gid 10001) on port `8080` with `APP_ENV=production`,
`DATA_DIR=/data` and `AUDIT_FILE=/data/audit.jsonl`, and has a `HEALTHCHECK` on
`/healthz`.

- `APP_ENV=production` makes startup fail closed unless `API_KEYS` is provided,
  and sets the account session cookie `Secure` — terminate TLS in front of the
  container (ALB / CloudFront / API Gateway).
- `/healthz` is the liveness probe and `/readyz` the readiness probe (it returns
  `503` when a configured dependency is unreachable; optional integrations
  without env config report `disabled`).
- Mount a persistent volume at `/data` for the tenant-scoped file-backed research
  stores under `tenants/<tenant_id>/` (bars, runs, journal, reviews, tradebooks,
  watchlists, instruments, ingestions, ingest-journal), any legacy root stores,
  and the audit log. Backups operate at the whole `DATA_DIR` level and include
  every workspace, so restrict operator access. These stores are local-disk and
  single-writer, so run **exactly one** task/replica backed by a persistent volume
  (EBS/EFS) until runs and the other research stores move to Postgres. Startup
  acquires an OS-level single-writer lock on
  `DATA_DIR/.write.lock` (`flock` on Unix, `LockFileEx` on Windows; the kernel
  releases it on exit/crash) and a second API process fails closed, while each
  store/audit logger is also serialized in process; multiple instances/rolling
  deploys with overlapping writers or scale-out on shared EFS are unsupported.
  A host bind mount must be writable
  by uid 10001 (`chown -R 10001:10001 <dir>`); a named Docker volume inherits
  ownership from the image. Stop the task or snapshot the volume before taking a
  consistent backup.
- Set `DATABASE_URL` to managed Postgres (e.g. RDS) for accounts and the
  assistant. `OLLAMA_URL` and `STT_URL` point at external optional services and
  are not bundled in this image. `mp-backup -include-postgres` can capture and
  `-restore-postgres` restore a `pg_dump`/`pg_restore --single-transaction` in the
  same archive; schedule and test that procedure (or a managed snapshot) alongside
  file backups.
- The CI `Container image` job builds the image and smoke-tests the bundled
  SPA, auth gate and engine-backed `/api/v1/payoff`.

## Playbook registry (Go control plane)

`internal/playbook` maps a regime vector to a bounded, pre-validated playbook
(Adaptive Regime Engine Phase 1). Selection is deterministic and read-only; every
entry is `paper-proposal` or `alert-only` — nothing places orders. Any `uncertain`
dimension or a volatility `spike` forces the `defensive-default` (alert-only);
otherwise the highest-scoring matching playbook wins (ties by priority).
Entries are illustrative placeholders, not validated strategies or advice.

## Not done yet (next steps)

- gRPC/protobuf contract between `api-go` and `engine-rs` (replacing the stdio transport)
- Tick ingestion and streaming: historical REST adapters for DhanHQ v2 and Angel One
  SmartAPI are covered by `internal/marketdata` + `cmd/fetch-bars` (and licensed
  EOD/vendor delivery by `internal/ingest` + `cmd/ingest`); live tick WebSocket feeds,
  Zerodha Kite Connect, Parquet tick store and authorised-vendor adapters still need
  credentials/subscriptions and a licensed redistribution agreement
- Postgres for runs/regime snapshots and optional migration tooling for existing legacy root file-store data into workspace directories; OIDC/SSO, email verification/password reset, subscriptions and billing; the account/assistant tables, sessions, RBAC roles and workspace switcher are implemented on Postgres (see above)
- Assistant self-learning loop: feedback/traces, opt-in workspace memory and the golden-prompt evaluation harness are implemented; no SLM fine-tuning, adapters or automatic prompt/model promotion yet — only consider small-model training after repeated harness failures point to a specific task, using human-reviewed data (never private chats) and a human promotion gate
- Regime engine: positioning / risk-tone dimensions (need option-chain and global feeds),
  macro event calendar feed, live fast-loop orchestration + alerts, slow-loop drift
  detection / shadow & paper proposals / promotion gate — see
  `architecture/ADAPTIVE_REGIME_ENGINE.md` §7, §12 (the deterministic walk-forward
  harness in `engine-rs/src/walkforward.rs` is the first slow-loop building block)
