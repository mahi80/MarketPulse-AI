//! Walk-forward validation harness (Adaptive Regime Engine slow loop, Phase 2
//! foundation; see `architecture/ADAPTIVE_REGIME_ENGINE.md` §7.1 and §8).
//!
//! Rolling-origin protocol, fully deterministic:
//! 1. For each window, every candidate `(fast, slow)` EMA pair that fits the
//!    in-sample slice (`fast < slow <= train_bars`) is backtested on the training
//!    bars with the full Indian cost model ([`crate::backtest::run`]).
//! 2. The candidate with the highest post-cost final equity wins the window
//!    (ties break to the smaller `fast`, then the smaller `slow`).
//! 3. The winning parameters are evaluated once on the immediately following
//!    out-of-sample test bars, starting from the equity the previous test window
//!    ended with (compounding, non-overlapping windows advancing by `test_bars`).
//! 4. The out-of-sample test curves are stitched into one curve and summarised
//!    next to a full-series buy-and-hold benchmark for reference.
//!
//! Parameters are chosen using training data only; the test slice never feeds
//! selection. That is the minimum anti-overfitting gate for any playbook or
//! strategy proposal.

use crate::backtest::{run, BacktestConfig, BacktestReport, Bar, Order, Strategy, Trade};
use crate::costs::{CostMarket, CostOverrides, CostSchedule, Segment};
use serde::Serialize;

/// Pinned output version. Changing the protocol or metrics must bump this.
pub const WALKFORWARD_VERSION: &str = "walkforward-v2";

/// Upper bound on candidate combinations per window (fast_grid × slow_grid).
pub const MAX_CANDIDATES: usize = 2_500;

/// Default fast EMA grid when the caller does not supply one.
pub const DEFAULT_FAST_GRID: [usize; 4] = [3, 5, 8, 13];
/// Default slow EMA grid when the caller does not supply one.
pub const DEFAULT_SLOW_GRID: [usize; 3] = [13, 21, 34];

#[derive(Debug, Clone)]
pub struct WalkForwardConfig {
    /// Bars in each in-sample (training) window.
    pub train_bars: usize,
    /// Bars in each out-of-sample (test) window, evaluated right after training.
    pub test_bars: usize,
    pub fast_grid: Vec<usize>,
    pub slow_grid: Vec<usize>,
    pub qty: f64,
    pub initial_equity: f64,
    pub slippage_bps: f64,
    pub segment: Segment,
    /// Exchange/market whose cost schedules apply (equity F&O or MCX commodity).
    pub market: CostMarket,
    /// `None` = effective-dated schedule per fill; `Some` pins one schedule.
    pub cost_schedule: Option<&'static CostSchedule>,
    pub cost_overrides: CostOverrides,
    /// Optional per-fill participation cap (percent of bar volume); `None` = unlimited.
    pub max_participation_pct: Option<f64>,
}

/// Summary metrics for one backtest slice or an aggregate.
#[derive(Debug, Clone, PartialEq, Serialize)]
pub struct Metrics {
    pub trades: usize,
    pub final_equity: f64,
    pub total_return_pct: f64,
    pub max_drawdown_pct: f64,
    pub total_costs: f64,
    /// Fraction of trades with `net_pnl > 0`; `None` when there were no trades.
    pub win_rate: Option<f64>,
    /// Gross profits / gross losses on net P&L; `None` when there were no losing trades.
    pub profit_factor: Option<f64>,
}

#[derive(Debug, Clone, Serialize)]
pub struct WindowReport {
    pub index: usize,
    pub train_start_ts: i64,
    pub train_end_ts: i64,
    pub test_start_ts: i64,
    pub test_end_ts: i64,
    pub train_bars: usize,
    pub test_bars: usize,
    /// Winning (highest in-sample final equity) EMA parameters for this window.
    pub fast: usize,
    pub slow: usize,
    pub train: Metrics,
    pub test: Metrics,
}

#[derive(Debug, Clone, Serialize)]
pub struct WalkForwardReport {
    pub version: String,
    pub windows: Vec<WindowReport>,
    /// Aggregate out-of-sample result over the stitched test windows.
    pub oos: Metrics,
    /// Stitched out-of-sample equity curve: (bar ts, equity at close).
    pub oos_equity_curve: Vec<(i64, f64)>,
    /// Full-series buy-and-hold reference (includes training periods; for
    /// comparison only, not an out-of-sample result).
    pub benchmark: Metrics,
    pub oos_bars: usize,
    pub total_bars: usize,
    /// Valid `(fast, slow)` combinations tested in every window.
    pub candidates_per_window: usize,
}

/// EMA updated one close at a time. Identical to [`crate::indicators::ema`]:
/// seeded with the SMA of the first `period` values, then recursive smoothing.
struct IncrementalEma {
    period: usize,
    alpha: f64,
    count: usize,
    seed_sum: f64,
    value: Option<f64>,
}

impl IncrementalEma {
    fn new(period: usize) -> Self {
        Self {
            period,
            alpha: 2.0 / (period as f64 + 1.0),
            count: 0,
            seed_sum: 0.0,
            value: None,
        }
    }

    fn update(&mut self, x: f64) -> Option<f64> {
        self.count += 1;
        match self.value {
            Some(v) => {
                let next = self.alpha * x + (1.0 - self.alpha) * v;
                self.value = Some(next);
                Some(next)
            }
            None => {
                self.seed_sum += x;
                if self.count >= self.period {
                    // `count == period` is the seed; `count > period` cannot happen
                    // here because `value` is set once the seed is reached.
                    let seed = self.seed_sum / self.period as f64;
                    self.value = Some(seed);
                    Some(seed)
                } else {
                    None
                }
            }
        }
    }
}

/// Long-only EMA crossover evaluated incrementally (O(1) per bar) with exactly
/// the same signals as the sidecar's `ema_cross` strategy.
struct EmaCross {
    fast: IncrementalEma,
    slow: IncrementalEma,
    qty: f64,
    prev: Option<(f64, f64)>,
}

impl EmaCross {
    fn new(fast: usize, slow: usize, qty: f64) -> Self {
        Self {
            fast: IncrementalEma::new(fast),
            slow: IncrementalEma::new(slow),
            qty,
            prev: None,
        }
    }
}

impl Strategy for EmaCross {
    fn on_bar(&mut self, bars: &[Bar], idx: usize, in_position: bool) -> Option<Order> {
        let f_now = self.fast.update(bars[idx].close);
        let s_now = self.slow.update(bars[idx].close);
        let (Some(f_now), Some(s_now)) = (f_now, s_now) else {
            self.prev = None;
            return None;
        };
        let order = match self.prev {
            Some((f_prev, s_prev)) => {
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
            None => None,
        };
        self.prev = Some((f_now, s_now));
        order
    }
}

struct BuyAndHold {
    qty: f64,
    bought: bool,
}

impl Strategy for BuyAndHold {
    fn on_bar(&mut self, _bars: &[Bar], _idx: usize, in_position: bool) -> Option<Order> {
        if !self.bought && !in_position {
            self.bought = true;
            Some(Order::EnterLong { qty: self.qty })
        } else {
            None
        }
    }
}

fn base_config(cfg: &WalkForwardConfig, initial_equity: f64) -> BacktestConfig {
    BacktestConfig {
        initial_equity,
        qty: cfg.qty,
        slippage_bps: cfg.slippage_bps,
        segment: cfg.segment,
        market: cfg.market,
        cost_schedule: cfg.cost_schedule,
        cost_overrides: cfg.cost_overrides,
        close_at_end: true,
        max_participation_pct: cfg.max_participation_pct,
        contract: None,
    }
}

fn metrics_from(report: &BacktestReport) -> Metrics {
    let trades = report.trades.len();
    let wins = report.trades.iter().filter(|t| t.net_pnl > 0.0).count();
    let gross_profit: f64 = report
        .trades
        .iter()
        .filter(|t| t.net_pnl > 0.0)
        .map(|t| t.net_pnl)
        .sum();
    let gross_loss: f64 = report
        .trades
        .iter()
        .filter(|t| t.net_pnl < 0.0)
        .map(|t| -t.net_pnl)
        .sum();
    Metrics {
        trades,
        final_equity: report.final_equity,
        total_return_pct: report.total_return_pct,
        max_drawdown_pct: report.max_drawdown_pct,
        total_costs: report.total_costs,
        win_rate: if trades > 0 {
            Some(wins as f64 / trades as f64)
        } else {
            None
        },
        profit_factor: if gross_loss > 0.0 {
            Some(gross_profit / gross_loss)
        } else {
            None
        },
    }
}

fn aggregate_metrics(
    curve: &[(i64, f64)],
    trades: &[Trade],
    initial_equity: f64,
    total_costs: f64,
) -> Metrics {
    let final_equity = curve.last().map(|(_, e)| *e).unwrap_or(initial_equity);
    let total_return_pct = if initial_equity > 0.0 {
        (final_equity / initial_equity - 1.0) * 100.0
    } else {
        0.0
    };
    let mut peak = initial_equity;
    let mut max_dd = 0.0_f64;
    for (_, equity) in curve {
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
    let count = trades.len();
    let wins = trades.iter().filter(|t| t.net_pnl > 0.0).count();
    let gross_profit: f64 = trades
        .iter()
        .filter(|t| t.net_pnl > 0.0)
        .map(|t| t.net_pnl)
        .sum();
    let gross_loss: f64 = trades
        .iter()
        .filter(|t| t.net_pnl < 0.0)
        .map(|t| -t.net_pnl)
        .sum();
    Metrics {
        trades: count,
        final_equity,
        total_return_pct,
        max_drawdown_pct: max_dd,
        total_costs,
        win_rate: if count > 0 {
            Some(wins as f64 / count as f64)
        } else {
            None
        },
        profit_factor: if gross_loss > 0.0 {
            Some(gross_profit / gross_loss)
        } else {
            None
        },
    }
}

fn validate(bars: &[Bar], cfg: &WalkForwardConfig) -> Result<(), String> {
    if cfg.train_bars < 2 {
        return Err("walkforward.train_bars must be >= 2".into());
    }
    if cfg.test_bars < 2 {
        return Err("walkforward.test_bars must be >= 2".into());
    }
    if cfg.fast_grid.is_empty() {
        return Err("walkforward.fast_grid must not be empty".into());
    }
    if cfg.slow_grid.is_empty() {
        return Err("walkforward.slow_grid must not be empty".into());
    }
    if cfg.fast_grid.contains(&0) {
        return Err("walkforward.fast_grid entries must be >= 1".into());
    }
    if cfg.slow_grid.contains(&0) {
        return Err("walkforward.slow_grid entries must be >= 1".into());
    }
    let combos = cfg.fast_grid.len().saturating_mul(cfg.slow_grid.len());
    if combos > MAX_CANDIDATES {
        return Err(format!(
            "walkforward: at most {MAX_CANDIDATES} candidate combinations per window"
        ));
    }
    if !(cfg.qty.is_finite() && cfg.qty > 0.0) {
        return Err("walkforward.qty must be a positive number".into());
    }
    if !(cfg.initial_equity.is_finite() && cfg.initial_equity > 0.0) {
        return Err("walkforward.initial_equity must be a positive number".into());
    }
    if !(cfg.slippage_bps.is_finite() && (0.0..=1000.0).contains(&cfg.slippage_bps)) {
        return Err("walkforward.slippage_bps must be within 0..=1000".into());
    }
    if let Some(p) = cfg.max_participation_pct {
        if !(p.is_finite() && p > 0.0 && p <= 100.0) {
            return Err("walkforward.max_participation_pct must be within (0, 100]".into());
        }
    }
    let needed = cfg.train_bars + cfg.test_bars;
    if bars.len() < needed {
        return Err(format!(
            "walkforward: need at least train_bars + test_bars = {needed} bars (have {})",
            bars.len()
        ));
    }
    let candidates = valid_candidates(cfg);
    if candidates.is_empty() {
        return Err(format!(
            "walkforward: no candidate (fast < slow <= {}) fits train_bars",
            cfg.train_bars
        ));
    }
    Ok(())
}

fn valid_candidates(cfg: &WalkForwardConfig) -> Vec<(usize, usize)> {
    let mut out = Vec::new();
    for &f in &cfg.fast_grid {
        for &s in &cfg.slow_grid {
            if f >= 1 && s > f && s <= cfg.train_bars {
                out.push((f, s));
            }
        }
    }
    out
}

/// Runs rolling walk-forward validation and returns the out-of-sample report.
pub fn run_walkforward(bars: &[Bar], cfg: &WalkForwardConfig) -> Result<WalkForwardReport, String> {
    validate(bars, cfg)?;
    let candidates = valid_candidates(cfg);

    let mut windows: Vec<WindowReport> = Vec::new();
    let mut oos_curve: Vec<(i64, f64)> = Vec::new();
    let mut oos_trades: Vec<Trade> = Vec::new();
    let mut oos_costs = 0.0;
    let mut oos_equity = cfg.initial_equity;

    let mut start = 0usize;
    while start + cfg.train_bars + cfg.test_bars <= bars.len() {
        let train = &bars[start..start + cfg.train_bars];
        let test_start = start + cfg.train_bars;
        let test = &bars[test_start..test_start + cfg.test_bars];

        // 1) Select parameters on the training slice only.
        let train_cfg = base_config(cfg, cfg.initial_equity);
        let mut best: Option<(usize, usize, f64, BacktestReport)> = None;
        for &(f, s) in &candidates {
            let mut strat = EmaCross::new(f, s, cfg.qty);
            let rep = run(train, &mut strat, &train_cfg);
            let score = rep.final_equity;
            let better = match &best {
                None => true,
                Some((bf, bs, bscore, _)) => {
                    if score > *bscore {
                        true
                    } else if (score - *bscore).abs() <= 1e-12 {
                        (f, s) < (*bf, *bs)
                    } else {
                        false
                    }
                }
            };
            if better {
                best = Some((f, s, score, rep));
            }
        }
        let (fast, slow, _, train_rep) =
            best.ok_or_else(|| "walkforward: no candidate produced a training result".to_string())?;

        // 2) Evaluate the winner once on the untouched out-of-sample slice,
        //    compounding from the equity the previous test window closed at.
        let test_cfg = base_config(cfg, oos_equity);
        let mut test_strat = EmaCross::new(fast, slow, cfg.qty);
        let test_rep = run(test, &mut test_strat, &test_cfg);

        oos_equity = test_rep.final_equity;
        oos_curve.extend(test_rep.equity_curve.iter().copied());
        oos_costs += test_rep.total_costs;
        oos_trades.extend(test_rep.trades.iter().cloned());

        windows.push(WindowReport {
            index: windows.len(),
            train_start_ts: train[0].ts,
            train_end_ts: train[train.len() - 1].ts,
            test_start_ts: test[0].ts,
            test_end_ts: test[test.len() - 1].ts,
            train_bars: train.len(),
            test_bars: test.len(),
            fast,
            slow,
            train: metrics_from(&train_rep),
            test: metrics_from(&test_rep),
        });

        start += cfg.test_bars;
    }

    // Full-series buy-and-hold reference (not out-of-sample).
    let full_cfg = base_config(cfg, cfg.initial_equity);
    let mut hold = BuyAndHold {
        qty: cfg.qty,
        bought: false,
    };
    let benchmark_rep = run(bars, &mut hold, &full_cfg);

    let oos = aggregate_metrics(&oos_curve, &oos_trades, cfg.initial_equity, oos_costs);

    Ok(WalkForwardReport {
        version: WALKFORWARD_VERSION.to_string(),
        oos_bars: oos_curve.len(),
        total_bars: bars.len(),
        candidates_per_window: candidates.len(),
        windows,
        oos,
        oos_equity_curve: oos_curve,
        benchmark: metrics_from(&benchmark_rep),
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::indicators::ema;

    fn bar(ts: i64, close: f64) -> Bar {
        Bar {
            ts,
            open: close,
            high: close + 1.0,
            low: close - 1.0,
            close,
            volume: 1000.0,
        }
    }

    /// Oscillating series with an upward drift; fast/slow EMAs cross repeatedly.
    fn wavy(n: usize) -> Vec<Bar> {
        (0..n)
            .map(|i| {
                let i = i as f64;
                let close = 100.0 + 5.0 * (i * 0.45).sin() + i * 0.05;
                bar(1_000 + (i as i64) * 300, close)
            })
            .collect()
    }

    fn cfg(train: usize, test: usize, fast: Vec<usize>, slow: Vec<usize>) -> WalkForwardConfig {
        WalkForwardConfig {
            train_bars: train,
            test_bars: test,
            fast_grid: fast,
            slow_grid: slow,
            qty: 10.0,
            initial_equity: 100_000.0,
            slippage_bps: 1.0,
            segment: Segment::Futures,
            market: CostMarket::EquityFno,
            cost_schedule: None,
            cost_overrides: CostOverrides::default(),
            max_participation_pct: None,
        }
    }

    /// Independent reference strategy, same signal logic as the sidecar's
    /// `ema_cross` (recomputes full EMA arrays with `indicators::ema`).
    struct RefEmaCross {
        fast: usize,
        slow: usize,
        qty: f64,
    }

    impl Strategy for RefEmaCross {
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

    #[test]
    fn rejects_invalid_config() {
        let bars = wavy(60);
        let base = cfg(30, 10, vec![3, 5], vec![8, 13]);
        let cases: Vec<(&str, WalkForwardConfig, Vec<Bar>)> = vec![
            (
                "train<2",
                WalkForwardConfig {
                    train_bars: 1,
                    ..base.clone()
                },
                bars.clone(),
            ),
            (
                "test<2",
                WalkForwardConfig {
                    test_bars: 1,
                    ..base.clone()
                },
                bars.clone(),
            ),
            (
                "empty fast",
                WalkForwardConfig {
                    fast_grid: vec![],
                    ..base.clone()
                },
                bars.clone(),
            ),
            (
                "empty slow",
                WalkForwardConfig {
                    slow_grid: vec![],
                    ..base.clone()
                },
                bars.clone(),
            ),
            (
                "zero fast",
                WalkForwardConfig {
                    fast_grid: vec![0, 3],
                    ..base.clone()
                },
                bars.clone(),
            ),
            ("too few bars", base.clone(), bars[..39].to_vec()),
            (
                "no valid pair",
                WalkForwardConfig {
                    slow_grid: vec![40, 50],
                    ..base.clone()
                },
                bars.clone(),
            ),
            (
                "zero qty",
                WalkForwardConfig {
                    qty: 0.0,
                    ..base.clone()
                },
                bars.clone(),
            ),
            (
                "bad slippage",
                WalkForwardConfig {
                    slippage_bps: 5000.0,
                    ..base.clone()
                },
                bars.clone(),
            ),
            (
                "zero equity",
                WalkForwardConfig {
                    initial_equity: 0.0,
                    ..base.clone()
                },
                bars.clone(),
            ),
            (
                "bad participation",
                WalkForwardConfig {
                    max_participation_pct: Some(0.0),
                    ..base.clone()
                },
                bars.clone(),
            ),
            (
                "participation > 100",
                WalkForwardConfig {
                    max_participation_pct: Some(150.0),
                    ..base.clone()
                },
                bars.clone(),
            ),
        ];
        for (name, c, b) in cases {
            if let Err(e) = run_walkforward(&b, &c) {
                assert!(!e.is_empty(), "{name}: empty error");
            } else {
                panic!("{name}: expected an error");
            }
        }
        // Too many combinations.
        let wide = cfg(30, 10, (1..=60).collect(), (1..=60).collect());
        assert!(run_walkforward(&bars, &wide)
            .unwrap_err()
            .contains("candidate"));
    }

    #[test]
    fn windows_roll_non_overlapping_and_align_to_bars() {
        let bars = wavy(80);
        let rep = run_walkforward(&bars, &cfg(30, 10, vec![3], vec![8])).unwrap();
        assert_eq!(rep.version, "walkforward-v2");
        // Floors: start at 0, advance 10 while start+40 <= 80 → starts 0,10,20,30,40.
        assert_eq!(rep.windows.len(), 5);
        assert_eq!(rep.oos_bars, 50);
        assert_eq!(rep.oos_equity_curve.len(), 50);
        assert_eq!(rep.total_bars, 80);
        assert_eq!(rep.candidates_per_window, 1);
        for (k, w) in rep.windows.iter().enumerate() {
            let start = k * 10;
            assert_eq!(w.index, k);
            assert_eq!(w.train_start_ts, bars[start].ts);
            assert_eq!(w.train_end_ts, bars[start + 29].ts);
            assert_eq!(w.test_start_ts, bars[start + 30].ts);
            assert_eq!(w.test_end_ts, bars[start + 39].ts);
            assert_eq!(w.fast, 3);
            assert_eq!(w.slow, 8);
            assert_eq!(w.train_bars, 30);
            assert_eq!(w.test_bars, 10);
        }
        // The stitched OOS curve is exactly the concatenation of the test windows.
        let stitched_ts: Vec<i64> = rep.oos_equity_curve.iter().map(|(ts, _)| *ts).collect();
        let expected: Vec<i64> = bars[30..80].iter().map(|b| b.ts).collect();
        assert_eq!(stitched_ts, expected);
        // Aggregate OOS final equity equals the last stitched point.
        assert_eq!(rep.oos.final_equity, rep.oos_equity_curve.last().unwrap().1);
        // Window equity chains: each test window starts from the previous close.
        assert!(
            (rep.windows[1].test.final_equity / rep.windows[0].test.final_equity
                - (1.0 + rep.windows[1].test.total_return_pct / 100.0))
                .abs()
                < 1e-9
        );
    }

    #[test]
    fn selects_highest_train_equity_with_deterministic_tiebreak() {
        let bars = wavy(90);
        let c = cfg(30, 20, vec![2, 3, 5], vec![8, 13]);
        let rep = run_walkforward(&bars, &c).unwrap();
        assert_eq!(rep.candidates_per_window, 6);

        // Brute-force oracle using the independent reference strategy.
        let train = &bars[0..30];
        let mut best: Option<(usize, usize, f64)> = None;
        for f in [2usize, 3, 5] {
            for s in [8usize, 13] {
                let bt = base_config(&c, c.initial_equity);
                let mut strat = RefEmaCross {
                    fast: f,
                    slow: s,
                    qty: c.qty,
                };
                let r = run(train, &mut strat, &bt);
                let better = match best {
                    None => true,
                    Some((bf, bs, bscore)) => {
                        r.final_equity > bscore
                            || ((r.final_equity - bscore).abs() <= 1e-12 && (f, s) < (bf, bs))
                    }
                };
                if better {
                    best = Some((f, s, r.final_equity));
                }
            }
        }
        let (bf, bs, bscore) = best.unwrap();
        let w0 = &rep.windows[0];
        assert_eq!((w0.fast, w0.slow), (bf, bs), "selection must match oracle");
        assert!((w0.train.final_equity - bscore).abs() < 1e-9);
        assert!(
            (w0.test.final_equity - rep.oos.final_equity).abs() < 1e-9 || rep.windows.len() > 1
        );
    }

    #[test]
    fn test_window_equals_manual_backtest_with_reference_strategy() {
        let bars = wavy(70);
        let c = cfg(30, 20, vec![3], vec![8]);
        let rep = run_walkforward(&bars, &c).unwrap();
        assert_eq!(rep.windows.len(), 2);

        // Manual out-of-sample run for window 0 using the reference implementation.
        let bt0 = base_config(&c, c.initial_equity);
        let mut s0 = RefEmaCross {
            fast: 3,
            slow: 8,
            qty: c.qty,
        };
        let r0 = run(&bars[30..50], &mut s0, &bt0);
        let w0 = &rep.windows[0];
        assert_eq!(w0.test.trades, r0.trades.len());
        assert!((w0.test.final_equity - r0.final_equity).abs() < 1e-6);
        assert!((w0.test.total_return_pct - r0.total_return_pct).abs() < 1e-9);
        assert!((w0.test.max_drawdown_pct - r0.max_drawdown_pct).abs() < 1e-9);
        assert!((w0.test.total_costs - r0.total_costs).abs() < 1e-6);

        // Window 1 starts from window 0's ending equity (compounding).
        let mut s1 = RefEmaCross {
            fast: 3,
            slow: 8,
            qty: c.qty,
        };
        let bt1 = base_config(&c, r0.final_equity);
        let r1 = run(&bars[50..70], &mut s1, &bt1);
        let w1 = &rep.windows[1];
        assert!((w1.test.final_equity - r1.final_equity).abs() < 1e-6);
        assert!((rep.oos.final_equity - r1.final_equity).abs() < 1e-6);
        assert_eq!(rep.oos.trades, r0.trades.len() + r1.trades.len());
        assert!((rep.oos.total_costs - (r0.total_costs + r1.total_costs)).abs() < 1e-6);

        // Benchmark is a plain buy-and-hold over the full series.
        struct Hold {
            qty: f64,
            bought: bool,
        }
        impl Strategy for Hold {
            fn on_bar(&mut self, _: &[Bar], _: usize, in_position: bool) -> Option<Order> {
                if !self.bought && !in_position {
                    self.bought = true;
                    Some(Order::EnterLong { qty: self.qty })
                } else {
                    None
                }
            }
        }
        let mut hold = Hold {
            qty: c.qty,
            bought: false,
        };
        let full = base_config(&c, c.initial_equity);
        let rb = run(&bars, &mut hold, &full);
        assert_eq!(rep.benchmark.trades, 1);
        assert!((rep.benchmark.final_equity - rb.final_equity).abs() < 1e-6);
        assert!((rep.benchmark.total_return_pct - rb.total_return_pct).abs() < 1e-9);
    }

    #[test]
    fn candidates_too_long_for_train_are_skipped() {
        let bars = wavy(60);
        // slow 25 fits train 20? No: 25 > 20 → only slow 8 is a valid candidate.
        let c = cfg(20, 10, vec![3], vec![8, 25]);
        let rep = run_walkforward(&bars, &c).unwrap();
        assert_eq!(rep.candidates_per_window, 1);
        for w in &rep.windows {
            assert_eq!((w.fast, w.slow), (3, 8));
        }
    }

    #[test]
    fn output_is_deterministic_across_runs() {
        let bars = wavy(100);
        let c = cfg(40, 15, vec![2, 3, 5, 8], vec![8, 13, 21]);
        let a = run_walkforward(&bars, &c).unwrap();
        let b = run_walkforward(&bars, &c).unwrap();
        assert_eq!(
            serde_json::to_string(&a).unwrap(),
            serde_json::to_string(&b).unwrap()
        );
        assert!(a.candidates_per_window >= 1);
    }

    #[test]
    fn cost_and_liquidity_settings_flow_into_windows() {
        use crate::costs::find_schedule;
        let bars = wavy(80);
        let base = cfg(30, 10, vec![3], vec![8]);
        let base_rep = run_walkforward(&bars, &base).unwrap();

        // Pinned to the latest schedule even though the synthetic bars are dated 1970:
        // higher STT/exchange charges must raise reported costs.
        let pinned = WalkForwardConfig {
            cost_schedule: Some(find_schedule("nse-fno-2026-04").unwrap()),
            ..base.clone()
        };
        let pinned_rep = run_walkforward(&bars, &pinned).unwrap();
        assert!(pinned_rep.benchmark.total_costs > base_rep.benchmark.total_costs);
        // Out-of-sample windows may have no trades at all; when they do, the
        // pinned schedule can only cost more (higher STT) than the 2023 schedule.
        assert!(pinned_rep.oos.total_costs >= base_rep.oos.total_costs);

        // Zero brokerage override removes the flat per-order fee on every fill.
        let free = WalkForwardConfig {
            cost_overrides: CostOverrides {
                brokerage_per_order: Some(0.0),
                ..CostOverrides::default()
            },
            ..base.clone()
        };
        let free_rep = run_walkforward(&bars, &free).unwrap();
        assert!(free_rep.benchmark.total_costs < base_rep.benchmark.total_costs);

        // A tight participation cap splits fills across bars, incurring extra brokerage:
        // 0.5% of volume 1000 = 5 units per bar → the 10-unit entry needs 2 fills.
        let capped = WalkForwardConfig {
            max_participation_pct: Some(0.5),
            ..base.clone()
        };
        let capped_rep = run_walkforward(&bars, &capped).unwrap();
        assert!(capped_rep.benchmark.trades == 1);
        assert!(capped_rep.benchmark.total_costs > base_rep.benchmark.total_costs);

        // The market flows into every window: on 1970 bars equity falls back to
        // nse-fno-2023-04 (txn 0.0019%) while MCX non-agri charges 0.0021% txn
        // with the same 0.01% sell-side CTT, so MCX costs strictly more here.
        let mcx = WalkForwardConfig {
            market: CostMarket::McxNonAgri,
            ..base.clone()
        };
        let mcx_rep = run_walkforward(&bars, &mcx).unwrap();
        assert!(
            mcx_rep.benchmark.total_costs > base_rep.benchmark.total_costs,
            "mcx {} vs equity {}",
            mcx_rep.benchmark.total_costs,
            base_rep.benchmark.total_costs
        );
    }

    #[test]
    fn win_rate_and_profit_factor_are_well_defined() {
        // Strictly rising prices: every trade (if any) wins; no losses → profit_factor None.
        let bars: Vec<Bar> = (0..20)
            .map(|i| bar(1_000 + i * 300, 100.0 + i as f64))
            .collect();
        let c = cfg(10, 10, vec![2], vec![4]);
        let rep = run_walkforward(&bars, &c).unwrap();
        assert_eq!(rep.benchmark.trades, 1);
        assert_eq!(rep.benchmark.win_rate, Some(1.0));
        assert_eq!(rep.benchmark.profit_factor, None);
        match rep.oos.win_rate {
            Some(r) => assert!((0.0..=1.0).contains(&r)),
            None => assert_eq!(rep.oos.trades, 0),
        }
    }
}
