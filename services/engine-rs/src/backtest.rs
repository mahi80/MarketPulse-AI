//! Event-driven bar backtester (`backtest-v2`).
//!
//! Semantics (no look-ahead):
//! - `Strategy::on_bar` is called after bar `i` closes with all bars up to and
//!   including `i`.
//! - Any order it returns is executed at the **open of bar `i + 1`**, with
//!   adverse slippage in basis points.
//! - Every executed fill is charged through the effective-dated Indian F&O cost
//!   model ([`crate::costs`]): the schedule in force at the fill's bar timestamp
//!   unless the run pins one, plus optional per-run overrides.
//! - When `max_participation_pct` is set, a fill can consume at most that share
//!   of the bar's volume; any remainder is carried to subsequent bars at their
//!   opens. Each partial fill is a separate executed order (and is charged
//!   brokerage separately).
//! - An optional single-contract lifecycle (`contract`) sizes entries as
//!   `lots × lot_size` with effective-dated lot-size revisions, rejects bars
//!   beyond the expiry timestamp and settles an open position at the expiry
//!   session close.
//! - An open position at the end of data is force-closed at the final close when
//!   `close_at_end` is enabled (or always on expiry day for a contract).
//!
//! Reports carry a version, engine version, itemised cost breakdown, slippage
//! cost, warnings, assumptions and the resolved execution summary so a run can
//! be reproduced and audited.

use crate::costs::{
    apply_overrides, earliest_schedule, leg_cost, schedule_for, CostBreakdown, CostMarket,
    CostOverrides, CostSchedule, Segment, Side, COST_SCHEDULES,
};
use serde::{Deserialize, Serialize};

/// Pinned report version. Bump when execution, cost or report semantics change.
pub const BACKTEST_VERSION: &str = "backtest-v2";
/// Brokerage and statutory charges are rounded at report level only (f64).
const QTY_EPS: f64 = 1e-9;
const IST_OFFSET_SECS: i64 = 19_800;
/// Upper bound on contract lots accepted per run.
pub const MAX_CONTRACT_LOTS: u32 = 100_000;

#[derive(Debug, Clone, Copy, Serialize, Deserialize)]
pub struct Bar {
    pub ts: i64,
    pub open: f64,
    pub high: f64,
    pub low: f64,
    pub close: f64,
    pub volume: f64,
}

#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Order {
    /// Open a long position of `qty` units at the next bar's open.
    EnterLong { qty: f64 },
    /// Close the open long position at the next bar's open.
    Exit,
}

pub trait Strategy {
    /// Called once per completed bar. Return an [`Order`] to execute at the next open.
    fn on_bar(&mut self, bars: &[Bar], idx: usize, in_position: bool) -> Option<Order>;
}

/// Lot-size revision effective from `from_ts` (bar timestamps `>= from_ts` use
/// `lot_size`).
#[derive(Debug, Clone, Copy, PartialEq, Serialize, Deserialize)]
pub struct LotChange {
    pub from_ts: i64,
    pub lot_size: f64,
}

/// Order sizing: explicit units, or lots × lot size with effective-dated changes.
#[derive(Debug, Clone, PartialEq)]
pub enum UnitsSpec {
    Fixed(f64),
    Lots {
        lots: f64,
        lot_size: f64,
        /// Sorted by `from_ts` ascending; later entries win once effective.
        changes: Vec<LotChange>,
    },
}

impl UnitsSpec {
    /// Units to order for a signal evaluated on a bar at timestamp `ts`.
    pub fn units_at(&self, ts: i64) -> f64 {
        match self {
            UnitsSpec::Fixed(q) => *q,
            UnitsSpec::Lots {
                lots,
                lot_size,
                changes,
            } => {
                let mut size = *lot_size;
                for c in changes {
                    if ts >= c.from_ts {
                        size = c.lot_size;
                    } else {
                        break;
                    }
                }
                lots * size
            }
        }
    }
}

/// Single-contract lifecycle metadata (no rolling to the next expiry).
#[derive(Debug, Clone, PartialEq)]
pub struct ContractSpec {
    /// Exchange close (15:30 IST) on expiry day. Bars must have `ts <= expiry_ts`.
    pub expiry_ts: i64,
    pub lots: u32,
    /// Lot size in force before the first lot change.
    pub lot_size: f64,
    /// Lot-size revisions sorted by `from_ts` ascending.
    pub lot_changes: Vec<LotChange>,
}

/// Validates contract metadata against the bar series. The engine and the Go
/// control plane both enforce these rules. Returns a message prefixed with
/// `config.contract` where applicable.
pub fn validate_contract(bars: &[Bar], contract: &ContractSpec) -> Result<(), String> {
    if contract.expiry_ts <= 0 {
        return Err("config.contract.expiry_ts must be positive".into());
    }
    if contract.lots == 0 || contract.lots > MAX_CONTRACT_LOTS {
        return Err(format!(
            "config.contract.lots must be within 1..={MAX_CONTRACT_LOTS}"
        ));
    }
    if !(contract.lot_size.is_finite() && contract.lot_size > 0.0) {
        return Err("config.contract.lot_size must be a positive number".into());
    }
    let mut prev: Option<i64> = None;
    for (i, c) in contract.lot_changes.iter().enumerate() {
        if !(c.lot_size.is_finite() && c.lot_size > 0.0) {
            return Err(format!(
                "config.contract.lot_changes[{i}].lot_size must be a positive number"
            ));
        }
        if let Some(p) = prev {
            if c.from_ts <= p {
                return Err(format!(
                    "config.contract.lot_changes[{i}].from_ts must be strictly increasing"
                ));
            }
        }
        if c.from_ts > contract.expiry_ts {
            return Err(format!(
                "config.contract.lot_changes[{i}].from_ts must not be after contract expiry"
            ));
        }
        prev = Some(c.from_ts);
    }
    let last = bars
        .last()
        .ok_or_else(|| "bars: at least 2 bars required".to_string())?;
    if last.ts > contract.expiry_ts {
        return Err(format!(
            "bars extend beyond contract expiry (last bar ts {} > expiry_ts {})",
            last.ts, contract.expiry_ts
        ));
    }
    Ok(())
}

#[derive(Debug, Clone)]
pub struct BacktestConfig {
    pub initial_equity: f64,
    /// Default quantity used when the strategy does not specify one.
    pub qty: f64,
    /// Adverse slippage applied to every fill, in basis points (1 bp = 0.01%).
    pub slippage_bps: f64,
    pub segment: Segment,
    /// Exchange/market whose cost schedules apply (NSE/BSE equity F&O or MCX commodity).
    pub market: CostMarket,
    /// `None` picks the effective-dated schedule per fill timestamp; `Some`
    /// pins one schedule for every fill in the run.
    pub cost_schedule: Option<&'static CostSchedule>,
    /// Overrides layered on top of the selected schedule.
    pub cost_overrides: CostOverrides,
    /// Force-close any open position at the final bar's close.
    pub close_at_end: bool,
    /// Maximum share of a bar's volume (percent, `0 < p <= 100`) that one order
    /// may fill on that bar. `None` = unlimited (no liquidity constraint).
    pub max_participation_pct: Option<f64>,
    /// Optional single-contract lifecycle (lots, lot-size revisions, expiry).
    pub contract: Option<ContractSpec>,
}

impl Default for BacktestConfig {
    fn default() -> Self {
        Self {
            initial_equity: 100_000.0,
            qty: 1.0,
            slippage_bps: 0.0,
            segment: Segment::Options,
            market: CostMarket::EquityFno,
            cost_schedule: None,
            cost_overrides: CostOverrides::default(),
            close_at_end: true,
            max_participation_pct: None,
            contract: None,
        }
    }
}

#[derive(Debug, Clone, Serialize)]
pub struct Trade {
    pub entry_ts: i64,
    pub entry_price: f64,
    pub exit_ts: i64,
    pub exit_price: f64,
    pub qty: f64,
    pub gross_pnl: f64,
    pub costs: f64,
    pub entry_cost: f64,
    pub exit_cost: f64,
    /// Number of executed fills (entry + exit) that built and closed the trade.
    pub fills: u32,
    pub net_pnl: f64,
}

/// Resolved execution settings recorded with the report.
#[derive(Debug, Clone, Serialize)]
pub struct ExecutionSummary {
    pub bars: usize,
    pub first_ts: i64,
    pub last_ts: i64,
    pub segment: &'static str,
    /// Resolved market label: `equity_fno`, `mcx_non_agri` or `mcx_agri`.
    pub market: &'static str,
    pub slippage_bps: f64,
    pub close_at_end: bool,
    pub max_participation_pct: Option<f64>,
    /// `"auto"` or the pinned schedule id.
    pub cost_schedule: String,
    /// Schedule ids actually used by at least one fill, ordered by effective date.
    pub cost_schedules_used: Vec<String>,
    pub cost_overrides: CostOverrides,
    /// Total executed fills across all orders (one per partial fill).
    pub fills: usize,
}

#[derive(Debug, Clone, Serialize)]
pub struct ContractReport {
    pub expiry_ts: i64,
    pub lots: u32,
    pub lot_size: f64,
    pub lot_changes: Vec<LotChange>,
    /// True when an open position was settled at the expiry session close.
    pub expired_in_position: bool,
}

#[derive(Debug, Clone, Serialize)]
pub struct BacktestReport {
    pub version: &'static str,
    pub engine_version: &'static str,
    pub trades: Vec<Trade>,
    pub final_equity: f64,
    pub total_return_pct: f64,
    pub max_drawdown_pct: f64,
    /// Statutory + brokerage charges (fees/taxes) summed over every executed fill.
    pub total_costs: f64,
    pub cost_breakdown: CostBreakdown,
    /// Adverse price impact of slippage on every fill, in currency.
    pub slippage_cost: f64,
    /// `total_costs + slippage_cost`.
    pub total_friction: f64,
    /// (bar ts, mark-to-market equity at close)
    pub equity_curve: Vec<(i64, f64)>,
    pub warnings: Vec<String>,
    pub assumptions: Vec<String>,
    pub execution: ExecutionSummary,
    pub contract: Option<ContractReport>,
}

struct OpenPosition {
    entry_ts: i64,
    orig_qty: f64,
    open_qty: f64,
    entry_notional: f64,
    entry_cost: f64,
    entry_fills: u32,
    exit_notional: f64,
    exit_cost: f64,
    exit_fills: u32,
}

struct PendingEntry {
    remaining: f64,
}

struct Fill {
    exec: f64,
    leg: CostBreakdown,
    schedule: &'static CostSchedule,
    slippage_cost: f64,
}

struct ExecCtx<'a> {
    cfg: &'a BacktestConfig,
    slippage: f64,
}

impl ExecCtx<'_> {
    fn rates(&self, ts: i64) -> (&'static CostSchedule, crate::costs::CostConfig) {
        let sched = self
            .cfg
            .cost_schedule
            .unwrap_or_else(|| schedule_for(self.cfg.market, ts));
        (
            sched,
            apply_overrides(&sched.config, &self.cfg.cost_overrides),
        )
    }

    fn buy(&self, ts: i64, price: f64, qty: f64) -> Fill {
        let exec = price * (1.0 + self.slippage);
        let (sched, rates) = self.rates(ts);
        let leg = leg_cost(&rates, self.cfg.segment, Side::Buy, exec * qty);
        Fill {
            exec,
            leg,
            schedule: sched,
            slippage_cost: (exec - price) * qty,
        }
    }

    fn sell(&self, ts: i64, price: f64, qty: f64) -> Fill {
        let exec = price * (1.0 - self.slippage);
        let (sched, rates) = self.rates(ts);
        let leg = leg_cost(&rates, self.cfg.segment, Side::Sell, exec * qty);
        Fill {
            exec,
            leg,
            schedule: sched,
            slippage_cost: (price - exec) * qty,
        }
    }
}

fn ist_day(ts: i64) -> i64 {
    (ts + IST_OFFSET_SECS).div_euclid(86_400)
}

fn capacity(cfg: &BacktestConfig, bar: &Bar) -> f64 {
    match cfg.max_participation_pct {
        Some(p) => (bar.volume * p / 100.0).max(0.0),
        None => f64::INFINITY,
    }
}

fn record_schedule(used: &mut Vec<&'static CostSchedule>, s: &'static CostSchedule) {
    if !used.iter().any(|u| u.id == s.id) {
        used.push(s);
    }
}

fn finalize_position(pos: OpenPosition, ts: i64, trades: &mut Vec<Trade>) {
    let entry_price = pos.entry_notional / pos.orig_qty;
    let exit_price = pos.exit_notional / pos.orig_qty;
    let gross = pos.exit_notional - pos.entry_notional;
    let costs = pos.entry_cost + pos.exit_cost;
    trades.push(Trade {
        entry_ts: pos.entry_ts,
        entry_price,
        exit_ts: ts,
        exit_price,
        qty: pos.orig_qty,
        gross_pnl: gross,
        costs,
        entry_cost: pos.entry_cost,
        exit_cost: pos.exit_cost,
        fills: pos.entry_fills + pos.exit_fills,
        net_pnl: gross - costs,
    });
}

pub fn run(bars: &[Bar], strategy: &mut dyn Strategy, cfg: &BacktestConfig) -> BacktestReport {
    let ctx = ExecCtx {
        cfg,
        slippage: cfg.slippage_bps / 10_000.0,
    };
    let mut cash = cfg.initial_equity;
    let mut position: Option<OpenPosition> = None;
    let mut pending_entry: Option<PendingEntry> = None;
    let mut pending_exit = false;
    let mut trades: Vec<Trade> = Vec::new();
    let mut equity_curve: Vec<(i64, f64)> = Vec::with_capacity(bars.len());
    let mut breakdown = CostBreakdown::default();
    let mut slippage_cost = 0.0_f64;
    let mut schedules_used: Vec<&'static CostSchedule> = Vec::new();
    let mut total_fills = 0usize;
    let mut capped_fills = 0usize;
    let mut zero_capacity_bars = 0usize;
    let mut unfilled_at_end = 0.0_f64;
    let mut force_exit_capped = false;
    let mut expired_in_position = false;

    for i in 0..bars.len() {
        let bar = &bars[i];

        // 1a) Entry order: fill at this bar's open, capped by participation when set.
        if let Some(mut pe) = pending_entry.take() {
            let cap = capacity(cfg, bar);
            let fill_qty = pe.remaining.min(cap);
            let mut keep_pending = true;
            if fill_qty > 0.0 && fill_qty.is_finite() {
                let f = ctx.buy(bar.ts, bar.open, fill_qty);
                cash -= f.exec * fill_qty + f.leg.total();
                breakdown.add(&f.leg);
                slippage_cost += f.slippage_cost;
                record_schedule(&mut schedules_used, f.schedule);
                total_fills += 1;
                let pos = position.get_or_insert(OpenPosition {
                    entry_ts: bar.ts,
                    orig_qty: 0.0,
                    open_qty: 0.0,
                    entry_notional: 0.0,
                    entry_cost: 0.0,
                    entry_fills: 0,
                    exit_notional: 0.0,
                    exit_cost: 0.0,
                    exit_fills: 0,
                });
                pos.orig_qty += fill_qty;
                pos.open_qty += fill_qty;
                pos.entry_notional += f.exec * fill_qty;
                pos.entry_cost += f.leg.total();
                pos.entry_fills += 1;
                pe.remaining -= fill_qty;
                if pe.remaining > QTY_EPS {
                    capped_fills += 1;
                } else {
                    keep_pending = false;
                }
            } else {
                zero_capacity_bars += 1;
            }
            if keep_pending {
                pending_entry = Some(pe);
            }
        } else if pending_exit {
            // 1b) Exit order: fill at this bar's open, capped by participation when set.
            if let Some(mut pos) = position.take() {
                let cap = capacity(cfg, bar);
                let fill_qty = pos.open_qty.min(cap);
                if fill_qty > 0.0 && fill_qty.is_finite() {
                    let f = ctx.sell(bar.ts, bar.open, fill_qty);
                    cash += f.exec * fill_qty - f.leg.total();
                    breakdown.add(&f.leg);
                    slippage_cost += f.slippage_cost;
                    record_schedule(&mut schedules_used, f.schedule);
                    total_fills += 1;
                    pos.exit_notional += f.exec * fill_qty;
                    pos.exit_cost += f.leg.total();
                    pos.exit_fills += 1;
                    pos.open_qty -= fill_qty;
                    if pos.open_qty <= QTY_EPS {
                        pos.open_qty = 0.0;
                        finalize_position(pos, bar.ts, &mut trades);
                        pending_exit = false;
                    } else {
                        capped_fills += 1;
                        position = Some(pos);
                    }
                } else {
                    zero_capacity_bars += 1;
                    position = Some(pos);
                }
            } else {
                pending_exit = false;
            }
        }

        let is_last = i + 1 == bars.len();
        let expiry_settlement = cfg
            .contract
            .as_ref()
            .is_some_and(|c| ist_day(bar.ts) == ist_day(c.expiry_ts));

        // 2) Force-close at the final close (end of data or contract expiry day).
        if is_last && (cfg.close_at_end || expiry_settlement) {
            if let Some(pe) = pending_entry.take() {
                if pe.remaining > QTY_EPS {
                    unfilled_at_end += pe.remaining;
                }
            }
            if let Some(mut pos) = position.take() {
                let cap = capacity(cfg, bar);
                if pos.open_qty > cap + QTY_EPS && cap.is_finite() {
                    force_exit_capped = true;
                }
                let qty = pos.open_qty;
                let f = ctx.sell(bar.ts, bar.close, qty);
                cash += f.exec * qty - f.leg.total();
                breakdown.add(&f.leg);
                slippage_cost += f.slippage_cost;
                record_schedule(&mut schedules_used, f.schedule);
                total_fills += 1;
                pos.exit_notional += f.exec * qty;
                pos.exit_cost += f.leg.total();
                pos.exit_fills += 1;
                pos.open_qty = 0.0;
                finalize_position(pos, bar.ts, &mut trades);
                pending_exit = false;
                if expiry_settlement {
                    expired_in_position = true;
                }
            }
        }

        // 3) Mark to market at this bar's close.
        let equity = match &position {
            Some(pos) => cash + pos.open_qty * bar.close,
            None => cash,
        };
        equity_curve.push((bar.ts, equity));

        // 4) Ask the strategy for the next action (data up to bar i only).
        if !is_last {
            match strategy.on_bar(bars, i, position.is_some()) {
                Some(Order::EnterLong { qty }) => {
                    // Ignore new entries while a position is open or an entry is still filling.
                    if position.is_none()
                        && pending_entry.is_none()
                        && !pending_exit
                        && qty.is_finite()
                        && qty > 0.0
                    {
                        pending_entry = Some(PendingEntry { remaining: qty });
                    }
                }
                Some(Order::Exit) if position.is_some() && !pending_exit => {
                    pending_entry = None; // cancel any unfilled entry remainder
                    pending_exit = true;
                }
                _ => {}
            }
        }
    }

    if let Some(pe) = pending_entry.take() {
        if pe.remaining > QTY_EPS {
            unfilled_at_end += pe.remaining;
        }
    }

    // Schedules ordered by effective date for a stable report.
    let order_of = |id: &str| {
        COST_SCHEDULES
            .iter()
            .position(|s| s.id == id)
            .unwrap_or(usize::MAX)
    };
    schedules_used.sort_by_key(|s| order_of(s.id));

    let total_costs = breakdown.total();
    let total_friction = total_costs + slippage_cost;

    // ---- Warnings (bounded, deterministic) ----
    let mut warnings: Vec<String> = Vec::new();
    if cfg.max_participation_pct.is_some() {
        if capped_fills > 0 {
            warnings.push(format!(
                "liquidity cap truncated {capped_fills} fill(s); the unfilled remainder was carried to later bars"
            ));
        }
        if zero_capacity_bars > 0 {
            warnings.push(format!(
                "liquidity cap left a pending order unfilled on {zero_capacity_bars} bar(s) with insufficient volume"
            ));
        }
        if force_exit_capped {
            warnings.push(
                "forced exit at the final close exceeded the liquidity cap and was liquidated in full"
                    .to_string(),
            );
        }
        if unfilled_at_end > QTY_EPS {
            warnings.push(format!(
                "{} unit(s) of a pending entry order were left unfilled at the end of data",
                trim_float(unfilled_at_end)
            ));
        }
    }
    if expired_in_position {
        warnings.push("open position was settled at the contract expiry session close".to_string());
    }
    if let Some(c) = &cfg.contract {
        if !c.lot_changes.is_empty() {
            warnings.push(format!(
                "{} lot-size revision(s) applied to entries by effective timestamp",
                c.lot_changes.len()
            ));
        }
    }
    if cfg.cost_schedule.is_none() {
        if let Some(first) = bars.first() {
            let earliest = earliest_schedule(cfg.market);
            if first.ts < earliest.effective_from_ts {
                warnings.push(format!(
                    "bars start before the earliest cost schedule ({} effective {}); earlier rates are not modelled and the earliest schedule was applied",
                    earliest.id, earliest.effective_from
                ));
            }
        }
    }

    // ---- Assumptions ----
    let (fee_assumption, not_modelled_assumption) = match cfg.market {
        CostMarket::EquityFno => (
            "fees follow effective-dated NSE F&O schedules selected by fill timestamp unless a schedule is pinned",
            "STT on exercised options, IPFT charges and broker-specific brokerage slabs are not modelled",
        ),
        CostMarket::McxNonAgri => (
            "fees follow effective-dated MCX commodity schedules (non-agri: CTT on sell legs, MCX transaction charges on both sides, SEBI fee Rs 10 per crore) selected by fill timestamp unless a schedule is pinned",
            "CTT on exercised options, NSE Commodities rates, physical delivery and broker-specific brokerage slabs are not modelled",
        ),
        CostMarket::McxAgri => (
            "fees follow effective-dated MCX commodity schedules (agri: CTT exempt, MCX transaction charges on both sides, SEBI fee Rs 1 per crore) selected by fill timestamp unless a schedule is pinned",
            "agri options are assumed CTT-exempt like agri futures; NSE Commodities rates, physical delivery, state agri cesses and broker-specific brokerage slabs are not modelled",
        ),
    };
    let mut assumptions: Vec<String> = vec![
        "signals are evaluated at bar close and orders execute at the next bar open with adverse slippage".to_string(),
        "single long position only: fully cash funded, with no leverage, margin or short selling".to_string(),
        fee_assumption.to_string(),
        not_modelled_assumption.to_string(),
    ];
    match cfg.cost_schedule {
        Some(s) => assumptions.push(format!(
            "cost schedule pinned to {} (effective {}) for every fill",
            s.id, s.effective_from
        )),
        None => assumptions.push(
            "cost schedule selected per fill from the schedule in force at that bar timestamp"
                .to_string(),
        ),
    }
    if !cfg.cost_overrides.is_empty() {
        assumptions.push(
            "per-run cost overrides were applied on top of the selected schedule".to_string(),
        );
    }
    match cfg.max_participation_pct {
        Some(p) => {
            assumptions.push(format!(
                "each fill is capped at {}% of the bar's volume; unfilled quantity is carried to later bars at their open and each partial fill is billed as a separate order",
                trim_float(p)
            ));
            assumptions.push(
                "forced exits (end of data or expiry settlement) liquidate the full remaining quantity at the final close regardless of the liquidity cap"
                    .to_string(),
            );
        }
        None => assumptions.push(
            "no liquidity cap: orders are assumed to fill in full at the next bar open regardless of volume"
                .to_string(),
        ),
    }
    if cfg.contract.is_some() {
        assumptions.push(
            "contract lifecycle: entries are sized lots x lot_size, lot-size revisions apply from their effective timestamps, and an open position on expiry day settles at the expiry session close; rolling to the next expiry is not modelled"
                .to_string(),
        );
    }

    let final_equity = equity_curve
        .last()
        .map(|(_, e)| *e)
        .unwrap_or(cfg.initial_equity);
    let total_return_pct = if cfg.initial_equity > 0.0 {
        (final_equity / cfg.initial_equity - 1.0) * 100.0
    } else {
        0.0
    };
    let mut peak = cfg.initial_equity.max(
        equity_curve
            .first()
            .map(|(_, e)| *e)
            .unwrap_or(cfg.initial_equity),
    );
    let mut max_dd = 0.0_f64;
    for (_, equity) in &equity_curve {
        if *equity > peak {
            peak = *equity;
        }
        if peak > 0.0 {
            let dd = (peak - equity) / peak * 100.0;
            if dd > max_dd {
                max_dd = dd;
            }
        }
    }

    let execution = ExecutionSummary {
        bars: bars.len(),
        first_ts: bars.first().map(|b| b.ts).unwrap_or(0),
        last_ts: bars.last().map(|b| b.ts).unwrap_or(0),
        segment: match cfg.segment {
            Segment::Options => "options",
            Segment::Futures => "futures",
        },
        market: cfg.market.as_str(),
        slippage_bps: cfg.slippage_bps,
        close_at_end: cfg.close_at_end,
        max_participation_pct: cfg.max_participation_pct,
        cost_schedule: cfg
            .cost_schedule
            .map(|s| s.id.to_string())
            .unwrap_or_else(|| "auto".to_string()),
        cost_schedules_used: schedules_used.iter().map(|s| s.id.to_string()).collect(),
        cost_overrides: cfg.cost_overrides,
        fills: total_fills,
    };

    let contract = cfg.contract.as_ref().map(|c| ContractReport {
        expiry_ts: c.expiry_ts,
        lots: c.lots,
        lot_size: c.lot_size,
        lot_changes: c.lot_changes.clone(),
        expired_in_position,
    });

    BacktestReport {
        version: BACKTEST_VERSION,
        engine_version: env!("CARGO_PKG_VERSION"),
        trades,
        final_equity,
        total_return_pct,
        max_drawdown_pct: max_dd,
        total_costs,
        cost_breakdown: breakdown,
        slippage_cost,
        total_friction,
        equity_curve,
        warnings,
        assumptions,
        execution,
        contract,
    }
}

/// Format a float without trailing zeros for warning text.
fn trim_float(v: f64) -> String {
    let s = format!("{v:.6}");
    let s = s.trim_end_matches('0').trim_end_matches('.');
    s.to_string()
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::costs::find_schedule;

    fn bars_from_closes(closes: &[f64], open_of_next: bool) -> Vec<Bar> {
        closes
            .iter()
            .enumerate()
            .map(|(i, c)| {
                let open = if open_of_next {
                    if i == 0 {
                        *c
                    } else {
                        closes[i - 1]
                    }
                } else {
                    *c
                };
                Bar {
                    ts: 1_000 + i as i64 * 300,
                    open,
                    high: open.max(*c) + 1.0,
                    low: open.min(*c) - 1.0,
                    close: *c,
                    volume: 1000.0,
                }
            })
            .collect()
    }

    fn ts_bars(ts_list: &[i64], prices: &[f64], volume: f64) -> Vec<Bar> {
        ts_list
            .iter()
            .zip(prices.iter())
            .map(|(&ts, &p)| Bar {
                ts,
                open: p,
                high: p + 1.0,
                low: (p - 1.0).max(0.01),
                close: p,
                volume,
            })
            .collect()
    }

    /// Buys on the first bar, never sells on its own.
    struct BuyOnce;
    impl Strategy for BuyOnce {
        fn on_bar(&mut self, _: &[Bar], _: usize, in_position: bool) -> Option<Order> {
            if in_position {
                None
            } else {
                Some(Order::EnterLong { qty: 10.0 })
            }
        }
    }

    #[test]
    fn entry_executes_at_next_bar_open_no_lookahead() {
        let bars = bars_from_closes(&[100.0, 102.0, 105.0, 110.0], true);
        let cfg = BacktestConfig::default();
        let rep = run(&bars, &mut BuyOnce, &cfg);
        assert_eq!(rep.trades.len(), 1);
        let t = &rep.trades[0];
        // Signal emitted on bar 0 close; executed at bar 1 open (= bar 0 close = 100.0).
        assert_eq!(t.entry_ts, bars[1].ts);
        assert!((t.entry_price - bars[1].open).abs() < 1e-12);
        // Forced exit at final close.
        assert_eq!(t.exit_ts, bars[3].ts);
        assert!((t.exit_price - 110.0).abs() < 1e-12);
        // Gross P&L = (110 − 100) × 10 = 100.
        assert!((t.gross_pnl - 100.0).abs() < 1e-9);
        // Net = gross − costs; costs > 0.
        assert!(t.costs > 0.0);
        assert!((t.net_pnl - (t.gross_pnl - t.costs)).abs() < 1e-9);
        assert_eq!(t.fills, 2);
        assert!((t.entry_cost + t.exit_cost - t.costs).abs() < 1e-12);
        // Equity accounting: final = initial + net P&L.
        assert!((rep.final_equity - (cfg.initial_equity + t.net_pnl)).abs() < 1e-6);
        // Monotonic rising equity → no drawdown beyond the entry costs.
        assert!(rep.max_drawdown_pct >= 0.0 && rep.max_drawdown_pct < 1.0);
    }

    #[test]
    fn slippage_is_adverse_on_both_legs() {
        let bars = bars_from_closes(&[100.0, 100.0, 100.0], true);
        let cfg = BacktestConfig {
            slippage_bps: 10.0, // 0.10%
            ..Default::default()
        };
        let rep = run(&bars, &mut BuyOnce, &cfg);
        let t = &rep.trades[0];
        assert!((t.entry_price - 100.0 * 1.001).abs() < 1e-9);
        assert!((t.exit_price - 100.0 * 0.999).abs() < 1e-9);
        // Price move is zero, so net must be negative by costs + slippage.
        assert!(t.net_pnl < 0.0);
        // 10 units at 100: 0.1% on each side = 1.0 + 1.0.
        assert!((rep.slippage_cost - 2.0).abs() < 1e-9);
        assert!((rep.total_friction - (rep.total_costs + rep.slippage_cost)).abs() < 1e-12);
    }

    #[test]
    fn ignored_orders_while_in_position() {
        struct Spam;
        impl Strategy for Spam {
            fn on_bar(&mut self, _: &[Bar], _: usize, _: bool) -> Option<Order> {
                Some(Order::EnterLong { qty: 1.0 })
            }
        }
        let bars = bars_from_closes(&[10.0, 11.0, 12.0, 13.0, 14.0], true);
        let rep = run(&bars, &mut Spam, &BacktestConfig::default());
        assert_eq!(rep.trades.len(), 1);
    }

    #[test]
    fn exit_on_next_open_realises_trade() {
        struct BuyThenExit {
            entered: bool,
        }
        impl Strategy for BuyThenExit {
            fn on_bar(&mut self, _: &[Bar], idx: usize, in_position: bool) -> Option<Order> {
                if !self.entered {
                    self.entered = true;
                    return Some(Order::EnterLong { qty: 1.0 });
                }
                if in_position && idx >= 3 {
                    Some(Order::Exit)
                } else {
                    None
                }
            }
        }
        // opens: 100, 100, 102, 104, 108, 120; closes as listed.
        let bars = bars_from_closes(&[100.0, 102.0, 104.0, 108.0, 120.0, 90.0], true);
        let mut strat = BuyThenExit { entered: false };
        let rep = run(&bars, &mut strat, &BacktestConfig::default());
        assert_eq!(rep.trades.len(), 1);
        let t = &rep.trades[0];
        // Entered bar1 open (100). Exit signalled on bar3 close → executed bar4 open (= closes[3] = 108).
        assert!((t.entry_price - 100.0).abs() < 1e-9);
        assert_eq!(t.exit_ts, bars[4].ts);
        assert!((t.exit_price - 108.0).abs() < 1e-9);
        assert!((t.gross_pnl - 8.0).abs() < 1e-9);
        assert_eq!(t.fills, 2);
    }

    #[test]
    fn report_v2_fields_reconcile() {
        let bars = bars_from_closes(&[100.0, 102.0, 105.0, 110.0], true);
        let rep = run(&bars, &mut BuyOnce, &BacktestConfig::default());
        assert_eq!(rep.version, "backtest-v2");
        assert_eq!(rep.engine_version, env!("CARGO_PKG_VERSION"));
        assert!((rep.cost_breakdown.total() - rep.total_costs).abs() < 1e-9);
        assert!((rep.total_friction - (rep.total_costs + rep.slippage_cost)).abs() < 1e-9);
        assert!(rep.total_costs > 0.0);
        assert!(!rep.assumptions.is_empty());
        assert!(
            !rep.warnings.is_empty(),
            "bars before 2023-04 trigger an early-rate warning"
        );
        // ts 1000.. (1970) → earliest schedule in auto mode.
        assert_eq!(rep.execution.cost_schedule, "auto");
        assert_eq!(rep.execution.cost_schedules_used, vec!["nse-fno-2023-04"]);
        assert_eq!(rep.execution.fills, 2);
        assert_eq!(rep.execution.segment, "options");
        assert_eq!(rep.execution.market, "equity_fno");
        assert!(rep.contract.is_none());
    }

    #[test]
    fn mcx_market_prices_ctt_and_agri_exemption() {
        // 2026-04-27 IST session bars; buy_and_hold-style 10 units.
        let ts: Vec<i64> = (0..4).map(|i| 1_777_261_500 + i * 900).collect();
        let bars = ts_bars(&ts, &[6_000.0, 6_000.0, 6_050.0, 6_100.0], 100_000.0);

        let mut cfg = BacktestConfig {
            segment: Segment::Futures,
            market: CostMarket::McxNonAgri,
            ..Default::default()
        };
        let rep = run(&bars, &mut BuyOnce, &cfg);
        let t = &rep.trades[0];
        // Entry at bar1 open 6,000 (turnover 60,000); exit at bar3 close 6,100 (61,000).
        assert!((t.entry_price - 6_000.0).abs() < 1e-9 && (t.exit_price - 6_100.0).abs() < 1e-9);
        // Buy: 20 + txn 1.26 + stamp 1.20 + SEBI 0.06 + GST 3.8376 = 26.3576.
        assert!(
            (t.entry_cost - 26.3576).abs() < 1e-6,
            "entry {}",
            t.entry_cost
        );
        // Sell: 20 + CTT 6.10 + txn 1.281 + SEBI 0.061 + GST 3.84156 = 31.28356.
        assert!(
            (t.exit_cost - 31.28356).abs() < 1e-6,
            "exit {}",
            t.exit_cost
        );
        assert!((rep.cost_breakdown.stt - 6.1).abs() < 1e-6);
        assert!((rep.cost_breakdown.exchange_txn - 2.541).abs() < 1e-6);
        assert!(
            (rep.total_costs - 57.64116).abs() < 1e-6,
            "costs {}",
            rep.total_costs
        );
        assert_eq!(rep.execution.market, "mcx_non_agri");
        assert_eq!(rep.execution.segment, "futures");
        assert_eq!(rep.execution.cost_schedules_used, vec!["mcx-com-2026-04"]);
        assert!(
            rep.warnings.is_empty(),
            "no early-schedule warning: {:?}",
            rep.warnings
        );
        assert!(rep
            .assumptions
            .iter()
            .any(|a| a.contains("MCX commodity schedules (non-agri")));

        // Agri: CTT exempt and SEBI fee at ₹1 per crore.
        cfg.market = CostMarket::McxAgri;
        let rep_agri = run(&bars, &mut BuyOnce, &cfg);
        assert_eq!(rep_agri.cost_breakdown.stt, 0.0);
        assert_eq!(rep_agri.execution.market, "mcx_agri");
        assert_eq!(
            rep_agri.execution.cost_schedules_used,
            vec!["mcx-com-agri-2026-04"]
        );
        // Buy: 20 + 1.26 + 1.20 + 0.006 + GST 3.82788 = 26.29388.
        // Sell: 20 + 1.281 + 0.0061 + GST 3.831678 = 25.118778.
        assert!(
            (rep_agri.total_costs - 51.412658).abs() < 1e-6,
            "agri costs {}",
            rep_agri.total_costs
        );
        assert!(rep_agri
            .assumptions
            .iter()
            .any(|a| a.contains("agri: CTT exempt")));
    }

    #[test]
    fn mcx_bars_before_earliest_schedule_warn_and_use_earliest_mcx() {
        let bars = bars_from_closes(&[100.0, 100.0, 100.0], true);
        let cfg = BacktestConfig {
            segment: Segment::Futures,
            market: CostMarket::McxAgri,
            ..Default::default()
        };
        let rep = run(&bars, &mut BuyOnce, &cfg);
        assert_eq!(
            rep.execution.cost_schedules_used,
            vec!["mcx-com-agri-2026-04"]
        );
        assert!(
            rep.warnings
                .iter()
                .any(|w| w.contains("mcx-com-agri-2026-04") && w.contains("earliest cost schedule")),
            "warnings: {:?}",
            rep.warnings
        );
    }

    #[test]
    fn cost_schedule_auto_switches_mid_run_and_pins() {
        let apr26 = find_schedule("nse-fno-2026-04").unwrap().effective_from_ts;
        // Entry fills before 2026-04-01 IST, exit fills after it.
        let ts = [apr26 - 1_000, apr26 - 1, apr26, apr26 + 1];
        let bars = ts_bars(&ts, &[100.0, 100.0, 100.0, 100.0], 1_000.0);
        struct EnterThenExit {
            signaled: bool,
        }
        impl Strategy for EnterThenExit {
            fn on_bar(&mut self, _: &[Bar], idx: usize, _: bool) -> Option<Order> {
                if idx == 0 {
                    return Some(Order::EnterLong { qty: 10.0 });
                }
                if idx == 2 && !self.signaled {
                    self.signaled = true;
                    return Some(Order::Exit);
                }
                None
            }
        }
        let mut strat = EnterThenExit { signaled: false };
        let cfg = BacktestConfig {
            segment: Segment::Futures,
            ..Default::default()
        };
        let rep = run(&bars, &mut strat, &cfg);
        assert_eq!(rep.execution.cost_schedule, "auto");
        assert_eq!(
            rep.execution.cost_schedules_used,
            vec!["nse-fno-2026-03", "nse-fno-2026-04"]
        );
        let t = &rep.trades[0];
        assert_eq!(t.entry_ts, ts[1]);
        assert_eq!(t.exit_ts, ts[3]);
        // Entry on nse-fno-2026-03 (buy: txn 0.00183%, stamp 0.002%, SEBI 1e-6),
        // exit on nse-fno-2026-04 (sell: STT 0.05%, txn 0.00183%, SEBI 1e-6).
        let buy_turnover = 1000.0;
        let entry_gst = 0.18 * (20.0 + buy_turnover * 0.0000183 + buy_turnover * 0.000001);
        let exp_entry_cost = 20.0
            + buy_turnover * 0.0000183
            + buy_turnover * 0.00002
            + buy_turnover * 0.000001
            + entry_gst;
        let sell_turnover = 1000.0;
        let sell_gst = 0.18 * (20.0 + sell_turnover * 0.0000183 + sell_turnover * 0.000001);
        let exp_exit_cost = 20.0
            + sell_turnover * 0.0005
            + sell_turnover * 0.0000183
            + sell_turnover * 0.000001
            + sell_gst;
        assert!(
            (t.entry_cost - exp_entry_cost).abs() < 1e-9,
            "entry {}",
            t.entry_cost
        );
        assert!(
            (t.exit_cost - exp_exit_cost).abs() < 1e-9,
            "exit {}",
            t.exit_cost
        );
    }

    #[test]
    fn pinned_schedule_and_overrides_apply_to_every_fill() {
        let apr26 = find_schedule("nse-fno-2026-04").unwrap().effective_from_ts;
        let ts = [apr26 - 1_000, apr26 - 1, apr26, apr26 + 1];
        let bars = ts_bars(&ts, &[100.0, 100.0, 100.0, 100.0], 1_000.0);
        let cfg = BacktestConfig {
            cost_schedule: Some(find_schedule("nse-fno-2026-03").unwrap()),
            ..Default::default()
        };
        let rep = run(&bars, &mut BuyOnce, &cfg);
        assert_eq!(rep.execution.cost_schedule, "nse-fno-2026-03");
        assert_eq!(rep.execution.cost_schedules_used, vec!["nse-fno-2026-03"]);
        // All fills use the pinned schedule even though the exit is after its
        // effective window (where auto would switch to nse-fno-2026-04).
        let default_rep = run(&bars, &mut BuyOnce, &BacktestConfig::default());
        assert_eq!(
            default_rep.execution.cost_schedules_used,
            vec!["nse-fno-2026-03", "nse-fno-2026-04"]
        );
        // The pinned 2026-03 schedule charges lower exit STT (0.02% vs 0.05%).
        assert!(rep.total_costs < default_rep.total_costs);
        assert!((rep.cost_breakdown.stt - default_rep.cost_breakdown.stt).abs() > 0.0);

        let cheap = BacktestConfig {
            cost_overrides: CostOverrides {
                brokerage_per_order: Some(0.0),
                ..CostOverrides::default()
            },
            ..Default::default()
        };
        let cheap_rep = run(&bars, &mut BuyOnce, &cheap);
        assert_eq!(
            cheap_rep.execution.cost_overrides.brokerage_per_order,
            Some(0.0)
        );
        assert!((cheap_rep.cost_breakdown.brokerage).abs() < 1e-12);
        assert!(
            cheap_rep.total_costs < default_rep.total_costs,
            "zero brokerage must reduce costs"
        );
        assert!(cheap_rep
            .assumptions
            .iter()
            .any(|a| a.contains("overrides")));
    }

    #[test]
    fn liquidity_cap_splits_entry_and_bills_each_fill() {
        // Volume 100/bar, cap 5% → 5 units per bar. Entry of 10 units fills over 2 bars.
        let bars = bars_from_closes(&[100.0, 101.0, 102.0, 103.0, 104.0], true);
        let bars: Vec<Bar> = bars
            .into_iter()
            .map(|mut b| {
                b.volume = 100.0;
                b
            })
            .collect();
        let cfg = BacktestConfig {
            max_participation_pct: Some(5.0),
            ..Default::default()
        };
        let rep = run(&bars, &mut BuyOnce, &cfg);
        assert_eq!(rep.trades.len(), 1);
        let t = &rep.trades[0];
        // Entry: 5 units at bars[1].open (100) and 5 at bars[2].open (101) → VWAP 100.5.
        assert_eq!(t.qty, 10.0);
        assert!((t.entry_price - 100.5).abs() < 1e-9);
        assert_eq!(t.entry_ts, bars[1].ts);
        // Forced exit at the final close (104) is a single full fill even above the cap.
        assert_eq!(t.exit_ts, bars[4].ts);
        assert!((t.exit_price - 104.0).abs() < 1e-9);
        assert_eq!(t.fills, 3);
        assert_eq!(rep.execution.fills, 3);
        // Brokerage is charged per executed fill: 3 × ₹20.
        assert!((rep.cost_breakdown.brokerage - 60.0).abs() < 1e-9);
        assert!(rep.warnings.iter().any(|w| w.contains("truncated")));
        assert!(rep.warnings.iter().any(|w| w.contains("forced exit")));
        assert!(rep.assumptions.iter().any(|a| a.contains("liquidity cap")));
    }

    #[test]
    fn zero_volume_bar_carries_pending_order() {
        let ts = [1_000, 1_300, 1_600, 1_900];
        let mut bars = ts_bars(&ts, &[100.0, 100.0, 100.0, 100.0], 100.0);
        bars[1].volume = 0.0;
        let cfg = BacktestConfig {
            max_participation_pct: Some(10.0), // 10 units on normal bars, 0 on the zero-volume bar
            ..Default::default()
        };
        let rep = run(&bars, &mut BuyOnce, &cfg);
        let t = &rep.trades[0];
        assert_eq!(t.qty, 10.0);
        // Bar 1 could not fill → entry completes at bar 2's open.
        assert_eq!(t.entry_ts, ts[2]);
        assert!(rep
            .warnings
            .iter()
            .any(|w| w.contains("insufficient volume")));
    }

    #[test]
    fn liquidity_cap_splits_exit_across_bars() {
        let ts = [1_000, 1_300, 1_600, 1_900, 2_200, 2_500, 2_800];
        let closes = [100.0, 100.0, 100.0, 100.0, 100.0, 100.0, 100.0];
        let bars: Vec<Bar> = ts
            .iter()
            .zip(closes.iter())
            .map(|(&ts, &c)| Bar {
                ts,
                open: c,
                high: c + 1.0,
                low: c - 1.0,
                close: c,
                volume: 40.0, // cap 5% = 2 units per bar
            })
            .collect();
        struct EnterThenExitAt2;
        impl Strategy for EnterThenExitAt2 {
            fn on_bar(&mut self, _: &[Bar], idx: usize, in_position: bool) -> Option<Order> {
                if idx == 0 {
                    return Some(Order::EnterLong { qty: 6.0 });
                }
                if idx == 2 && in_position {
                    return Some(Order::Exit);
                }
                None
            }
        }
        let cfg = BacktestConfig {
            max_participation_pct: Some(5.0),
            ..Default::default()
        };
        // Entry 6 units: bar1 (2), bar2 (2), bar3 (2) → filled at bar3 open.
        // Exit signal at idx2 is ignored because position existed? At idx2 close, position
        // exists (4 units filled) → Exit cancels the remaining 2-unit entry and starts exiting.
        let rep = run(&bars, &mut EnterThenExitAt2, &cfg);
        assert_eq!(rep.trades.len(), 1);
        let t = &rep.trades[0];
        assert_eq!(
            t.qty, 4.0,
            "remaining entry remainder is cancelled on exit signal"
        );
        // Exit of 4 units: cap 2/bar → fills at bar3 open and bar4 open.
        assert_eq!(t.exit_ts, ts[4]);
        assert_eq!(t.exit_price, 100.0);
        assert_eq!(t.fills, 4); // entry 2 fills + exit 2 fills
        assert!(rep.warnings.iter().any(|w| w.contains("truncated")));
    }

    #[test]
    fn unfilled_entry_at_end_warns_and_keeps_cash() {
        let bars = bars_from_closes(&[100.0, 101.0, 102.0], true)
            .into_iter()
            .map(|mut b| {
                b.volume = 0.0;
                b
            })
            .collect::<Vec<_>>();
        let cfg = BacktestConfig {
            max_participation_pct: Some(5.0),
            ..Default::default()
        };
        let rep = run(&bars, &mut BuyOnce, &cfg);
        assert!(rep.trades.is_empty());
        assert_eq!(rep.final_equity, cfg.initial_equity);
        assert_eq!(rep.execution.fills, 0);
        assert!(rep
            .warnings
            .iter()
            .any(|w| w.contains("unfilled at the end")));
        assert!(rep
            .warnings
            .iter()
            .any(|w| w.contains("insufficient volume")));
    }

    #[test]
    fn contract_lots_and_expiry_settlement() {
        let bars = bars_from_closes(&[100.0, 102.0, 105.0, 110.0], true);
        let expiry_ts = bars.last().unwrap().ts;
        let cfg = BacktestConfig {
            close_at_end: false,
            contract: Some(ContractSpec {
                expiry_ts,
                lots: 2,
                lot_size: 50.0,
                lot_changes: vec![],
            }),
            ..Default::default()
        };
        validate_contract(&bars, cfg.contract.as_ref().unwrap()).unwrap();

        // Strategy ordering the contract quantity (2 lots × 50 = 100 units).
        let units = UnitsSpec::Lots {
            lots: cfg.contract.as_ref().unwrap().lots as f64,
            lot_size: cfg.contract.as_ref().unwrap().lot_size,
            changes: vec![],
        };
        struct BuyLots {
            units: UnitsSpec,
        }
        impl Strategy for BuyLots {
            fn on_bar(&mut self, bars: &[Bar], idx: usize, in_position: bool) -> Option<Order> {
                if idx == 0 && !in_position {
                    Some(Order::EnterLong {
                        qty: self.units.units_at(bars[idx].ts),
                    })
                } else {
                    None
                }
            }
        }
        let rep = run(&bars, &mut BuyLots { units }, &cfg);
        assert_eq!(rep.trades.len(), 1);
        let t = &rep.trades[0];
        assert_eq!(t.qty, 100.0);
        // close_at_end is false, but expiry-day settlement forces the close.
        assert_eq!(t.exit_ts, expiry_ts);
        let cr = rep.contract.as_ref().expect("contract report");
        assert_eq!(cr.lots, 2);
        assert_eq!(cr.lot_size, 50.0);
        assert_eq!(cr.expiry_ts, expiry_ts);
        assert!(cr.expired_in_position);
        assert!(rep
            .warnings
            .iter()
            .any(|w| w.contains("expiry session close")));
        assert!(rep
            .assumptions
            .iter()
            .any(|a| a.contains("contract lifecycle")));
    }

    #[test]
    fn units_spec_lot_changes_apply_by_timestamp() {
        let spec = UnitsSpec::Lots {
            lots: 1.0,
            lot_size: 50.0,
            changes: vec![
                LotChange {
                    from_ts: 2_000,
                    lot_size: 75.0,
                },
                LotChange {
                    from_ts: 3_000,
                    lot_size: 100.0,
                },
            ],
        };
        assert_eq!(spec.units_at(1_999), 50.0);
        assert_eq!(spec.units_at(2_000), 75.0);
        assert_eq!(spec.units_at(2_999), 75.0);
        assert_eq!(spec.units_at(3_000), 100.0);
        assert_eq!(UnitsSpec::Fixed(7.5).units_at(0), 7.5);
    }

    #[test]
    fn contract_lot_change_applies_to_second_entry() {
        // Bars at ts 1000..1600 step 100; lot change effective at bar 4.
        let ts: Vec<i64> = (0..7).map(|i| 1_000 + i * 100).collect();
        let prices = [100.0, 100.0, 100.0, 100.0, 100.0, 100.0, 100.0];
        let bars = ts_bars(&ts, &prices, 10_000.0);
        let units = UnitsSpec::Lots {
            lots: 1.0,
            lot_size: 50.0,
            changes: vec![LotChange {
                from_ts: ts[4],
                lot_size: 100.0,
            }],
        };
        struct TwoEntries {
            units: UnitsSpec,
        }
        impl Strategy for TwoEntries {
            fn on_bar(&mut self, bars: &[Bar], idx: usize, in_position: bool) -> Option<Order> {
                match idx {
                    0 => Some(Order::EnterLong {
                        qty: self.units.units_at(bars[idx].ts),
                    }),
                    2 if in_position => Some(Order::Exit),
                    4 if !in_position => Some(Order::EnterLong {
                        qty: self.units.units_at(bars[idx].ts),
                    }),
                    _ => None,
                }
            }
        }
        let mut strat = TwoEntries {
            units: units.clone(),
        };
        let cfg = BacktestConfig {
            contract: Some(ContractSpec {
                expiry_ts: ts[6],
                lots: 1,
                lot_size: 50.0,
                lot_changes: vec![LotChange {
                    from_ts: ts[4],
                    lot_size: 100.0,
                }],
            }),
            ..Default::default()
        };
        validate_contract(&bars, cfg.contract.as_ref().unwrap()).unwrap();
        let rep = run(&bars, &mut strat, &cfg);
        assert_eq!(rep.trades.len(), 2);
        assert_eq!(rep.trades[0].qty, 50.0);
        assert_eq!(rep.trades[1].qty, 100.0);
        assert!(rep.warnings.iter().any(|w| w.contains("lot-size revision")));
        let cr = rep.contract.unwrap();
        assert_eq!(cr.lot_changes.len(), 1);
        assert!(cr.expired_in_position);
    }

    #[test]
    fn validate_contract_rejects_bad_inputs() {
        let bars = bars_from_closes(&[100.0, 101.0], true);
        let last = bars.last().unwrap().ts;
        let ok = ContractSpec {
            expiry_ts: last,
            lots: 1,
            lot_size: 50.0,
            lot_changes: vec![],
        };
        assert!(validate_contract(&bars, &ok).is_ok());

        let bad = [
            (
                ContractSpec {
                    expiry_ts: 0,
                    ..ok.clone()
                },
                "expiry_ts",
            ),
            (
                ContractSpec {
                    lots: 0,
                    ..ok.clone()
                },
                "lots",
            ),
            (
                ContractSpec {
                    lots: MAX_CONTRACT_LOTS + 1,
                    ..ok.clone()
                },
                "lots",
            ),
            (
                ContractSpec {
                    lot_size: 0.0,
                    ..ok.clone()
                },
                "lot_size",
            ),
            (
                ContractSpec {
                    expiry_ts: last - 1,
                    ..ok.clone()
                },
                "beyond contract expiry",
            ),
            (
                ContractSpec {
                    lot_changes: vec![
                        LotChange {
                            from_ts: 1_200,
                            lot_size: 75.0,
                        },
                        LotChange {
                            from_ts: 1_100,
                            lot_size: 75.0,
                        },
                    ],
                    ..ok.clone()
                },
                "strictly increasing",
            ),
            (
                ContractSpec {
                    lot_changes: vec![LotChange {
                        from_ts: last + 1,
                        lot_size: 75.0,
                    }],
                    ..ok.clone()
                },
                "after contract expiry",
            ),
            (
                ContractSpec {
                    lot_changes: vec![LotChange {
                        from_ts: 1_000,
                        lot_size: -1.0,
                    }],
                    ..ok.clone()
                },
                "lot_changes",
            ),
        ];
        for (spec, needle) in bad {
            let err = validate_contract(&bars, &spec).expect_err("expected rejection");
            assert!(
                err.contains(needle),
                "error {err:?} should mention {needle:?}"
            );
        }
        // Lot change effective on the expiry instant itself is allowed.
        let edge = ContractSpec {
            lot_changes: vec![LotChange {
                from_ts: last,
                lot_size: 75.0,
            }],
            ..ok
        };
        assert!(validate_contract(&bars, &edge).is_ok());
    }
}
