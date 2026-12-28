# Backtest Specification — Execution, Costs and Data Assumptions

> **Status:** Working specification for the Stage-1 bar backtester. Sections marked **Implemented** describe behaviour pinned to code (`services/engine-rs/src/{backtest,costs,walkforward}.rs`, `services/api-go/internal/httpapi/{backtests,walkforward}.go`). Sections marked **Target policy** are required before production use and are not yet built.
> **Report version:** `backtest-v2` (execution, costs, liquidity, contract lifecycle, provenance) and `walkforward-v2`.
> **Market:** India — NSE/BSE equity derivatives (`exchange: NSE | BSE`, segments options and futures) and MCX commodity derivatives (`exchange: MCX`, `commodity_class: non_agri | agri`). Cash-equity corporate actions are specified here but not yet modelled; lot-size changes, expiry settlement and effective-dated cost schedules are modelled in v2.
> **Rate caveat:** Default charges reflect commonly published NSE F&O and MCX commodity rates (including the October 2024 STT change and the 2026-04 schedule entries) and must be verified against current exchange, SEBI and broker circulars before production use. This document is not tax advice.
> **Relationship:** Implements the "Backtest correctness gates" of [TECHNICAL_BLUEPRINT.md](TECHNICAL_BLUEPRINT.md) §10 and the Stage-1 deliverable "Backtest specification covering fees, taxes, slippage, liquidity, lot-size/contract changes, expiry handling and corporate actions as applicable" in [planning/UPDATED_EXECUTION_PLAN_2026-12-27.md](../planning/UPDATED_EXECUTION_PLAN_2026-12-27.md).

---

## 1. Scope

The backtester is a deterministic, single-instrument, long-only bar simulator exposed through
`POST /api/v1/backtests` and reused by the rolling walk-forward harness (`POST /api/v1/walkforward`).
It answers one question: given a stored (or inline) OHLCV series, a strategy and a
cost/liquidity/slippage configuration, what would have happened to a fully-funded long position,
including Indian F&O and MCX commodity charges on every executed fill, liquidity-capped partial
fills, and (in contract mode) lot-sized entries with expiry-day settlement. Supported markets
are NSE/BSE equity derivatives and MCX commodity derivatives (non-agri or agri).

Out of scope: multi-leg option structures (use the payoff engine for expiry P&L and scenario
grids), short selling, intraday tick fills, order-book/market-impact simulation, margin and
leverage modelling, portfolio-level capital allocation, dividends and corporate actions,
contract rollover into the next expiry, and live execution. Every output is a simulation, not
proof of future performance and not investment advice.

**Reproducibility expectation (Stage-1 exit criterion):** the same input bars, strategy and
config must always produce the same report. The engine has no randomness and no clock
dependence; arithmetic is deterministic IEEE-754 `f64` in a fixed loop order. Each API run
records a SHA-256 `inputs_fingerprint` over the resolved inputs (§8).

---

## 2. Execution model — Implemented (`backtest-v2`)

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
| `segment` | `options` | `options` \| `futures` | Selects the cost schedule columns (§3) |
| `exchange` | `NSE` | `NSE` \| `BSE` \| `MCX` | Marketplace that sets the cost schedules and session clocks (§2.8). API trims/upper-cases; empty defaults to `NSE` and is kept empty in the normalised config so legacy fingerprints are unchanged |
| `commodity_class` | `non_agri` (MCX only) | `non_agri` \| `agri` | MCX session hours and CTT/SEBI treatment (§2.8, §3.1). Rejected with `exchange` NSE/BSE. API trims/lower-cases |
| `close_at_end` | `true` | boolean | Force-close an open position at the final bar's close |
| `cost_schedule` | `"auto"` | `auto` \| `nse-fno-2023-04` \| `nse-fno-2024-10` \| `nse-fno-2026-03` \| `nse-fno-2026-04` \| `mcx-com-2026-04` \| `mcx-com-agri-2026-04` | `auto` picks the schedule in force at each fill bar's timestamp; an id pins that schedule for every fill. Schedules are market-scoped: a pinned id must belong to the resolved market (`equity_fno`, `mcx_non_agri`, `mcx_agri`), else 400 (`schedule "X" applies to market A but config resolves to B`). API trims/lower-cases the value |
| `cost_overrides` | none | 9 optional fields, rates `0..=1`; `brokerage_per_order` `0..=1,000,000` | Layer per-run overrides on top of the selected schedule (§3.4) |
| `max_participation_pct` | none (unlimited) | `(0, 100]` | Cap each fill at `pct% × bar.volume`; remainder carries to later bars (§2.5) |
| `contract` | none | see below | Contract-mode sizing + expiry settlement (§2.6); forbids `config.qty` and `strategy.qty` |

`contract` fields:

| Field | Rules |
|---|---|
| `expiry` / `expiry_ts` | Exactly one. `expiry` is `YYYY-MM-DD`; the Go API resolves it to the session close of the resolved market on that date (`15:30` IST equity/F&O, `23:30` IST MCX non-agri, `17:00` IST MCX agri) and stores `expiry_ts`. `expiry_ts` must be `> 0` |
| `lots` | `1..=100000` (required in practice; default 0 is rejected) |
| `lot_size` | `> 0` (required) |
| `lot_changes` | Optional list of `{from` \| `from_ts`, `lot_size > 0}`. Exactly one of `from` (date resolved to IST midnight epoch) or `from_ts >= 0`; `from_ts` strictly increasing; each `<= expiry_ts` |
| bars vs expiry | The last bar's `ts` must not exceed `expiry_ts` ("bars extend beyond contract expiry") |

### 2.2 Order timing and fill prices

1. A strategy is evaluated on the **close of bar `i`** with only bars `0..=i` (no look-ahead).
2. Any order generated fills starting at the **open of bar `i + 1`** — never on the signal bar.
   If the signal fires on the last bar, no order is generated (the loop ends).
3. Pending orders for the current bar execute **before** `close_at_end`/expiry handling on the
   same bar.
4. Fill price applies adverse slippage:
   - buy fill = `price × (1 + slippage_bps / 10000)`
   - sell fill = `price × (1 − slippage_bps / 10000)`
   - Strategy entries/exits and carried partial fills use the **open**; the **final close** is
     used for forced exits (end of data or expiry settlement).
5. Fees for each fill are computed on the slipped turnover (fill price × fill qty) with the
   schedule in force at that fill's bar timestamp (or the pinned schedule).

Only one position exists at a time. An entry signal is ignored while a position is open, while
an entry is still filling, or while an exit is pending; an exit signal while flat is ignored.
An exit signal cancels any unfilled remainder of a pending entry.

### 2.3 Position, cash and equity accounting

- Every fill is settled against cash immediately:
  - entry fill: `cash -= fill × fill_qty + fill_cost`; the position's unit count, entry notional,
    entry cost and fill count accumulate across partial entry fills.
  - exit fill: `cash += fill × fill_qty − fill_cost`; exit notional, exit cost and fill count
    accumulate across partial exit fills. The trade is finalised when the remaining open qty
    reaches zero (within `1e-9`).
- The position is funded entirely from cash; there is no margin, no leverage and no check that
  cash stays positive — size `qty`/lots so the notional fits the account.
- Equity is marked to the close of every bar: `equity = cash + open_qty × close` while long,
  else `cash`. The equity curve has one point per bar.
- `final_equity` is the last equity point; `total_return_pct = (final_equity / initial_equity − 1) × 100`.
- `max_drawdown_pct` is the largest peak-to-trough close-to-close decline as a percentage of the
  running peak, with the peak seeded from `max(initial_equity, first equity point)`.
- If a position is still open at the end of the data and neither `close_at_end` nor expiry
  settlement applies, it remains open: the trade is not added to `trades`, exit costs are not
  charged, and `final_equity` is the mark-to-market value at the final close.

Trade record fields: `entry_ts` (first entry fill bar), `entry_price` (qty-weighted average
slipped entry fill), `exit_ts` (last exit fill bar), `exit_price` (qty-weighted average slipped
exit fill), `qty` (total units), `gross_pnl = exit_notional − entry_notional`,
`costs = entry_cost + exit_cost`, `entry_cost`, `exit_cost`, `fills` (entry + exit fill count),
`net_pnl = gross_pnl − costs`.

Report fields (`backtest-v2`): `version`, `engine_version`, `trades`, `final_equity`,
`total_return_pct`, `max_drawdown_pct`, `total_costs` (sum of `cost_breakdown`),
`cost_breakdown{brokerage, stt, exchange_txn, stamp_duty, sebi_fee, gst}`, `slippage_cost`,
`total_friction` (`total_costs + slippage_cost`), `equity_curve` (`[ts, equity]` per bar),
`warnings[]`, `assumptions[]`, `execution{...}`, `contract` (null or
`{expiry_ts, lots, lot_size, lot_changes, expired_in_position}`).

`execution` records the resolved settings: `bars`, `first_ts`, `last_ts`, `segment`, `market`
(`equity_fno`, `mcx_non_agri` or `mcx_agri`), `slippage_bps`, `close_at_end`,
`max_participation_pct` (null = unlimited), `cost_schedule`
(`"auto"` or pinned id), `cost_schedules_used` (ids that priced at least one fill, ordered by
effective date), `cost_overrides` (only fields that were set), `fills` (total executed fills).

### 2.4 Strategies and sizing

| Strategy | Parameters | Signal logic | Exit |
|---|---|---|---|
| `ema_cross` | `fast`, `slow`, plus size: `qty` (fixed mode) or `config.contract` (contract mode) | `fast >= 1`, `slow > fast`, `slow <= bars`. EMA seeded with the SMA of the first `period` values, then `ema = α·close + (1−α)·prev` with `α = 2/(period+1)` (same definition as `indicators-v1`). Long entry when previous `fast ≤ slow` and current `fast > slow`. | Exit when previous `fast ≥ slow` and current `fast < slow` |
| `buy_and_hold` | Size only (`qty` or `config.contract`) | Enters at the next bar's open after the first bar's close (bar 0 signal). | Only the forced close (end of data / expiry) |

Notes:

- `ema_cross` needs at least `slow` bars' worth of EMA values; on early bars it returns no signal.
- **Fixed mode** (no `config.contract`): `strategy.qty` is required and must be `> 0`. `qty` is
  in **units**, not lots: for options turnover = premium × units; for futures turnover =
  price × units. Multiply by lot size yourself (preferred: use contract mode).
- **Contract mode** (`config.contract` set): `strategy.qty` and `config.qty` must be omitted and
  `config.qty` is rejected. Units are resolved at the signal bar's timestamp:
  `lot_size(ts)` = the `lot_size` of the last `lot_changes` entry with `from_ts <= ts` (or the
  base `lot_size`), and the order quantity = `lots × lot_size(ts)`.
- If `strategy` is omitted, the engine defaults to `ema_cross(9, 21, qty = 1)` (API rejects a
  missing `qty` because `strategy.qty` must be `> 0`).

### 2.5 Liquidity-aware partial fills — Implemented

When `max_participation_pct` is set (e.g. `5` = at most 5% of the bar's volume):

- Per-bar capacity = `max(0, bar.volume × pct / 100)`.
- A pending entry/exit fills `min(remaining, capacity)` at the bar's open; any unfilled
  remainder stays pending and retries on the following bar(s) at their open.
- Each partial fill is a separate executed order: it is charged its own flat brokerage and its
  own statutory components, and it is priced with the schedule in force on its own bar.
- A bar with zero capacity (volume 0 or tiny volume) leaves the order pending and counts as a
  zero-capacity bar.
- A pending entry that is still unfilled at the end of the data is dropped; the unfilled unit
  count is recorded in `warnings`.
- Forced exits (final close, expiry settlement) liquidate the **full remaining quantity
  uncapped** at the final close; if that quantity exceeds the cap, a warning is emitted.
- When `max_participation_pct` is omitted, orders fill in full at the next open regardless of
  volume (v1 behaviour).

`warnings` (deterministic, only with a cap or contract/schedule caveats):

- `"liquidity cap truncated N fill(s); the unfilled remainder was carried to later bars"`
- `"liquidity cap left a pending order unfilled on N bar(s) with insufficient volume"`
- `"forced exit at the final close exceeded the liquidity cap and was liquidated in full"`
- `"N unit(s) of a pending entry order were left unfilled at the end of data"`
- `"open position was settled at the contract expiry session close"`
- `"N lot-size revision(s) applied to entries by effective timestamp"`
- `"bars start before the earliest cost schedule (<id> effective <date>); earlier rates are not modelled and the earliest schedule was applied"` (auto mode only; `<id>` is `nse-fno-2023-04` for equity, or the earliest MCX schedule for the resolved market — `mcx-com-2026-04` / `mcx-com-agri-2026-04`, effective 2026-04-01)

### 2.6 Contract lifecycle and expiry settlement — Implemented

- Entries are sized `lots × lot_size(ts)` at the signal bar (see §2.4). Lot-size changes apply
  from their effective IST timestamp to entries signalled on or after it; an open position keeps
  the units it was entered with.
- The request is rejected when the last bar is later than `config.contract.expiry_ts`.
- If the **final bar falls on the expiry date** (same IST calendar day via
  `(ts + 19800) div 86400`), any open position is force-settled at that bar's close **even when
  `close_at_end` is false**; `contract.expired_in_position` becomes `true` and a warning is
  emitted. `expiry_ts` for a date-based expiry is the market's session close (15:30 IST equity,
  23:30 IST MCX non-agri, 17:00 IST MCX agri), so an MCX expiry-day bar at 22:00 IST is valid
  while the same bar would be rejected for an NSE contract expiring that day. (If `close_at_end`
  is true and the data ends before expiry, the ordinary end-of-data force close applies and
  `expired_in_position` stays `false`.)
- `contract.lot_changes` is echoed in the report. Rolling into the next expiry is not modelled.

### 2.7 Known execution idealisations

- Fills happen at the next open regardless of gaps and price limits; there is no order-book or
  intraday high/low fill simulation.
- Slippage is a fixed adverse basis-point haircut, not a spread or market-impact model; impact is
  represented only through the participation cap.
- Equity is marked at bar closes only; intraday excursions are invisible to drawdown.
- No stop-loss, take-profit, trailing stops or time exits are built into the engine.
- Liquidity depends on bar volume: synthetic EOD volumes are fictional and must not be used for
  liquidity conclusions; zero-volume bars are flagged by the data-quality module.
- The engine allows negative cash (no affordability check).
- Every report carries an `assumptions` array (at least the four core assumptions plus
  schedule/override/participation/contract-specific ones).

### 2.8 Market resolution and MCX session clocks — Implemented

`config.exchange` (default `NSE`) and `config.commodity_class` (MCX only, default `non_agri`)
resolve to a cost market: NSE/BSE → `equity_fno`, MCX non-agri → `mcx_non_agri`, MCX agri →
`mcx_agri`. The resolved market is echoed as `execution.market` and drives the cost schedules
(§3.1), expiry resolution and the fee assumptions. Validation (Go API mirrors the engine, 400):

| Input | Error |
|---|---|
| `exchange` not NSE/BSE/MCX | `config.exchange: unknown "<v>" (want NSE, BSE or MCX)` |
| `commodity_class` with NSE/BSE | `config.commodity_class: "<v>" is only valid with config.exchange MCX` |
| `commodity_class` not non_agri/agri | `config.commodity_class: unknown class "<v>" (want non_agri or agri)` |
| pinned schedule of another market | `config.cost_schedule: schedule "<id>" applies to market <A> but config resolves to <B>` |

Session clocks (IST, weekdays minus `DATA_DIR/holidays.txt`):

| Market / profile | Calendar `category` | Pre-open | Open | Close |
|---|---|---|---|---|
| NSE, BSE equity/F&O | (omitted → `equity`) | 09:00 | 09:15 | 15:30 |
| MCX non-agri (bullion, energy, base metals) | `non_agri` | 08:45 | 09:00 | 23:30 |
| MCX agri | `agri` | 08:45 | 09:00 | 17:00 |

The clocks are used to resolve `config.contract.expiry` (date → market session close) and are
exposed by `GET /api/v1/calendar/day|sessions?exchange=MCX&category=non_agri|agri` (MCX
responses echo `category`; equity responses omit the key). Bar timestamps are not otherwise
clamped to session hours. Not modelled: the separate MCX commodity holiday calendar (MCX shares
`DATA_DIR/holidays.txt`), the US-DST winter close (23:55 IST), the 21:00 IST close for
internationally referenceable agri contracts, pre-open order-cancellation windows, special or
partial sessions (e.g. Muhurat trading), and NSE Commodities.

---

## 3. Fees and taxes — Implemented (`engine-rs/src/costs.rs`)

Rates are fractions (`0.001 = 0.1%`) and are applied to the slipped turnover of **each executed
fill**. Every fill returns an itemised breakdown (`brokerage`, `stt`, `exchange_txn`,
`stamp_duty`, `sebi_fee`, `gst`). The report totals them into `cost_breakdown` and
`total_costs = sum(cost_breakdown)`.

### 3.1 Effective-dated schedules (NSE F&O and MCX commodities)

Equity derivatives — market `equity_fno` (`exchange` NSE or BSE):

| Schedule id | Effective (IST) | STT options sell (% premium) | STT futures sell (% notional) | NSE txn options (% premium) | NSE txn futures (% notional) |
|---|---|---|---|---|---|
| `nse-fno-2023-04` | 2023-04-01 | 0.05% | 0.01% | 0.05% | 0.0019% |
| `nse-fno-2024-10` | 2024-10-01 | 0.10% | 0.02% | 0.03503% | 0.00173% |
| `nse-fno-2026-03` | 2026-03-01 | 0.10% | 0.02% | 0.03553% | 0.00183% |
| `nse-fno-2026-04` | 2026-04-01 | 0.15% | 0.05% | 0.03553% | 0.00183% |

Held constant across all NSE schedules: brokerage ₹20 flat per executed fill; stamp duty 0.003%
(options) / 0.002% (futures) on buys; SEBI turnover fee 0.0001% (₹10 per crore) on both sides;
GST 18% on (brokerage + exchange txn + SEBI fee).

Commodity derivatives — MCX (`exchange: MCX`, `commodity_class: non_agri` or `agri`):

| Schedule id | Market | Effective (IST) | CTT options sell (% premium) | CTT futures sell (% notional) | MCX txn options (% premium) | MCX txn futures (% notional) | SEBI fee (both sides) |
|---|---|---|---|---|---|---|---|
| `mcx-com-2026-04` | `mcx_non_agri` | 2026-04-01 | 0.05% | 0.01% | 0.0418% | 0.0021% | 0.0001% (₹10 per crore) |
| `mcx-com-agri-2026-04` | `mcx_agri` | 2026-04-01 | exempt (0) | exempt (0) | 0.0418% | 0.0021% | 0.000001% (₹1 per crore) |

Held constant across both MCX schedules: brokerage ₹20 flat per executed fill; stamp duty
0.003% (options) / 0.002% (futures) on buys; GST 18% on (brokerage + exchange txn + SEBI fee).
CTT (commodity transaction tax) is sell-side only, like STT; agri commodities are CTT-exempt and
pay the lower ₹1-per-crore SEBI fee. `segment` (`options` / `futures`) selects the premium or
notional columns exactly as for NSE.

Schedule selection:

- Schedules are **market-scoped**: `equity_fno` lookups only see the four NSE schedules,
  `mcx_non_agri` only `mcx-com-2026-04`, `mcx_agri` only `mcx-com-agri-2026-04`. `cost_schedule: "auto"` (default) chooses the schedule with the greatest `effective_from_ts`
  that is `<=` the fill bar's timestamp. `effective_from_ts` is 00:00 IST on the effective date
  (e.g. `nse-fno-2024-10` = 1727721000, `mcx-com-2026-04` = 1774981800). Each fill is priced individually, so a run spanning a
  revision switches mid-run; `execution.cost_schedules_used` lists the schedules that priced at
  least one fill.
- Bars before the earliest schedule of the resolved market (2023-04-01 for equity, 2026-04-01
  for MCX) are priced with that market's earliest schedule and trigger a warning; earlier tax
  accuracy is not claimed.
- A schedule id pins that schedule for every fill (recorded in `execution.cost_schedule`).
  Pinning a schedule that belongs to another market is rejected by both API and engine.
  `cost-schedule-id` + effective date are persisted in every report.

### 3.2 Component formulas

`turnover` = fill price × fill qty (premium-based for options, notional-based for futures),
floored at 0. Charges are computed per executed fill.

| Component | Options | Futures |
|---|---|---|
| Brokerage | ₹20 flat per fill | ₹20 flat per fill |
| STT (equity) / CTT (MCX) | sell side only: `stt_options_sell × turnover` (premium) | sell side only: `stt_futures_sell × turnover` (notional) |
| Exchange transaction charge | both sides: `exchange_txn_options × turnover` (NSE or MCX options) | both sides: `exchange_txn_futures × turnover` (NSE or MCX futures) |
| Stamp duty | buy side only: `0.003% × turnover` | buy side only: `0.002% × turnover` |
| SEBI turnover fee | both sides: `sebi_fee × turnover` (₹10/crore equity and MCX non-agri; ₹1/crore MCX agri) | both sides: `sebi_fee × turnover` |
| GST | `18% × (brokerage + exchange txn + SEBI fee)` | `18% × (brokerage + exchange txn + SEBI fee)` |

Fill total = sum of the six components. STT/CTT is never charged on buy legs; stamp duty is
never charged on sell legs; GST does not apply to STT/CTT or stamp duty in this model. The
`cost_breakdown.stt` field carries STT for equity and CTT for MCX (0 for agri).

Not modelled: broker-specific brokerage slabs, NSE vs BSE exchange-rate differences, IPFT,
clearing/clearing-member charges, minimum/rounding conventions, DP charges or delivery STT for
cash equity, margin funding interest, auto square-off fees, GST on other bases, STT on exercised
options, CTT on exercised options, NSE Commodities rates, physical-delivery charges/penalties,
state agri cesses, and exchange penalty/price-band rejections.

### 3.3 Worked examples (independently checkable)

**Options round trip under the current default `nse-fno-2026-04`** — buy 75 units at ₹150, sell
75 units at ₹200 (`costs::tests::options_round_trip_current_schedule`):

| Leg | Turnover | Brokerage | STT | Exchange | Stamp | SEBI | GST | Total |
|---|---|---|---|---|---|---|---|---|
| Buy @150 | 11,250 | 20.00 | 0 | 3.997125 | 0.3375 | 0.01125 | 4.3215075 | **28.6673825** |
| Sell @200 | 15,000 | 20.00 | 22.50 | 5.3295 | 0 | 0.015 | 4.56201 | **52.40651** |

Round-trip costs = **₹81.0738925**.

**Options round trip under `nse-fno-2024-10`** (same legs,
`costs::tests::oct_2024_schedule_matches_published_rates`): buy ₹28.6010075, sell ₹44.81801,
round trip **₹73.4190175** — the October 2024 schedule with STT 0.10% options / 0.02% futures.

**Futures legs under `nse-fno-2026-04`** — one NIFTY lot of 75 units: buy at ₹23,500 (notional
₹17,62,500), sell at ₹23,600 (notional ₹17,70,000):

| Leg | Brokerage | STT | Exchange | Stamp | SEBI | GST | Total |
|---|---|---|---|---|---|---|---|
| Buy @23,500 | 20.00 | 0 | 32.25375 | 35.25 | 1.7625 | 9.722925 | **98.989175** |
| Sell @23,600 | 20.00 | 885.00 | 32.391 | 0 | 1.77 | 9.74898 | **948.90998** |

Round-trip costs = **₹1047.899155**. Note the asymmetry: futures STT on the sell leg dominates.

**End-to-end hand check** — `buy_and_hold` qty 10, default config (`segment = options`,
`initial_equity = 100000`, `slippage_bps = 0`, `close_at_end = true`, `auto` schedule), 4 bars
dated 2026-04-27 IST with opens `100, 100, 102, 105` and closes `100, 102, 105, 110`:
signal on bar 0 → enter at bar 1 open (100) → force close at bar 3 close (110).
`gross_pnl = (110 − 100) × 10 = 100`; entry cost = ₹24.050434; exit cost = ₹25.7124774;
`costs = ₹49.7629114`; `net_pnl = ₹50.2370886`; `final_equity = ₹100,050.2370886`;
`fills = 2`, `total_friction = total_costs` (no slippage).

**MCX non-agri futures under `mcx-com-2026-04`** — one CRUDEOIL lot = 100 bbl; buy at ₹6,000
(notional ₹6,00,000), sell at ₹6,100 (notional ₹6,10,000)
(`costs::tests::mcx_non_agri_futures_and_options_match_published_rates`):

| Leg | Brokerage | CTT | MCX txn | Stamp | SEBI | GST | Total |
|---|---|---|---|---|---|---|---|
| Buy @6,000 | 20.00 | 0 | 12.60 | 12.00 | 0.60 | 5.976 | **51.176** |
| Sell @6,100 | 20.00 | 61.00 | 12.81 | 0 | 0.61 | 6.0156 | **100.4356** |

Round-trip costs = **₹151.6116**.

**MCX non-agri options under `mcx-com-2026-04`** — premium 50 × 100 = ₹5,000 buy; 80 × 100 =
₹8,000 sell: buy leg ₹26.2221 (txn 2.09, stamp 0.15, SEBI 0.005, GST 3.9771); sell leg ₹31.55536
(CTT 4.00, txn 3.344, SEBI 0.008, GST 4.20336); round trip **₹57.77746**.

**MCX agri futures under `mcx-com-agri-2026-04`** — same buy ₹6,000 / sell ₹6,100 legs:
CTT is 0 on both legs and the SEBI fee drops to ₹1/crore (buy 0.06, sell 0.061). Buy leg
₹50.5388 (GST 5.8788), sell leg ₹38.78778 (GST 5.91678); round trip **₹89.32658**
(`costs::tests::mcx_agri_schedule_exempts_ctt_and_lowers_sebi_fee`).

### 3.4 Cost overrides

`config.cost_overrides` layers any subset of the nine `CostConfig` fields
(`brokerage_per_order`, `stt_options_sell`, `stt_futures_sell`, `exchange_txn_options`,
`exchange_txn_futures`, `stamp_duty_options_buy`, `stamp_duty_futures_buy`, `sebi_fee`, `gst`)
on top of the **selected** schedule for every fill (auto-selected or pinned). Rates are bounded
`0..=1` and `brokerage_per_order` `0..=1,000,000` by both API and engine. Applied overrides are
echoed in `execution.cost_overrides` (set fields only) and listed in the report's `assumptions`.
Typical use: model a discount-broker zero-brokerage plan or a different GST treatment without
editing code.

### 3.5 Slippage as a cost

Slippage changes the fill price before charges are computed, so it increases or reduces turnover
and STT/exchange/SEBI/GST amounts proportionally. The report separates `slippage_cost` (sum of
`|fill − ref price| × qty` per fill) from `total_costs` and reports
`total_friction = total_costs + slippage_cost`. Recommended: show both and run sensitivity at
0/1/5/10 bps.

---

## 4. Slippage — Implemented

- One configurable parameter `slippage_bps` (0–1000, default 0) applied adversely to every fill:
  buys at `price × (1 + bps/10,000)`, sells at `price × (1 − bps/10,000)`.
- Applied to strategy entries/exits and carried partial fills at the next open, and to the forced
  exit at the final close.
- Reported separately as `slippage_cost` and folded into `total_friction`.
- **Not modelled:** bid/ask spread, level-2 depth, market impact as a function of order size
  beyond the participation cap, price bands/circuit limits, gap-through fills for stops (stops
  themselves are not part of the engine).
- **Guidance:** the API examples use `slippage_bps: 1.0`; treat any single value as an
  assumption and publish sensitivity around it.

---

## 5. Liquidity — Implemented (v2)

**Implemented:** optional `max_participation_pct` caps each fill at `pct% × bar.volume` and
carries the remainder to later bars as partial fills (§2.5). Each partial fill is billed as its
own order (flat brokerage repeated) and priced with the schedule of its own bar. The report
carries `execution.max_participation_pct`, `execution.fills`, per-trade `fills`, and liquidity
`warnings` (truncated fills, zero-capacity bars, capped forced exit, unfilled entry at end).
`assumptions` states the cap and the forced-exit rule.

**Limitations:** volume is not checked for quality; synthetic EOD volumes (from `cmd/seed-demo`)
are fictional and must not be used to draw liquidity conclusions. There is no per-bar
market-impact penalty beyond the cap, no partial-fill rejection error (a tiny cap simply fills
slowly), and the forced exit ignores the cap by design (flagged by warning).

**Target policy (Stage 3):** volume-aware slippage (widen slippage when `qty / bar.volume` is
large), session-aware partial fill limits, and a configurable "reject unfilled at end" policy.

---

## 6. Lot size, contract changes and expiry — Implemented (v2)

**Implemented:** contract mode (`config.contract`) sizes each entry as `lots × lot_size(ts)`
with lot-size revisions keyed by effective timestamp, validates that bars do not extend past
`expiry_ts`, and settles any open position at the final bar's close when that bar falls on the
expiry date (IST day), recording `contract.expired_in_position` and a warning. The report echoes
the full contract spec (`expiry_ts`, `lots`, `lot_size`, `lot_changes`) and adds an assumption
that rolling is not modelled. Date fields (`expiry`, `lot_changes[].from`) are resolved by the
Go API to IST epochs (expiry at the market's session close — 15:30 IST equity/F&O, 23:30 IST
MCX non-agri, 17:00 IST MCX agri; lot changes at 00:00 IST).

**Why this matters for F&O:**

- Lot sizes are revised by the exchanges from time to time (for example the 2024 index-derivative
  lot revisions). A backtest spanning a revision with fixed `qty` misstates notional, STT and
  P&L after the change; `lot_changes` applies the revision to entries on or after its timestamp.
- A futures/options backtest must run on a single contract expiry or on an explicitly rolled
  series. A vendor "continuous" series silently hides roll gaps and roll costs; a raw stitched
  series introduces artificial price jumps on roll dates that the engine trades as market moves.
- MCX commodity lots are quote-unit based (e.g. CRUDEOIL 100 bbl / tick ₹1, GOLD 100 g / tick
  ₹1, SILVER 30 kg / tick ₹1, NATURALGAS 1250 mmBtu / tick ₹0.10, COPPER 2500 kg / tick ₹0.05,
  ZINC 5000 kg / tick ₹0.05). The built-in instrument master (`instruments-2026.12-v2`, 10 MCX
  commodities) carries these lot/tick values as reference; contract mode still takes `lots` /
  `lot_size` explicitly and does not auto-link to the instrument master.

**Not modelled (still gaps):** rollover into the next expiry/contract, physical-settlement
mechanics for single-stock derivatives and MCX commodities (delivery, warehouse/penalty charges),
STT on exercise/delivery, options expiry settlement
to intrinsic value vs worthless (the engine settles the traded price at the expiry close, which
for a single-option series is the premium), weekly/monthly expiry calendar special-casing,
linking `config.contract` to the instrument master (`internal/instruments`) automatically, and
contract-master checks (segment/underlying match).

**Operational rules until rollover lands:**

1. Backtest one contract at a time (single expiry). Do not feed a raw stitched continuous
   series; if a rolled series is used, use a back-adjusted one (declare the method in import
   provenance `source`/`dataset`/`licence`) and treat roll cost as additional slippage.
2. Prefer contract mode with the contract's actual lot history (`lot_changes`) and expiry date.
3. Use the payoff engine (`POST /api/v1/payoff`) for multi-leg expiry P&L — it explicitly
   excludes costs and early exercise in its `assumptions`.

**Target policy (Stage 2/3):** request-level `instrument` reference resolving lot size and
expiry from the versioned contract master; explicit roll rules with roll slippage; error when a
run crosses an expiry or lot-size change without an explicit policy.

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

**Implemented today (`backtest-v2`):**

- A backtest is a pure function of `(bars, strategy, config, compiled engine code)`. Re-running
  the same request on the same engine build produces the same numbers bit-for-bit.
- The Go API persists each run to `DATA_DIR/runs/<id>.json` with `id` (UTC timestamp + random
  suffix), `created_at`, `symbol` (if a stored symbol was used), bar count, `strategy`, `config`
  (normalised: date-based contract fields resolved to market session-close epochs, cost schedule
  and `commodity_class` lower-cased, `exchange` upper-cased — an omitted `exchange` stays empty
  so pre-MCX fingerprints are unchanged),
  `inputs_fingerprint` (SHA-256 `"sha256:<hex>"` over the JSON of
  `{symbol, bars, strategy, config}` as resolved after defaults/validation) and the full
  `report`. `POST /api/v1/backtests` returns `{"run_id", "report", "inputs_fingerprint"}`.
  The audit log records `backtest_run` with `run=<id> symbol=... bars=... trades=... version=...`.
  Exports: JSON (full run), CSV (trade log incl. IST timestamps), equity CSV.
- The report embeds `version: "backtest-v2"`, `engine_version` (sidecar crate version),
  `cost_breakdown`, `slippage_cost`, `total_friction`, `cost_schedule` /
  `cost_schedules_used` / `cost_overrides`, `execution` summary, `contract` report,
  `warnings` and `assumptions`.
- Dataset provenance is recorded on the bar series sidecar (`source`, `dataset`, `licence`,
  `entitlement`, `as_of`, `imported_at`, SHA-256 `fingerprint` of the stored canonical CSV).
  The deterministic synthetic seed (`cmd/seed-demo`, version `eod-synth-v1`) produces the same
  `fingerprint` on every machine for the same `-sessions` / `-end` inputs.
- Walk-forward runs carry an explicit report version `walkforward-v2` (schema unchanged from v1;
  the cost/liquidity settings now flow into every window).

**Still not recorded in the run record (gaps):**

- the input series `fingerprint` copied from the bar sidecar (the `inputs_fingerprint` covers the
  resolved bars themselves, so any bar change alters it);
- the holiday/calendar version used by the strategy (none is used by the backtester today);
- applied-policy versions for the contract master / corporate actions (not yet modelled).

**Target policy (Stage 2):** add `bar_series_fingerprint` reference, a "re-run and compare"
check that recomputes a stored run and reports drift, and policy versions for calendar /
contract master / corporate actions when they exist.

---

## 9. Walk-forward validation — Implemented (`engine-rs/src/walkforward.rs`)

The anti-overfitting gate for strategy parameters. Pinned to report version `walkforward-v2`
(schema identical to v1).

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
- **Costs and liquidity:** `config.cost_schedule`, `config.cost_overrides`,
  `config.max_participation_pct`, `config.exchange` and `config.commodity_class` flow into every
  window's backtests (pinned schedule, overrides, partial fills, MCX pricing). `config.contract`
  is rejected in walk-forward mode.
- **Outputs per window:** train/test metrics (`trades`, `final_equity`, `total_return_pct`,
  `max_drawdown_pct`, `total_costs`, `win_rate`, `profit_factor`), chosen `fast`/`slow`, date
  ranges; aggregate `oos`, `oos_equity_curve`, `oos_bars`, `total_bars`,
  `candidates_per_window`, and a `benchmark` that is a **full-series buy-and-hold reference**
  (includes training periods; for comparison only, not out-of-sample).
- **Input requirements:** `train_bars >= 2`, `test_bars >= 2`, at least `train_bars + test_bars`
  bars, `config.qty > 0`; same bar/config validation as backtests (no contract).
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
| Cost formulas and worked examples per schedule | Implemented | `costs.rs` tests (`options_round_trip_current_schedule`, `oct_2024_schedule_matches_published_rates`, `march_2026_schedule_keeps_stt_and_raises_exchange_charge`, `april_2023_schedule_matches_pre_oct_2024_rates`, `futures_legs_current_schedule`, `overrides_replace_selected_fields_only`); §3.3 hand-checked |
| Effective-dated auto schedule selection + pinned schedule | Implemented | `costs.rs::schedule_lookup_respects_ist_midnight_boundaries`; `backtest.rs::cost_schedule_auto_switches_mid_run_and_pins`, `pinned_schedule_and_overrides_apply_to_every_fill` |
| Cost overrides (HTTP → engine → report) | Implemented | `main.rs::backtest_v2_wires_overrides_participation_and_pinned_schedule`; `httpapi::TestBacktestV2ConfigNormalizationAndForwarding` |
| Liquidity-aware partial fills and warnings | Implemented | `backtest.rs::liquidity_cap_splits_entry_and_bills_each_fill`, `zero_volume_bar_carries_pending_order`, `liquidity_cap_splits_exit_across_bars`, `unfilled_entry_at_end_warns_and_keeps_cash` |
| Lot-size changes, contract expiry settlement | Implemented | `backtest.rs::contract_lots_and_expiry_settlement`, `units_spec_lot_changes_apply_by_timestamp`, `contract_lot_change_applies_to_second_entry`, `validate_contract_rejects_bad_inputs` |
| MCX commodity market (costs, CTT/agri exemption, market-scoped schedules, validation) | Implemented | `costs.rs::mcx_schedules_are_market_scoped`, `mcx_non_agri_futures_and_options_match_published_rates`, `mcx_agri_schedule_exempts_ctt_and_lowers_sebi_fee`; `backtest.rs::mcx_market_prices_ctt_and_agri_exemption`, `mcx_bars_before_earliest_schedule_warn_and_use_earliest_mcx`; `walkforward.rs` MCX forwarding test; `main.rs::backtest_mcx_exchange_and_commodity_class_wire_market`; `httpapi::TestBacktestMCXMarketConfigNormalizationAndForwarding`, `TestWalkForwardForwardsMCXMarketConfig`; `smoke-backtest-v2.sh` MCX hand-checks |
| MCX session clocks (calendar categories, expiry at 23:30 / 17:00 IST, late MCX expiry-day bars) | Implemented | `marketcal::TestProfilesAndParseHHMM`, `TestSessionClosePerCategory`, `TestStatusForAndRangeForMCX`; `httpapi::TestCalendarMCXCategories`; `httpapi::TestBacktestMCXNonAgriExpiryAcceptsLateBars` |
| Separate MCX commodity holiday calendar, US-DST 23:55 close, 21:00 agri close, NSE Commodities | Gap | §2.8 limitations |
| Report v2 fields reconcile (`total_costs = Σ breakdown`, `total_friction`, `fills`) | Implemented | `backtest.rs::report_v2_fields_reconcile`; `main.rs::backtest_v2_report_shape_and_contract_mode` |
| Engine/API validation (bars, strategy, config, contract dates) | Implemented | `main.rs` tests, `httpapi/backtest_test.go` (`TestBacktestV2ValidationErrors`), `httpapi/walkforward_test.go` |
| Deterministic synthetic dataset + provenance | Implemented | `internal/synthdata` tests; WSL smoke (`seed-demo` → `/api/v1/backtests`) |
| Run-level input fingerprint + versions | Implemented | `httpapi/backtest_test.go` (fingerprint prefix/length, persisted equality); report `version`/`engine_version` |
| Corporate actions | Gap | §7 target policy |
| Rollover into next expiry / contract master linkage | Gap | §6 target policy |
| Volume-aware slippage / market impact | Gap | §5 target policy |

A backtest is a simulation, not proof of future performance.

---

## 11. Summary of explicit assumptions (surfaced in every report)

The engine emits these in `report.assumptions`; callers should treat them as binding on results:

1. Signals are evaluated at bar close and orders execute at the next bar open with adverse
   slippage.
2. Single long position only: fully cash funded, with no leverage, margin or short selling.
3. Fees follow effective-dated schedules selected by fill timestamp unless a schedule is pinned:
   NSE F&O schedules (STT on sell legs; STT on exercised options, IPFT charges and
   broker-specific brokerage slabs are not modelled) or, for `exchange: MCX`, MCX commodity
   schedules (non-agri: CTT on sell legs, MCX transaction charges on both sides, SEBI fee ₹10 per
   crore; agri: CTT exempt, SEBI fee ₹1 per crore; CTT on exercised options, NSE Commodities
   rates, physical delivery and broker-specific brokerage slabs are not modelled).
4. Cost-schedule mode (auto per fill, or pinned id), applied overrides, and liquidity rule (no
   cap, or `pct%` of bar volume with carry-over and each partial fill billed as a separate order;
   forced exits liquidate in full regardless of the cap).
5. In contract mode: entries are sized `lots × lot_size`, lot-size revisions apply from their
   effective timestamps, an open position on expiry day settles at the expiry session close, and
   rolling to the next expiry is not modelled.
6. No corporate actions, dividends, stops or intraday marks; timestamps are exchange bar
   timestamps (IST in this repo); results are price-return based.
