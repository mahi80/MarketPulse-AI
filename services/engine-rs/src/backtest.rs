//! Event-driven bar backtester.
//!
//! Semantics (no look-ahead):
//! - `Strategy::on_bar` is called after bar `i` closes with all bars up to and including `i`.
//! - Any order it returns is executed at the **open of bar `i + 1`**, with adverse
//!   slippage in basis points.
//! - Every leg is charged through the Indian F&O cost model ([`crate::costs`]).
//! - An open position at the end of data is force-closed at the final close when
//!   `close_at_end` is enabled.

use crate::costs::{leg_cost, CostConfig, Segment, Side};
use serde::{Deserialize, Serialize};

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

#[derive(Debug, Clone)]
pub struct BacktestConfig {
    pub initial_equity: f64,
    /// Default quantity used when the strategy does not specify one.
    pub qty: f64,
    /// Adverse slippage applied to every fill, in basis points (1 bp = 0.01%).
    pub slippage_bps: f64,
    pub segment: Segment,
    pub costs: CostConfig,
    /// Force-close any open position at the final bar's close.
    pub close_at_end: bool,
}

impl Default for BacktestConfig {
    fn default() -> Self {
        Self {
            initial_equity: 100_000.0,
            qty: 1.0,
            slippage_bps: 0.0,
            segment: Segment::Options,
            costs: CostConfig::default(),
            close_at_end: true,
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
    pub net_pnl: f64,
}

#[derive(Debug, Clone, Serialize)]
pub struct BacktestReport {
    pub trades: Vec<Trade>,
    pub final_equity: f64,
    pub total_return_pct: f64,
    pub max_drawdown_pct: f64,
    pub total_costs: f64,
    /// (bar ts, mark-to-market equity at close)
    pub equity_curve: Vec<(i64, f64)>,
}

struct OpenPosition {
    entry_ts: i64,
    entry_price: f64,
    qty: f64,
    entry_cost: f64,
}

struct ExecCtx<'a> {
    cfg: &'a BacktestConfig,
    slippage: f64,
}

impl ExecCtx<'_> {
    fn buy(&self, price: f64, qty: f64) -> (f64, f64) {
        let exec = price * (1.0 + self.slippage);
        let cost = leg_cost(&self.cfg.costs, self.cfg.segment, Side::Buy, exec * qty).total();
        (exec, cost)
    }
    fn sell(&self, price: f64, qty: f64) -> (f64, f64) {
        let exec = price * (1.0 - self.slippage);
        let cost = leg_cost(&self.cfg.costs, self.cfg.segment, Side::Sell, exec * qty).total();
        (exec, cost)
    }
}

fn close_position(pos: OpenPosition, ts: i64, fill_price: f64, sell_cost: f64, trades: &mut Vec<Trade>) -> f64 {
    let gross = (fill_price - pos.entry_price) * pos.qty;
    let costs = pos.entry_cost + sell_cost;
    trades.push(Trade {
        entry_ts: pos.entry_ts,
        entry_price: pos.entry_price,
        exit_ts: ts,
        exit_price: fill_price,
        qty: pos.qty,
        gross_pnl: gross,
        costs,
        net_pnl: gross - costs,
    });
    gross - costs
}

pub fn run(
    bars: &[Bar],
    strategy: &mut dyn Strategy,
    cfg: &BacktestConfig,
) -> BacktestReport {
    let ctx = ExecCtx {
        cfg,
        slippage: cfg.slippage_bps / 10_000.0,
    };
    let mut cash = cfg.initial_equity;
    let mut position: Option<OpenPosition> = None;
    let mut pending: Option<Order> = None;
    let mut trades: Vec<Trade> = Vec::new();
    let mut equity_curve: Vec<(i64, f64)> = Vec::with_capacity(bars.len());
    let mut total_costs = 0.0;

    for i in 0..bars.len() {
        let bar = &bars[i];

        // 1) Execute the order decided on the previous bar's close at this bar's open.
        if let Some(order) = pending.take() {
            match order {
                Order::EnterLong { qty } if position.is_none() && qty > 0.0 => {
                    let (exec, cost) = ctx.buy(bar.open, qty);
                    cash -= exec * qty + cost;
                    total_costs += cost;
                    position = Some(OpenPosition {
                        entry_ts: bar.ts,
                        entry_price: exec,
                        qty,
                        entry_cost: cost,
                    });
                }
                Order::Exit if position.is_some() => {
                    let pos = position.take().expect("checked above");
                    let (exec, cost) = ctx.sell(bar.open, pos.qty);
                    cash += exec * pos.qty - cost;
                    total_costs += cost;
                    close_position(pos, bar.ts, exec, cost, &mut trades);
                }
                _ => {} // ignored: invalid action for current state
            }
        }

        let is_last = i + 1 == bars.len();

        // 2) Force-close at the final close so floating P&L becomes realised.
        if is_last && cfg.close_at_end {
            if let Some(pos) = position.take() {
                let (exec, cost) = ctx.sell(bar.close, pos.qty);
                cash += exec * pos.qty - cost;
                total_costs += cost;
                close_position(pos, bar.ts, exec, cost, &mut trades);
            }
        }

        // 3) Mark to market at this bar's close.
        let equity = match &position {
            Some(pos) => cash + pos.qty * bar.close,
            None => cash,
        };
        equity_curve.push((bar.ts, equity));

        // 4) Ask the strategy for the next action (data up to bar i only).
        if !is_last {
            pending = strategy.on_bar(bars, i, position.is_some());
        }
    }

    let final_equity = equity_curve.last().map(|(_, e)| *e).unwrap_or(cfg.initial_equity);
    let total_return_pct = if cfg.initial_equity > 0.0 {
        (final_equity / cfg.initial_equity - 1.0) * 100.0
    } else {
        0.0
    };
    let mut peak = cfg.initial_equity.max(equity_curve.first().map(|(_, e)| *e).unwrap_or(cfg.initial_equity));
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

    BacktestReport {
        trades,
        final_equity,
        total_return_pct,
        max_drawdown_pct: max_dd,
        total_costs,
        equity_curve,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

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
        // Equity accounting: final = initial + net P&L.
        assert!((rep.final_equity - (cfg.initial_equity + t.net_pnl)).abs() < 1e-6);
        // Monotonic rising equity → no drawdown beyond the entry costs.
        assert!(rep.max_drawdown_pct >= 0.0 && rep.max_drawdown_pct < 1.0);
    }

    #[test]
    fn slippage_is_adverse_on_both_legs() {
        let bars = bars_from_closes(&[100.0, 100.0, 100.0], true);
        let mut cfg = BacktestConfig::default();
        cfg.slippage_bps = 10.0; // 0.10%
        let rep = run(&bars, &mut BuyOnce, &cfg);
        let t = &rep.trades[0];
        assert!((t.entry_price - 100.0 * 1.001).abs() < 1e-9);
        assert!((t.exit_price - 100.0 * 0.999).abs() < 1e-9);
        // Price move is zero, so net must be negative by costs + slippage.
        assert!(t.net_pnl < 0.0);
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
    }
}
