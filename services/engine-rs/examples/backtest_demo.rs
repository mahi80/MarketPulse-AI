//! Demo: EMA-crossover backtest on synthetic NIFTY-like 5-minute bars,
//! using the full Indian F&O cost model and next-open execution.
//!
//! Run with: `cargo run --example backtest_demo`

use mp_engine::backtest::{run, BacktestConfig, Bar, Order, Strategy};
use mp_engine::costs::Segment;
use mp_engine::indicators::ema;

struct EmaCross {
    fast: usize,
    slow: usize,
    qty: f64,
}

impl Strategy for EmaCross {
    fn on_bar(&mut self, bars: &[Bar], idx: usize, in_position: bool) -> Option<Order> {
        if idx + 1 < self.slow {
            return None;
        }
        let closes: Vec<f64> = bars[..=idx].iter().map(|b| b.close).collect();
        let f = ema(&closes, self.fast);
        let s = ema(&closes, self.slow);
        let (f_now, s_now) = (f[idx]?, s[idx]?);
        let (f_prev, s_prev) = (f[idx - 1]?, s[idx - 1]?);
        let crossed_up = f_prev <= s_prev && f_now > s_now;
        let crossed_down = f_prev >= s_prev && f_now < s_now;
        if !in_position && crossed_up {
            Some(Order::EnterLong { qty: self.qty })
        } else if in_position && crossed_down {
            Some(Order::Exit)
        } else {
            None
        }
    }
}

fn synthetic_bars(n: usize) -> Vec<Bar> {
    // Deterministic regime-switching path: up-trend → pullback → up-trend → sell-off.
    let mut bars = Vec::with_capacity(n);
    let mut price = 23_000.0_f64;
    for i in 0..n {
        let drift = match i {
            0..=99 => 2.5,
            100..=139 => -3.0,
            140..=229 => 3.2,
            230..=269 => -4.5,
            _ => 1.0,
        };
        let wobble = (((i * 37) % 11) as f64 - 5.0) * 1.8;
        let open = price;
        let close = (open + drift + wobble).max(1.0);
        bars.push(Bar {
            ts: 1_767_000_000 + i as i64 * 300,
            open,
            high: open.max(close) + 4.0,
            low: open.min(close) - 4.0,
            close,
            volume: 10_000.0 + (i as f64 * 13.0) % 5_000.0,
        });
        price = close;
    }
    bars
}

fn main() {
    let bars = synthetic_bars(300);
    let mut strategy = EmaCross {
        fast: 9,
        slow: 21,
        qty: 75.0, // one NIFTY lot
    };
    let cfg = BacktestConfig {
        initial_equity: 200_000.0,
        qty: 75.0,
        slippage_bps: 1.0,         // 1 bp adverse slippage
        segment: Segment::Futures, // futures-style cost model for the index
        ..BacktestConfig::default()
    };

    let report = run(&bars, &mut strategy, &cfg);

    println!(
        "bars={} trades={} final_equity={:.2} return={:.2}% max_dd={:.2}% costs={:.2}",
        bars.len(),
        report.trades.len(),
        report.final_equity,
        report.total_return_pct,
        report.max_drawdown_pct,
        report.total_costs
    );
    for (i, t) in report.trades.iter().enumerate() {
        println!(
            "trade {i}: entry@{:.2} exit@{:.2} qty={:.0} gross={:.2} costs={:.2} net={:.2}",
            t.entry_price, t.exit_price, t.qty, t.gross_pnl, t.costs, t.net_pnl
        );
    }
}
