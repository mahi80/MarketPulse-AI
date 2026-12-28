//! Deterministic market-regime classifier — Phase 1 MVP of the Adaptive Regime Engine
//! (`architecture/ADAPTIVE_REGIME_ENGINE.md` §4, §8, §12).
//!
//! A regime is a vector of dimensions, not a single label. Every dimension carries a
//! state, a confidence in `[0, 1]` and the evidence used. The classifier is pure and
//! deterministic given bars, configuration and [`REGIME_VERSION`] — no LLM, no I/O.
//!
//! Rules implemented here:
//! - **Default to uncertainty.** Dimensions without enough history, flat inputs or
//!   low-confidence readings resolve to `uncertain`.
//! - **Hysteresis.** A state only changes after the raw state has persisted for
//!   `min_dwell_bars` consecutive evaluations, preventing flip-flops on noisy bars.
//! - **Evidence.** Each dimension reports the feature values behind its decision.
//!
//! Phase 1 dimensions: `trend`, `volatility`, `participation`, `event` (expiry
//! proximity from the exchange calendar). Positioning / risk-tone dimensions need
//! derivatives and global feeds and land with those data sources.
//!
//! The Go control plane owns the playbook registry and selects a playbook from the
//! snapshot; this crate only classifies.

use chrono::{DateTime, Duration, FixedOffset, Utc};
use serde::{Deserialize, Serialize};

use crate::backtest::Bar;
use crate::calendar::{Exchange, HolidayCalendar};
use crate::indicators::ema;

/// Version pin for regime definitions. Changes only through the slow-loop gate.
pub const REGIME_VERSION: &str = "regime-v1";

/// Dimension order in every snapshot.
pub const DIMENSIONS: [&str; 4] = ["trend", "volatility", "participation", "event"];

/// EMA gap (fraction of close) at which the trend gap signal is saturated.
const TREND_GAP_FULL: f64 = 0.0015;
/// Slow-EMA drift over `slope_lookback` bars at which the slope signal is saturated.
const TREND_SLOPE_FULL: f64 = 0.0015;
/// Participation ratio boundaries vs the trailing median volume.
const PARTICIPATION_THIN_BELOW: f64 = 0.7;
const PARTICIPATION_HEAVY_ABOVE: f64 = 1.5;

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct Dimension {
    pub name: String,
    pub state: String,
    /// Confidence of the raw reading at this bar, `0.0..=1.0`. Note: the state can be
    /// held by hysteresis while confidence reflects the current bar's evidence.
    pub confidence: f64,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub evidence: Vec<String>,
}

/// Tuning knobs for the classifier. Every field has a default; partial JSON works.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct RegimeConfig {
    pub fast: usize,
    pub slow: usize,
    pub slope_lookback: usize,
    /// A state change is confirmed after the new raw state persists this many bars.
    pub min_dwell_bars: usize,
    /// Raw readings below this confidence resolve to `uncertain`.
    pub confidence_threshold: f64,
    pub vol_window: usize,
    /// Maximum trailing realized-vol samples used for the percentile rank.
    pub vol_history: usize,
    /// Minimum realized-vol samples required before percentile classification.
    pub min_vol_samples: usize,
    pub volume_lookback: usize,
}

impl Default for RegimeConfig {
    fn default() -> Self {
        Self {
            fast: 9,
            slow: 21,
            slope_lookback: 5,
            min_dwell_bars: 3,
            confidence_threshold: 0.55,
            vol_window: 20,
            vol_history: 60,
            min_vol_samples: 10,
            volume_lookback: 20,
        }
    }
}

/// A regime vector at one bar.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct RegimeSnapshot {
    pub version: String,
    pub as_of_ts: i64,
    pub bar_index: usize,
    pub dimensions: Vec<Dimension>,
}

impl RegimeSnapshot {
    pub fn dimension(&self, name: &str) -> Option<&Dimension> {
        self.dimensions.iter().find(|d| d.name == name)
    }

    pub fn state(&self, name: &str) -> &str {
        self.dimension(name)
            .map(|d| d.state.as_str())
            .unwrap_or("uncertain")
    }
}

/// Compact per-bar states for charting the regime timeline.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct TimelinePoint {
    pub ts: i64,
    pub trend: String,
    pub volatility: String,
    pub participation: String,
    pub event: String,
}

/// Final snapshot plus the stabilized timeline over the supplied bars.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct RegimeReport {
    pub version: String,
    pub as_of_ts: i64,
    pub bars: usize,
    pub snapshot: RegimeSnapshot,
    pub timeline: Vec<TimelinePoint>,
}

/// Per-dimension hysteresis: switch only after `min_dwell` consecutive raw readings
/// of the new state.
struct Dwell {
    current: Option<String>,
    candidate: String,
    streak: usize,
    min_dwell: usize,
}

impl Dwell {
    fn new(min_dwell: usize) -> Self {
        Self {
            current: None,
            candidate: String::new(),
            streak: 0,
            min_dwell: min_dwell.max(1),
        }
    }

    fn update(&mut self, raw: &str) -> String {
        let Some(cur) = self.current.as_deref() else {
            self.current = Some(raw.to_string());
            return raw.to_string();
        };
        if raw == cur {
            self.candidate.clear();
            self.streak = 0;
            return cur.to_string();
        }
        if self.candidate == raw {
            self.streak += 1;
        } else {
            self.candidate = raw.to_string();
            self.streak = 1;
        }
        if self.streak >= self.min_dwell {
            self.current = Some(raw.to_string());
            self.candidate.clear();
            self.streak = 0;
        }
        self.current.clone().unwrap_or_default()
    }
}

type Raw = (String, f64, Vec<String>);

fn uncertain(evidence: Vec<String>) -> Raw {
    ("uncertain".to_string(), 0.0, evidence)
}

fn resolve(state: &str, confidence: f64, threshold: f64, evidence: Vec<String>) -> Raw {
    if confidence >= threshold {
        (state.to_string(), confidence, evidence)
    } else {
        ("uncertain".to_string(), confidence, evidence)
    }
}

fn eval_trend(
    closes: &[f64],
    fast_ema: &[Option<f64>],
    slow_ema: &[Option<f64>],
    cfg: &RegimeConfig,
    idx: usize,
) -> Raw {
    let lb = cfg.slope_lookback.max(1);
    if idx < lb {
        return uncertain(vec![format!("insufficient history (need >{lb} bars)")]);
    }
    let (Some(f), Some(s), Some(s_prev)) = (fast_ema[idx], slow_ema[idx], slow_ema[idx - lb])
    else {
        return uncertain(vec![format!(
            "insufficient history (need {} bars)",
            cfg.slow + lb
        )]);
    };
    let close = closes[idx];
    if s <= 0.0 || s_prev <= 0.0 || close <= 0.0 {
        return uncertain(vec!["invalid price basis".to_string()]);
    }
    let gap = (f - s) / close;
    let slope = (s - s_prev) / s_prev;
    let gap_n = (gap / TREND_GAP_FULL).clamp(-1.0, 1.0);
    let slope_n = (slope / TREND_SLOPE_FULL).clamp(-1.0, 1.0);
    let signed = 0.6 * gap_n + 0.4 * slope_n;

    let evidence = vec![
        format!("ema_fast={f:.2}"),
        format!("ema_slow={s:.2}"),
        format!("gap={:+.2}%", gap * 100.0),
        format!("slope_{lb}bars={:+.2}%", slope * 100.0),
    ];

    // EMA gap and slope pointing opposite ways = no trend read.
    if gap_n * slope_n < 0.0 && gap_n.abs() >= 0.1 && slope_n.abs() >= 0.1 {
        return ("uncertain".to_string(), signed.abs(), evidence);
    }
    let spread = gap_n.abs().max(slope_n.abs());
    if spread <= 0.3 {
        let conf = (1.0 - spread / 0.6).clamp(0.0, 1.0);
        return resolve("range", conf, cfg.confidence_threshold, evidence);
    }
    let conf = signed.abs();
    if conf < cfg.confidence_threshold {
        return ("uncertain".to_string(), conf, evidence);
    }
    let state = if signed > 0.0 {
        "trend-up"
    } else {
        "trend-down"
    };
    (state.to_string(), conf, evidence)
}

fn eval_volatility(rv: &[Option<f64>], cfg: &RegimeConfig, idx: usize) -> Raw {
    let Some(cur) = rv[idx] else {
        return uncertain(vec![format!(
            "insufficient history (need {} returns)",
            cfg.vol_window
        )]);
    };
    let window = cfg.vol_history.max(2);
    let start = idx.saturating_sub(window - 1);
    let hist: Vec<f64> = (start..=idx).filter_map(|j| rv[j]).collect();
    let min_samples = cfg.min_vol_samples.max(2);
    let mut evidence = vec![format!("realized_vol={:.4}%", cur * 100.0)];
    if hist.len() < min_samples {
        evidence.push(format!(
            "insufficient volatility history ({} of {min_samples} samples)",
            hist.len()
        ));
        return uncertain(evidence);
    }
    let (mut min, mut max) = (f64::INFINITY, f64::NEG_INFINITY);
    let (mut below, mut equal) = (0usize, 0usize);
    for &v in &hist {
        min = min.min(v);
        max = max.max(v);
        if v < cur - 1e-15 {
            below += 1;
        } else if (v - cur).abs() <= 1e-15 {
            equal += 1;
        }
    }
    evidence.push(format!("samples={}", hist.len()));
    if (max - min).abs() < 1e-12 {
        evidence.push("realized volatility flat".to_string());
        return ("uncertain".to_string(), 0.0, evidence);
    }
    let p = (below as f64 + 0.5 * equal as f64) / hist.len() as f64;
    let (state, center, half) = if p < 0.25 {
        ("low", 0.125, 0.125)
    } else if p < 0.75 {
        ("normal", 0.5, 0.25)
    } else if p < 0.92 {
        ("elevated", 0.835, 0.085)
    } else {
        ("spike", 0.96, 0.04)
    };
    let conf = (0.5 + 0.5 * (1.0 - (p - center).abs() / half)).clamp(0.0, 1.0);
    evidence.push(format!("percentile={p:.2}"));
    resolve(state, conf, cfg.confidence_threshold, evidence)
}

fn eval_participation(volumes: &[f64], cfg: &RegimeConfig, idx: usize) -> Raw {
    let lb = cfg.volume_lookback.max(2);
    if idx < lb {
        return uncertain(vec![format!("insufficient history (need {} bars)", lb + 1)]);
    }
    let mut base: Vec<f64> = volumes[idx - lb..idx].to_vec();
    base.sort_by(|a, b| a.partial_cmp(b).unwrap_or(std::cmp::Ordering::Equal));
    let median = if lb % 2 == 1 {
        base[lb / 2]
    } else {
        0.5 * (base[lb / 2 - 1] + base[lb / 2])
    };
    let evidence_head = |ratio: f64| {
        vec![
            format!("volume={:.0}", volumes[idx]),
            format!("baseline_median={median:.0}"),
            format!("ratio={ratio:.2}x"),
        ]
    };
    if median <= 0.0 {
        return uncertain(vec![
            format!("volume={:.0}", volumes[idx]),
            "zero volume baseline".to_string(),
        ]);
    }
    let ratio = volumes[idx] / median;
    let lr = ratio.max(1e-6).ln();
    let lo = PARTICIPATION_THIN_BELOW.ln();
    let hi = PARTICIPATION_HEAVY_ABOVE.ln();
    let (state, dist) = if lr < lo {
        ("thin", lo - lr)
    } else if lr > hi {
        ("heavy", lr - hi)
    } else {
        ("normal", (lr - lo).min(hi - lr))
    };
    // 0.5 at a boundary, 1.0 once the reading is e× (≈2.7×) clear of it.
    let conf = (0.5 + 0.5 * dist.min(1.0)).clamp(0.0, 1.0);
    resolve(state, conf, cfg.confidence_threshold, evidence_head(ratio))
}

fn eval_event(ts: i64, exchange: Exchange, cal: &HolidayCalendar) -> Raw {
    let Some(utc) = DateTime::<Utc>::from_timestamp(ts, 0) else {
        return uncertain(vec![format!("invalid timestamp {ts}")]);
    };
    let ist_offset = FixedOffset::east_opt(5 * 3600 + 30 * 60).expect("valid IST offset");
    let date = utc.with_timezone(&ist_offset).date_naive();
    let ex = match exchange {
        Exchange::Nse => "NSE",
        Exchange::Bse => "BSE",
    };
    if cal.is_weekly_expiry(exchange, date) {
        let kind = if cal.is_monthly_expiry(exchange, date) {
            "monthly"
        } else {
            "weekly"
        };
        return (
            "event-day".to_string(),
            0.9,
            vec![format!("{ex} {kind} expiry {date}")],
        );
    }
    let mut prev = date - Duration::days(1);
    for _ in 0..10 {
        if cal.is_trading_day(prev) {
            break;
        }
        prev -= Duration::days(1);
    }
    let mut next = date + Duration::days(1);
    for _ in 0..10 {
        if cal.is_trading_day(next) {
            break;
        }
        next += Duration::days(1);
    }
    if cal.is_weekly_expiry(exchange, next) {
        return (
            "pre-event".to_string(),
            0.8,
            vec![format!("{ex} weekly expiry next trading day {next}")],
        );
    }
    if cal.is_weekly_expiry(exchange, prev) {
        return (
            "post-event".to_string(),
            0.8,
            vec![format!(
                "{ex} weekly expiry was previous trading day {prev}"
            )],
        );
    }
    let mut expiry = cal.weekly_expiry_for_week(exchange, date);
    if expiry < date {
        expiry = cal.weekly_expiry_for_week(exchange, date + Duration::days(7));
    }
    (
        "normal".to_string(),
        0.7,
        vec![format!("next {ex} weekly expiry {expiry}")],
    )
}

/// Classify every bar, applying per-dimension hysteresis. Output is aligned with
/// `bars` (one snapshot per bar, including warm-up bars that resolve to `uncertain`).
pub fn classify_series(
    bars: &[Bar],
    cfg: &RegimeConfig,
    exchange: Exchange,
    cal: &HolidayCalendar,
) -> Vec<RegimeSnapshot> {
    let n = bars.len();
    if n == 0 {
        return Vec::new();
    }
    let closes: Vec<f64> = bars.iter().map(|b| b.close).collect();
    let volumes: Vec<f64> = bars.iter().map(|b| b.volume).collect();

    let ema_defined = cfg.fast >= 1 && cfg.slow > cfg.fast;
    let fast_ema = if ema_defined {
        ema(&closes, cfg.fast)
    } else {
        vec![None; n]
    };
    let slow_ema = if ema_defined {
        ema(&closes, cfg.slow)
    } else {
        vec![None; n]
    };

    // Realized volatility per bar: sqrt(mean squared log return over vol_window).
    let mut sq_prefix = vec![0.0_f64; n];
    for i in 1..n {
        let r = if closes[i - 1] > 0.0 && closes[i] > 0.0 {
            (closes[i] / closes[i - 1]).ln()
        } else {
            0.0
        };
        sq_prefix[i] = sq_prefix[i - 1] + r * r;
    }
    let mut rv = vec![None; n];
    if cfg.vol_window > 0 {
        for i in cfg.vol_window..n {
            let sum_sq = sq_prefix[i] - sq_prefix[i - cfg.vol_window];
            rv[i] = Some((sum_sq / cfg.vol_window as f64).max(0.0).sqrt());
        }
    }

    let mut dwells: Vec<(&str, Dwell)> = DIMENSIONS
        .iter()
        .map(|name| (*name, Dwell::new(cfg.min_dwell_bars)))
        .collect();

    let mut out = Vec::with_capacity(n);
    for (idx, bar) in bars.iter().enumerate() {
        let raws: [Raw; 4] = [
            eval_trend(&closes, &fast_ema, &slow_ema, cfg, idx),
            eval_volatility(&rv, cfg, idx),
            eval_participation(&volumes, cfg, idx),
            eval_event(bar.ts, exchange, cal),
        ];
        let mut dimensions = Vec::with_capacity(DIMENSIONS.len());
        for ((name, dwell), (raw_state, confidence, evidence)) in dwells.iter_mut().zip(raws) {
            let state = dwell.update(&raw_state);
            dimensions.push(Dimension {
                name: (*name).to_string(),
                state,
                confidence,
                evidence,
            });
        }
        out.push(RegimeSnapshot {
            version: REGIME_VERSION.to_string(),
            as_of_ts: bar.ts,
            bar_index: idx,
            dimensions,
        });
    }
    out
}

/// Classify with the default holiday calendar and NSE expiry conventions.
pub fn classify_series_nse(bars: &[Bar], cfg: &RegimeConfig) -> Vec<RegimeSnapshot> {
    classify_series(bars, cfg, Exchange::Nse, &HolidayCalendar::default())
}

/// Full report: stabilized timeline over all bars plus the final snapshot.
/// Returns `None` for an empty bar slice.
pub fn classify_report(
    bars: &[Bar],
    cfg: &RegimeConfig,
    exchange: Exchange,
    cal: &HolidayCalendar,
) -> Option<RegimeReport> {
    let snapshots = classify_series(bars, cfg, exchange, cal);
    let last = snapshots.last()?.clone();
    let timeline = snapshots
        .iter()
        .map(|s| TimelinePoint {
            ts: s.as_of_ts,
            trend: s.state("trend").to_string(),
            volatility: s.state("volatility").to_string(),
            participation: s.state("participation").to_string(),
            event: s.state("event").to_string(),
        })
        .collect();
    Some(RegimeReport {
        version: REGIME_VERSION.to_string(),
        as_of_ts: last.as_of_ts,
        bars: bars.len(),
        snapshot: last,
        timeline,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn bars_from(closes: &[f64], volumes: &[f64], start_ts: i64, step: i64) -> Vec<Bar> {
        closes
            .iter()
            .enumerate()
            .map(|(i, &c)| Bar {
                ts: start_ts + i as i64 * step,
                open: c,
                high: c + 1.0,
                low: (c - 1.0).max(0.01),
                close: c,
                volume: volumes.get(i).copied().unwrap_or(1000.0),
            })
            .collect()
    }

    fn nse(bars: &[Bar], cfg: &RegimeConfig) -> RegimeReport {
        classify_report(bars, cfg, Exchange::Nse, &HolidayCalendar::default()).expect("report")
    }

    #[test]
    fn dwell_requires_consecutive_readings() {
        let mut d = Dwell::new(3);
        assert_eq!(d.update("a"), "a");
        // Two b readings are not enough.
        assert_eq!(d.update("b"), "a");
        assert_eq!(d.update("b"), "a");
        // Third consecutive reading switches.
        assert_eq!(d.update("b"), "b");
        // A single a does not switch back.
        assert_eq!(d.update("a"), "b");
        assert_eq!(d.update("b"), "b");
    }

    #[test]
    fn dwell_of_one_switches_immediately() {
        let mut d = Dwell::new(1);
        assert_eq!(d.update("a"), "a");
        assert_eq!(d.update("b"), "b");
    }

    #[test]
    fn steady_uptrend_classifies_trend_up() {
        let closes: Vec<f64> = (0..80).map(|i| 100.0 + 0.5 * i as f64).collect();
        let bars = bars_from(&closes, &[], 1_798_429_500, 300);
        let rep = nse(&bars, &RegimeConfig::default());
        let trend = rep.snapshot.dimension("trend").expect("trend dim");
        assert_eq!(trend.state, "trend-up", "trend={trend:?}");
        assert!(trend.confidence >= 0.55, "confidence {}", trend.confidence);
        assert!(trend.evidence.iter().any(|e| e.starts_with("gap=+")));
        assert_eq!(rep.snapshot.state("participation"), "normal");
    }

    #[test]
    fn steady_downtrend_classifies_trend_down() {
        let closes: Vec<f64> = (0..80).map(|i| 200.0 - 0.5 * i as f64).collect();
        let bars = bars_from(&closes, &[], 1_798_429_500, 300);
        let rep = nse(&bars, &RegimeConfig::default());
        assert_eq!(rep.snapshot.state("trend"), "trend-down");
    }

    #[test]
    fn flat_prices_settle_to_range() {
        let closes = vec![100.0; 80];
        let bars = bars_from(&closes, &[], 1_798_429_500, 300);
        let rep = nse(&bars, &RegimeConfig::default());
        assert_eq!(rep.snapshot.state("trend"), "range");
    }

    #[test]
    fn short_history_defaults_to_uncertain() {
        let closes: Vec<f64> = (0..5).map(|i| 100.0 + i as f64).collect();
        let bars = bars_from(&closes, &[], 1_798_429_500, 300);
        let rep = nse(&bars, &RegimeConfig::default());
        assert_eq!(rep.snapshot.state("trend"), "uncertain");
        assert_eq!(rep.snapshot.state("volatility"), "uncertain");
        assert_eq!(rep.snapshot.state("participation"), "uncertain");
        // Calendar dimension is computable from a single bar.
        assert_eq!(rep.snapshot.state("event"), "pre-event");
        assert_eq!(rep.snapshot.dimensions.len(), 4);
    }

    #[test]
    fn long_min_dwell_prevents_any_switch_from_warmup() {
        let closes: Vec<f64> = (0..80).map(|i| 100.0 + 0.5 * i as f64).collect();
        let bars = bars_from(&closes, &[], 1_798_429_500, 300);
        let cfg = RegimeConfig {
            min_dwell_bars: 1000,
            ..Default::default()
        };
        let rep = nse(&bars, &cfg);
        // Warm-up starts in uncertain, which can never be left with such a long dwell.
        assert_eq!(rep.snapshot.state("trend"), "uncertain");
    }

    #[test]
    fn high_volume_bar_is_heavy() {
        let closes: Vec<f64> = (0..60).map(|i| 100.0 + (i as f64 * 0.3).sin()).collect();
        let mut vols = vec![1000.0; 60];
        vols[59] = 3000.0;
        let bars = bars_from(&closes, &vols, 1_798_429_500, 300);
        let cfg = RegimeConfig {
            min_dwell_bars: 1,
            ..Default::default()
        };
        let rep = nse(&bars, &cfg);
        let part = rep
            .snapshot
            .dimension("participation")
            .expect("participation");
        assert_eq!(part.state, "heavy", "participation={part:?}");
        assert!(part.evidence.iter().any(|e| e == "ratio=3.00x"));
    }

    #[test]
    fn low_volume_bar_is_thin() {
        let closes = vec![100.0; 60];
        let mut vols = vec![1000.0; 60];
        vols[59] = 300.0;
        let bars = bars_from(&closes, &vols, 1_798_429_500, 300);
        let cfg = RegimeConfig {
            min_dwell_bars: 1,
            ..Default::default()
        };
        let rep = nse(&bars, &cfg);
        assert_eq!(rep.snapshot.state("participation"), "thin");
    }

    #[test]
    fn volatility_percentile_bands() {
        let cfg = RegimeConfig::default();
        // 20 history samples 0.1%..2.0% then a spike reading at the end.
        let mut rv = vec![None; 22];
        for (j, slot) in rv.iter_mut().enumerate().skip(1).take(20) {
            *slot = Some(0.001 + 0.0001 * (j - 1) as f64 * 10.0);
        }
        rv[21] = Some(0.05);
        let (state, conf, _) = eval_volatility(&rv, &cfg, 21);
        assert_eq!(state, "spike", "conf={conf}");
        assert!(conf >= 0.55);

        let mut rv_low = vec![None; 22];
        for (j, slot) in rv_low.iter_mut().enumerate().skip(1).take(20) {
            *slot = Some(0.001 + 0.0001 * (j - 1) as f64 * 10.0);
        }
        rv_low[21] = Some(0.0005);
        let (state, conf, _) = eval_volatility(&rv_low, &cfg, 21);
        assert_eq!(state, "low", "conf={conf}");
        assert!(conf >= 0.55);

        // Mid-range reading stays normal.
        let mut rv_norm = vec![None; 22];
        for (j, slot) in rv_norm.iter_mut().enumerate().skip(1).take(20) {
            *slot = Some(0.001 + 0.0001 * (j - 1) as f64 * 10.0);
        }
        rv_norm[21] = Some(0.0105);
        let (state, _, _) = eval_volatility(&rv_norm, &cfg, 21);
        assert_eq!(state, "normal");
    }

    #[test]
    fn flat_volatility_is_uncertain() {
        let cfg = RegimeConfig::default();
        let rv: Vec<Option<f64>> = (0..22)
            .map(|i| if i == 0 { None } else { Some(0.002) })
            .collect();
        let (state, _, ev) = eval_volatility(&rv, &cfg, 21);
        assert_eq!(state, "uncertain");
        assert!(ev.iter().any(|e| e.contains("flat")));
    }

    #[test]
    fn event_states_follow_nse_expiry_calendar() {
        let cal = HolidayCalendar::default();
        // 2026-12-28 09:15 IST = 1798429500 (Monday; NSE weekly expiry Tue 29 Dec).
        let mon = eval_event(1_798_429_500, Exchange::Nse, &cal);
        assert_eq!(mon.0, "pre-event");
        let tue = eval_event(1_798_429_500 + 86_400, Exchange::Nse, &cal);
        assert_eq!(tue.0, "event-day");
        assert!(
            tue.2[0].contains("monthly expiry 2026-12-29"),
            "{:?}",
            tue.2
        );
        let wed = eval_event(1_798_429_500 + 2 * 86_400, Exchange::Nse, &cal);
        assert_eq!(wed.0, "post-event");
        // Thursday 24 Dec: weekly expiry was Tue 22, next is Tue 29 — no adjacency.
        let thu = eval_event(1_798_429_500 - 4 * 86_400, Exchange::Nse, &cal);
        assert_eq!(thu.0, "normal");
        // BSE weekly expiry is Thursday 31 Dec.
        let bse_thu = eval_event(1_798_429_500 + 3 * 86_400, Exchange::Bse, &cal);
        assert_eq!(bse_thu.0, "event-day");
    }

    #[test]
    fn report_timeline_alignment_and_version() {
        let closes: Vec<f64> = (0..60)
            .map(|i| 100.0 + (i as f64 * 0.4).sin() + 0.05 * i as f64)
            .collect();
        let bars = bars_from(&closes, &[], 1_798_429_500, 300);
        let rep = nse(&bars, &RegimeConfig::default());
        assert_eq!(rep.version, "regime-v1");
        assert_eq!(rep.bars, 60);
        assert_eq!(rep.timeline.len(), 60);
        assert_eq!(rep.as_of_ts, bars[59].ts);
        assert_eq!(rep.snapshot.as_of_ts, bars[59].ts);
        assert_eq!(rep.snapshot.bar_index, 59);
        let names: Vec<&str> = rep
            .snapshot
            .dimensions
            .iter()
            .map(|d| d.name.as_str())
            .collect();
        assert_eq!(names, DIMENSIONS);
        for d in &rep.snapshot.dimensions {
            assert!((0.0..=1.0).contains(&d.confidence), "{d:?}");
            assert!(!d.evidence.is_empty(), "{d:?}");
            if d.state == "uncertain" {
                // Uncertain never claims high confidence above the threshold.
                assert!(d.confidence < 0.55, "{d:?}");
            }
        }
        assert!(classify_report(
            &[],
            &RegimeConfig::default(),
            Exchange::Nse,
            &HolidayCalendar::default()
        )
        .is_none());
    }

    #[test]
    fn volatile_uptrend_produces_concrete_states_for_all_dimensions() {
        // Quiet drift, then a steep trend with growing oscillation (rising realized vol).
        let closes: Vec<f64> = (0..120)
            .map(|i| {
                if i < 60 {
                    100.0 + 0.05 * i as f64
                } else {
                    let j = (i - 60) as f64;
                    103.0 + 0.6 * j + 0.02 * j * (1.1 * j).sin()
                }
            })
            .collect();
        let bars = bars_from(&closes, &[], 1_798_429_500, 300);
        let rep = nse(&bars, &RegimeConfig::default());
        let state = |name: &str| rep.snapshot.dimension(name).expect(name).state.clone();
        assert_eq!(state("trend"), "trend-up");
        assert_eq!(state("volatility"), "spike");
        assert_eq!(state("participation"), "normal");
        assert_ne!(state("event"), "uncertain");
    }
}
