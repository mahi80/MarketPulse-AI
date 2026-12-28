# Backtest Specification — Execution, Costs and Data Assumptions

> **Status:** Working specification for the Stage-1 bar backtester. Sections marked **Implemented** describe behaviour pinned to code (`services/engine-rs/src/{backtest,costs,walkforward}.rs`, `services/api-go/internal/httpapi/{backtests,walkforward}.go`). Sections marked **Target policy** are required before production use and are not yet built.
> **Market:** India — NSE F&O first (options and futures segments). Cash-equity corporate actions and expiry/contract lifecycle are specified here but not yet modelled.
> **Rate caveat:** Default charges reflect commonly published NSE F&O rates (including the October 2024 STT change) and must be verified against current exchange, SEBI and broker schedules before production use. This document is not tax advice.
> **Relationship:** Implements the "Backtest correctness gates" of [TECHNICAL_BLUEPRINT.md](TECHNICAL_BLUEPRINT.md) §10 and the Stage-1 deliverable "Backtest specification covering fees, taxes, slippage, liquidity, lot-size/contract changes, expiry handling and corporate actions as applicable" in [planning/UPDATED_EXECUTION_PLAN_2026-12-27.md](../planning/UPDATED_EXECUTION_PLAN_2026-12-27.md).

---

## 1. Scope

The MVP backtester is a deterministic, single-instrument, long-only bar simulator exposed through
`POST /api/v1/backtests` and reused by the rolling walk-forward harness (`POST /api/v1/walkforward`).
It answers one question: given a stored (or inline) OHLCV series, a strategy and a cost/slippage
configuration, what would have happened to a fully-funded long position, including Indian F&O
charges on every executed leg?

Out of scope for the MVP: multi-leg option structures (use the payoff engine for expiry P&L and
scenario grids), short selling, intraday tick fills, order-book/market-impact simulation, margin
and leverage modelling, portfolio-level capital allocation, dividends and corporate actions,
contract rollover/expiry, and live execution. Every output is a simulation, not proof of future
performance and not investment advice.

**Reproducibility expectation (Stage-1 exit criterion):** the same input bars, strategy and
config must always produce the same report. The engine has no randomness and no clock
dependence; arithmetic is deterministic IEEE-754 `f64` in a fixed loop order.

---

## 2. Execution model — Implemented

Source: `engine-rs/src/backtest.rs`.

### 2.1 Inputs and validation

- `bars`: 2 to 100,000 OHLCV rows per request (API `maxBacktestBars`), or a stored `symbol`
  loaded from the bar store (`DATA_DIR/bars/<symbol>.csv`). "Either `bars` or `symbol`, not both."
- Bars must have finite positive open/high/low/close, consistent extremes
  (`high >= max(open, close)` and `low <= min(open, close)`), `volume >= 0`, and strictly
  increasing timestamps. Validation runs in the Go API and again in the Rust engine.
- `strategy`: `ema_cross` or `buy_and_hold` (see §2.4). Unknown types are rejected.
- `config`: all fields optional with defaults below.

| Field | Default | Valid range | Notes |
|---|---|---|---|
| `initial_equity` | `100000` | `> 0` | Starting cash in ₹ |
| `slippage_bps` | `0` | `0..=1000` (0–10%) | Adverse slippage per fill |
| `segment` | `options` | `options` \| `futures` | Selects the cost schedule |
| `close_at_end` | `true` | boolean | Force-close an open position at the final bar's close |
| cost schedule | NSE F&O defaults (§3) | not exposed over HTTP yet | `CostConfig::default()` on every API run |

### 2.2 Order timing and fill prices

1. A strategy is evaluated on the **close of bar `i`** with only bars `0..=i` (no look-ahead).
2. Any returned order fills at the **open of bar `i + 1`** — never on the signal bar. If the
   signal fires on the last bar, no order is generated (the loop ends).
3. A pending order is executed before `close_at_end` handling on the same bar.
4. Fill price applies adverse slippage:
   - buy fill = `price × (1 + slippage_bps / 10000)`
   - sell fill = `price × (1 − slippage_bps / 10000)`
   - The open is used for strategy entries/exits; the **final close** is used for the forced
     end-of-data exit.
5. Fees for a leg are computed on the slipped turnover (fill price × qty).

Only one position exists at a time. Orders that do not fit the current state (another entry while
long, an exit while flat, or qty ≤ 0) are ignored. There are no partial fills, no order
rejections other than these state checks, and no intraday high/low fills — stops and targets
are not modelled.

### 2.3 Position, cash and equity accounting

- On entry: `cash -= fill × qty + entry_cost` (the position is funded entirely from cash; there is
  no margin, no leverage and no check that cash stays positive — size `qty` so the notional fits
  the account).
- On exit: `cash += fill × qty − exit_cost`; realised P&L is recorded as a trade.
- Equity is marked to the close of every bar: `equity = cash + qty × close` while long, else `cash`.
  The equity curve has one point per bar.
- `final_equity` is the last equity point; `total_return_pct = (final_equity / initial_equity − 1) × 100`.
- `max_drawdown_pct` is the largest peak-to-trough close-to-close decline as a percentage of the
  running peak, with the peak seeded from `max(initial_equity, first equity point)`.
- If `close_at_end` is `false` and a position is still open on the last bar, it remains open:
  the trade is not added to `trades`, exit costs are not charged, and `final_equity` is the
  mark-to-market value at the final close.

Trade record fields: `entry_ts`, `entry_price` (slipped fill), `exit_ts`, `exit_price` (slipped
fill), `qty`, `gross_pnl = (exit_price − entry_price) × qty`, `costs = entry_cost + exit_cost`,
`net_pnl = gross_pnl − costs`. Report fields: `trades`, `final_equity`, `total_return_pct`,
`max_drawdown_pct`, `total_costs`, `equity_curve` (`[ts, equity]` per bar).

### 2.4 Strategies

| Strategy | Parameters | Signal logic | Exit |
|---|---|---|---|
| `ema_cross` | `fast`, `slow`, `qty` (required) | `fast >= 1`, `slow > fast`, `slow <= bars`. EMA seeded with the SMA of the first `period` values, then `ema = α·close + (1−α)·prev` with `α = 2/(period+1)` (same definition as `indicators-v1`). Long entry when previous `fast ≤ slow` and current `fast > slow`. | Exit when previous `fast ≥ slow` and current `fast < slow` |
| `buy_and_hold` | `qty` (required) | Enters at the next bar's open after the first bar's close (bar 0 signal). | Only the end-of-data force close (if `close_at_end`) |

Notes:

- `ema_cross` needs at least `slow` bars' worth of EMA values; on early bars it returns no signal.
- If `strategy` is omitted, the engine defaults to `ema_cross(9, 21, qty = 1)` (API rejects a
  missing `qty` because `strategy.qty` must be `> 0`).
- `qty` is in **units**, not lots: for options, turnover = premium × units; for futures,
  turnover = price × units. Multiply by the contract lot size yourself (e.g. NIFTY lot 65 →
  `qty = lots × 65`) and remember lots change over time (§6).

### 2.5 Known execution idealisations

- Fills always happen at the next open regardless of gaps, volume or price limits.
- Slippage is a fixed adverse basis-point haircut, not a spread or impact model.
- Equity is marked at bar closes only; intraday excursions are invisible to drawdown.
- No stop-loss, take-profit, trailing stops or time exits are built into the engine.
- The report currently carries no `assumptions` array (the payoff engine does); callers must
  apply the assumptions in this document.

---

## 3. Fees and taxes — Implemented (`engine-rs/src/costs.rs`)

Rates are fractions (`0.001 = 0.1%`). Every executed leg returns an itemised breakdown
(`brokerage`, `stt`, `exchange_txn`, `stamp_duty`, `sebi_fee`, `gst`); a trade's `costs` field is
the sum of both legs and `total_costs` sums every leg.

### 3.1 Component formulas

`turnover` = fill price × qty (premium-based for options, notional-based for futures).
`turnover` is floored at 0. Charges are computed per executed order (one order per leg).

| Component | Options | Futures |
|---|---|---|
| Brokerage | ₹20 flat per order | ₹20 flat per order |
| STT | sell side only: `0.1% × turnover` (premium) | sell side only: `0.02% × turnover` (notional) |
| Exchange transaction charge | both sides: `0.03503% × turnover` (NSE options) | both sides: `0.00173% × turnover` (NSE futures) |
| Stamp duty | buy side only: `0.003% × turnover` | buy side only: `0.002% × turnover` |
| SEBI turnover fee | both sides: `0.0001% × turnover` | both sides: `0.0001% × turnover` |
| GST | `18% × (brokerage + exchange txn + SEBI fee)` | `18% × (brokerage + exchange txn + SEBI fee)` |

Leg total = sum of the six components. STT is never charged on buy legs; stamp duty is never
charged on sell legs; GST does not apply to STT or stamp duty in this model.

### 3.2 Worked examples (independently checkable)

**Options round trip** — buy 75 units at ₹150, sell 75 units at ₹200:

| Leg | Turnover | Brokerage | STT | Exchange | Stamp | SEBI | GST | Total |
|---|---|---|---|---|---|---|---|---|
| Buy @150 | 11,250 | 20.00 | 0 | 3.940875 | 0.3375 | 0.01125 | 4.3113825 | **28.6010075** |
| Sell @200 | 15,000 | 20.00 | 15.00 | 5.2545 | 0 | 0.015 | 4.54851 | **44.81801** |

Round-trip costs = **₹73.4190175** (unit test `costs::tests::options_round_trip_nifty_example`).

**Futures legs** — one NIFTY lot of 75 units: buy at ₹23,500 (notional ₹17,62,500), sell at ₹23,600
(notional ₹17,70,000):

| Leg | Brokerage | STT | Exchange | Stamp | SEBI | GST | Total |
|---|---|---|---|---|---|---|---|
| Buy @23,500 | 20.00 | 0 | 30.49125 | 35.25 | 1.7625 | 9.405675 | **96.909425** |
| Sell @23,600 | 20.00 | 354.00 | 30.621 | 0 | 1.77 | 9.43038 | **415.82138** |

Round-trip costs = **₹512.730805**. Note the asymmetry: futures STT on the sell leg dominates.

**End-to-end hand check** — `buy_and_hold` qty 10, default config (`segment = options`,
`initial_equity = 100000`, `slippage_bps = 0`, `close_at_end = true`), 4 bars with
opens `100, 100, 102, 105` and closes `100, 102, 105, 110`:
signal on bar 0 → enter at bar 1 open (100) → force close at bar 3 close (110).
`gross_pnl = (110 − 100) × 10 = 100`; entry cost = ₹24.044534; exit cost = ₹25.1559874;
`costs = ₹49.2005214`; `net_pnl = ₹50.7994786`; `final_equity = ₹100,050.7994786`
(matches `backtest::tests::entry_executes_at_next_bar_open_no_lookahead`).

### 3.3 Slippage as a cost

Slippage changes the fill price before charges are computed, so it increases or reduces turnover
and STT/exchange/SEBI/GST amounts proportionally. A 10 bps round trip on a flat price costs
roughly 10 bps of notional per leg (plus statutory charges). Recommended reporting: show
`total_costs` and run sensitivity at 0/1/5/10 bps.

### 3.4 Period correctness and configurability

- **Implemented:** the schedule is a single static `CostConfig` applied to every historical bar.
  It reflects one (post-October 2024) rate regime and is not effective-date aware. Results on
  older data are therefore not historically tax-accurate and must be labelled as such.
- **Implemented:** `CostConfig` is configurable in Rust; defaults are unit-tested.
- **Not yet exposed:** the HTTP/stdio backtest `config` does not accept cost overrides, and run
  records do not store a cost-sheet version — every API run uses `CostConfig::default()`.
- **Not modelled:** broker-specific brokerage slabs, NSE vs BSE exchange-rate differences, IPFT,
  clearing/clearing-member charges, minimum/rounding conventions per exchange, DP charges or
  delivery STT for cash equity, margin funding interest, auto square-off fees, GST on other
  bases, and exchange penalty/price-band rejections.
- **Target policy:** version the cost schedule (`cost-schedule-id` + effective-from date),
  persist the resolved schedule in every run record, expose overrides/effective periods, and add
  a golden test per historical regime before showing pre-2024 tax-accurate claims.

---

## 4. Slippage — Implemented

- One configurable parameter `slippage_bps` (0–1000, default 0) applied adversely to every fill:
  buys at `price × (1 + bps/10,000)`, sells at `price × (1 − bps/10,000)`.
- Applied to strategy entries/exits at the next open and to the forced end-of-data exit at the
  final close.
- **Not modelled:** bid/ask spread, level-2 depth, market impact as a function of order size,
  partial fills, price bands/circuit limits, gap-through fills for stops (stops themselves are
  not part of the engine).
- **Guidance:** the API examples use `slippage_bps: 1.0`; treat any single value as an
  assumption and publish sensitivity around it.

---

## 5. Liquidity — Gap

**Implemented:** none. `volume` is validated (`>= 0`) but the backtester fills the full `qty`
regardless of bar volume. Zero-volume bars are detected by the data-quality module
(`internal/quality`, surfaced in the Quality tab) but do not block a backtest.

**Limitations:** a small bar volume cannot absorb a large notional; the equity curve ignores the
participation cost of liquidating size; synthetic EOD volumes (from `cmd/seed-demo`) are
fictional and must never be used to draw liquidity conclusions.

**Target policy (Stage 2):**

1. Optional `max_participation_pct` (e.g. default 1–5% of bar volume): cap fill quantity to
   `pct × bar.volume`, producing partial fills and carry-over of the unfilled quantity to the
   next bar; or reject the request with an explicit error when `qty` exceeds the cap on every bar.
2. Emit a `warnings` array in the report when any fill exceeds the participation cap, when bars
   have zero volume, or when the position notional exceeds free cash (remember: the engine
   currently allows negative cash).
3. Volume-aware slippage: widen slippage when `qty / bar.volume` is large.
4. Surface a liquidity assumption in the report `assumptions` list matching the payoff engine.

Until then, callers must choose `qty` so that `qty << bar volume` and set `slippage_bps`
conservatively; treat backtests on thin or synthetic-volume data as illustrative only.

---

## 6. Lot size, contract changes and expiry — Gap

**Implemented:** `qty` is fixed units for the entire run. The bar backtester does not read the
instrument master (`internal/instruments` has reference lot sizes, expiries, strikes and option
types for built-in indices/equities and user-added contracts, but these are not linked to
backtest requests). There is no rollover, no expiry handling and no contract-lifecycle state.

**Why this matters for F&O:**

- Lot sizes are revised by the exchanges from time to time (for example the 2024 index-derivative
  lot revisions). A backtest spanning a revision with fixed `qty` misstates notional, STT and
  P&L after the change.
- A futures/options backtest must run on a single contract expiry or on an explicitly rolled
  series. A vendor "continuous" series silently hides roll gaps and roll costs; a raw stitched
  series introduces artificial price jumps on roll dates that the current engine will trade as
  if they were market moves.
- Index derivatives are cash-settled at expiry; single-stock derivatives are physically settled
  (delivery obligations, STT on exercise/delivery, stock-specific expiry mechanics). Options
  positions at expiry settle to intrinsic value if ITM or expire worthless; the backtester does
  not model either.
- Weekly and monthly expiries (NSE Tuesday, BSE Thursday per the calendar rules in
  `engine-rs/src/regime.rs` / `internal/marketcal`) are not special-cased.

**Operational rules until the gap is closed:**

1. Backtest one contract at a time (single expiry for options/futures). Do not feed a raw
   stitched continuous contract series; if a rolled series is used, use one where the price
   history is already back-adjusted (declare the method in the import provenance `source` /
   `dataset` / `licence` fields) and treat roll cost as additional slippage.
2. Set `qty = lots × lot_size` for the contract's actual lot size on that date, and re-run
   segments around any known lot-size change instead of crossing it with one `qty`.
3. Do not hold an options backtest past the contract's expiry date; stop the series at the
   expiry session. Use the payoff engine (`POST /api/v1/payoff`) for expiry P&L of multi-leg
   structures — it explicitly excludes costs and early exercise in its `assumptions`.

**Target policy (Stage 2):**

- Request-level `lots` + `instrument` reference; engine resolves the lot size as of each bar
  from a versioned, point-in-time contract calendar (contract master version stored in the run).
- Expiry policy: default square-off at the expiry session's close (cash-settled index
  derivatives); optional roll rule (roll at a specified bars-before-expiry offset into the next
  contract with explicit roll slippage); error with a clear message if a run crosses an expiry
  or a lot-size change without an explicit policy.
- Contract master checks before backtesting a symbol (expiry ≥ last bar, lot size present,
  segment matches `config.segment`).

---

## 7. Corporate actions — Gap

**Implemented:** none. Prices are used exactly as imported. The engine has no concept of splits,
bonuses, rights issues, dividends, mergers/demergers, symbol changes, buybacks or delisting.

**Current limitations:**

- A split or bonus on a cash equity creates a large artificial price drop on the ex-date; a
  trend/EMA strategy will read it as a crash and a naive backtest can show a false loss or false
  gain. On the other hand a dividend is ignored (price-only return, not total return).
- The bar store keeps one series per symbol; there is no adjustment-factor sidecar and no
  as-of publication timestamp for action data (provenance covers data source/licence/as-of but
  not adjustment method).
- The repo has no constructed universe, so survivorship bias can only enter through data the
  user imports (e.g. importing only currently listed stocks).

**Operational rules until the gap is closed:**

1. For cash-equity backtests, import split/bonus-adjusted (or explicitly back-adjusted) history
   and state the adjustment method in the import provenance (`source` / `dataset` fields, e.g.
   `dataset=adjusted-eod`). Never mix adjusted and unadjusted history for one symbol.
2. Total return vs price return must be stated with any result; the current backtester is
   price-return only.
3. Do not run a cash-equity backtest across a known corporate-action ex-date without adjusted
   data; results are invalid.

**Target policy (Stage 2):**

- A point-in-time corporate-action table per symbol keyed by ex-date with an
  as-of/publication timestamp (so revised or later-announced actions never leak into earlier
  bars): split/bonus factor (adjust price by `1/factor`, multiply quantity, keep cost basis),
  cash dividend (credit `qty × dividend` to cash on ex-date for total-return runs or adjust
  prices for price-return runs), symbol change/merger mapping.
- Every run stores the corporate-action policy version and the list of actions applied.
- Import provenance records whether a series is raw, back-adjusted or total-return adjusted;
  the quality module flags unexplained single-bar gaps consistent with unadjusted actions.

---

## 8. Reproducibility and run provenance

**Implemented today:**

- A backtest is a pure function of `(bars, strategy, config, compiled engine code)`. Re-running
  the same request on the same engine build produces the same numbers bit-for-bit.
- The Go API persists each run to `DATA_DIR/runs/<id>.json` with `id` (UTC timestamp + random
  suffix), `created_at`, `symbol` (if a stored symbol was used), bar count, `strategy`, `config`
  and the full `report`; the audit log records `backtest_run` with `run=<id> symbol=... bars=...
  trades=...`. Exports: JSON (full run), CSV (trade log incl. IST timestamps), equity CSV.
- Dataset provenance is recorded on the bar series sidecar (`source`, `dataset`, `licence`,
  `entitlement`, `as_of`, `imported_at`, SHA-256 `fingerprint` of the stored canonical CSV).
  The deterministic synthetic seed (`cmd/seed-demo`, version `eod-synth-v1`) produces the same
  `fingerprint` on every machine for the same `-sessions` / `-end` inputs.
- Walk-forward runs carry an explicit report version `walkforward-v1`.

**Not yet recorded in the run record (gaps):**

- the input series `fingerprint` (the hash exists on the bar sidecar but is not copied into
  `DATA_DIR/runs/<id>.json`, and inline-bar requests have no fingerprint at all);
- `engine_version` / build identity and the cost-schedule version;
- the holiday/calendar version used by the strategy (none is used by the backtester today);
- an `assumptions` / `warnings` list in the backtest report.

**Target policy (Stage 2):** embed `inputs_fingerprint` (SHA-256 of the canonical bar series and
config, or of inline bars), `engine_version`, `cost_schedule_id` and applied-policy versions
(calendar, contract master, corporate actions) in every run record; add a `backtest-v2` report
version and an `assumptions` field; add a "re-run and compare" check that recomputes a stored
run and reports drift.

---

## 9. Walk-forward validation — Implemented (`engine-rs/src/walkforward.rs`)

The anti-overfitting gate for strategy parameters. Pinned to report version `walkforward-v1`.

- **Protocol:** non-overlapping rolling origin. Each window has `train_bars` in-sample bars
  followed immediately by `test_bars` out-of-sample bars; windows advance by `test_bars`.
- **Candidates:** all `(fast, slow)` pairs in the supplied `fast_grid × slow_grid`
  (defaults: fast `[3, 5, 8, 13]`, slow `[13, 21, 34]`) with `fast < slow <= train_bars`. At most
  2,500 candidate combinations per window and the API rejects workloads where
  `windows × valid_candidates × (train_bars + test_bars) > 50,000,000`.
- **Selection:** the candidate with the highest post-cost `final_equity` on the training slice
  wins (ties → smaller `fast`, then smaller `slow`). Test slices never feed selection.
- **Evaluation:** each winner is backtested once on the following test slice, starting from the
  equity the previous test window ended with (compounding); the test equity curves are stitched
  into a single out-of-sample curve used for OOS metrics.
- **Outputs per window:** train/test metrics (`trades`, `final_equity`, `total_return_pct`,
  `max_drawdown_pct`, `total_costs`, `win_rate`, `profit_factor`), chosen `fast`/`slow`, date
  ranges; aggregate `oos`, `oos_equity_curve`, `oos_bars`, `total_bars`,
  `candidates_per_window`, and a `benchmark` that is a **full-series buy-and-hold reference**
  (includes training periods; for comparison only, not out-of-sample).
- **Input requirements:** `train_bars >= 2`, `test_bars >= 2`, at least `train_bars + test_bars`
  bars, `config.qty > 0`; same bar/config validation as backtests.
- **Not done here:** multiple-testing correction, parameter-stability diagnostics, cost/slippage
  sensitivity sweeps, and OOS comparison against regime-conditioned baselines — targeted in
  Stage 2/3 as part of the Adaptive Regime Engine slow loop.

---

## 10. Correctness gates and verification

| Gate | Status | Evidence |
|---|---|---|
| No look-ahead (signal on bar `i`, fill on bar `i+1`) | Implemented | `backtest.rs` tests `entry_executes_at_next_bar_open_no_lookahead`, `exit_on_next_open_realises_trade` |
| Adverse slippage on both legs | Implemented | `backtest.rs::slippage_is_adverse_on_both_legs` |
| Invalid state orders ignored | Implemented | `backtest.rs::ignored_orders_while_in_position` |
| Cost formulas and examples | Implemented | `costs.rs` tests (`options_round_trip_nifty_example`, `futures_legs_use_notional_and_sell_stt`, `zero_turnover_only_brokerage_and_gst`); §3.2 hand-checked |
| Engine/API validation (bars, strategy, config) | Implemented | `main.rs` tests, `httpapi/backtest_test.go`, `httpapi/walkforward_test.go` |
| Deterministic synthetic dataset + provenance | Implemented | `internal/synthdata` tests; WSL smoke (`seed-demo` → `/api/v1/backtests`) |
| Point-in-time input snapshot & run-level versions | Gap | §8 target policy |
| Liquidity/participation and warnings | Gap | §5 target policy |
| Lot-size changes, expiry, rollover | Gap | §6 target policy |
| Corporate actions | Gap | §7 target policy |
| Effective-date cost schedules | Gap | §3.4 target policy |

A backtest is a simulation, not proof of future performance.

---

## 11. Summary of explicit assumptions (to be surfaced in reports)

1. Single instrument, single long position, fixed unit quantity, fully cash-funded (no margin,
   no leverage, no shorting, no cash-sufficiency check).
2. Strategy decisions at bar close; fills at the next bar's open at the open price adjusted by
   `slippage_bps`; final open position force-closed at the last close when `close_at_end` is true.
3. Full fills only — bar volume does not constrain size.
4. Charges follow the single static default NSE F&O schedule in §3.1 applied to the slipped
   turnover; no broker-specific, period-specific or state-specific variations.
5. No expiry, rollover, lot-size changes, corporate actions, dividends, stops or intraday marks.
6. Timestamps are exchange bar timestamps (IST in this repo); results are price-return based.
