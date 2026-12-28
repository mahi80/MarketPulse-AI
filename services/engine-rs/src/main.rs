//! `mp-engine` sidecar binary.
//!
//! JSON-lines IPC over stdio: reads ONE JSON request from stdin, writes ONE JSON
//! response line to stdout. This is the interim transport used by the Go API
//! (`services/api-go/internal/engine`) until the gRPC contract lands; the Go side
//! hides it behind an interface so swapping transports is a one-file change.
//!
//! Request:  {"action": "version"}
//!           {"action": "backtest", "bars": [Bar...], "strategy": {...}, "config": {...}}
//!           {"action": "regime", "bars": [Bar...], "regime": {...}}
//!           {"action": "walkforward", "bars": [Bar...], "config": {...}, "walkforward": {...}}
//!           {"action": "payoff", "payoff": {"spot": 23500, "legs": [...], ...}}
//!           {"action": "indicators", "bars": [Bar...], "indicators": [{"type": "sma", "period": 20}, ...]}
//! Response: {"ok": true, ...} or {"ok": false, "error": "..."} (exit code 1).

use std::io::{self, Read, Write};
use std::process::ExitCode;

use mp_engine::backtest::{
    run, validate_contract, BacktestConfig, Bar, ContractSpec, LotChange, Order, Strategy,
    UnitsSpec,
};
use mp_engine::calendar::{Exchange, HolidayCalendar};
use mp_engine::costs::{find_schedule, CostMarket, CostOverrides, Segment, COST_SCHEDULES};
use mp_engine::indicators::{atr, bollinger, ema, macd, rsi, sma, vwap};
use mp_engine::payoff::{
    run_payoff, Leg, PayoffConfig, DEFAULT_IV_SHIFT_PCT, DEFAULT_PRICE_RANGE_PCT,
    DEFAULT_PRICE_STEPS, DEFAULT_RATE,
};
use mp_engine::regime::{classify_report, RegimeConfig};
use mp_engine::walkforward::{
    run_walkforward, WalkForwardConfig, DEFAULT_FAST_GRID, DEFAULT_SLOW_GRID,
};
use serde::Deserialize;
use serde_json::{json, Value};

#[derive(Deserialize)]
struct Request {
    action: String,
    #[serde(default)]
    bars: Vec<Bar>,
    strategy: Option<StrategySpec>,
    config: Option<ConfigSpec>,
    regime: Option<RegimeSpec>,
    walkforward: Option<WalkForwardSpec>,
    payoff: Option<PayoffSpec>,
    /// Indicator specs for the `indicators` action.
    indicators: Option<Vec<IndicatorSpec>>,
}

#[derive(Deserialize)]
#[serde(tag = "type", rename_all = "snake_case")]
enum IndicatorSpec {
    Sma {
        period: usize,
    },
    Ema {
        period: usize,
    },
    Rsi {
        period: usize,
    },
    Atr {
        period: usize,
    },
    Bollinger {
        period: usize,
        stddev: Option<f64>,
    },
    Macd {
        fast: Option<usize>,
        slow: Option<usize>,
        signal: Option<usize>,
    },
    Vwap,
}

#[derive(Deserialize, Default)]
struct PayoffSpec {
    spot: Option<f64>,
    #[serde(default)]
    legs: Vec<Leg>,
    price_range_pct: Option<f64>,
    price_steps: Option<usize>,
    days_to_expiry: Option<f64>,
    days_passed: Option<f64>,
    iv_shift_pct: Option<f64>,
    rate: Option<f64>,
    dividend_yield: Option<f64>,
}

#[derive(Deserialize, Default)]
struct RegimeSpec {
    min_dwell_bars: Option<usize>,
    confidence_threshold: Option<f64>,
    exchange: Option<String>,
}

#[derive(Deserialize, Default)]
struct WalkForwardSpec {
    train_bars: Option<usize>,
    test_bars: Option<usize>,
    fast_grid: Option<Vec<usize>>,
    slow_grid: Option<Vec<usize>>,
}

#[derive(Deserialize)]
#[serde(tag = "type", rename_all = "snake_case")]
enum StrategySpec {
    EmaCross {
        fast: usize,
        slow: usize,
        /// Omit when `config.contract` sizes entries as lots × lot_size.
        #[serde(default)]
        qty: Option<f64>,
    },
    BuyAndHold {
        #[serde(default)]
        qty: Option<f64>,
    },
}

#[derive(Deserialize, Default)]
#[serde(deny_unknown_fields)]
struct CostOverridesSpec {
    brokerage_per_order: Option<f64>,
    stt_options_sell: Option<f64>,
    stt_futures_sell: Option<f64>,
    exchange_txn_options: Option<f64>,
    exchange_txn_futures: Option<f64>,
    stamp_duty_options_buy: Option<f64>,
    stamp_duty_futures_buy: Option<f64>,
    sebi_fee: Option<f64>,
    gst: Option<f64>,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct LotChangeSpec {
    from_ts: i64,
    lot_size: f64,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct ContractSpecInput {
    /// Exchange close (15:30 IST) on expiry day.
    expiry_ts: i64,
    lots: Option<u32>,
    lot_size: Option<f64>,
    #[serde(default)]
    lot_changes: Vec<LotChangeSpec>,
}

#[derive(Deserialize, Default)]
struct ConfigSpec {
    initial_equity: Option<f64>,
    qty: Option<f64>,
    slippage_bps: Option<f64>,
    segment: Option<String>,
    /// Exchange whose cost schedules apply: `NSE` (default), `BSE` or `MCX`.
    exchange: Option<String>,
    /// MCX commodity class: `non_agri` (default) or `agri`.
    commodity_class: Option<String>,
    close_at_end: Option<bool>,
    /// `"auto"` (default) or a schedule id such as `"nse-fno-2026-04"`.
    cost_schedule: Option<String>,
    cost_overrides: Option<CostOverridesSpec>,
    /// Max share of bar volume (percent) one fill may consume; omit for unlimited.
    max_participation_pct: Option<f64>,
    contract: Option<ContractSpecInput>,
}

struct EmaCross {
    fast: usize,
    slow: usize,
    units: UnitsSpec,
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
            Some(Order::EnterLong {
                qty: self.units.units_at(bars[idx].ts),
            })
        } else if in_position && crossed_down {
            Some(Order::Exit)
        } else {
            None
        }
    }
}

struct BuyAndHold {
    units: UnitsSpec,
    bought: bool,
}

impl Strategy for BuyAndHold {
    fn on_bar(&mut self, bars: &[Bar], idx: usize, in_position: bool) -> Option<Order> {
        if !self.bought && !in_position {
            self.bought = true;
            Some(Order::EnterLong {
                qty: self.units.units_at(bars[idx].ts),
            })
        } else {
            None
        }
    }
}

fn err_json(msg: &str) -> String {
    json!({"ok": false, "error": msg}).to_string()
}

fn check_rate(label: &str, v: Option<f64>, max: f64) -> Result<Option<f64>, String> {
    match v {
        None => Ok(None),
        Some(x) => {
            if !(x.is_finite() && x >= 0.0 && x <= max) {
                return Err(format!(
                    "config.cost_overrides.{label} must be within 0..={max}"
                ));
            }
            Ok(Some(x))
        }
    }
}

fn build_overrides(spec: CostOverridesSpec) -> Result<CostOverrides, String> {
    Ok(CostOverrides {
        brokerage_per_order: check_rate(
            "brokerage_per_order",
            spec.brokerage_per_order,
            1_000_000.0,
        )?,
        stt_options_sell: check_rate("stt_options_sell", spec.stt_options_sell, 1.0)?,
        stt_futures_sell: check_rate("stt_futures_sell", spec.stt_futures_sell, 1.0)?,
        exchange_txn_options: check_rate("exchange_txn_options", spec.exchange_txn_options, 1.0)?,
        exchange_txn_futures: check_rate("exchange_txn_futures", spec.exchange_txn_futures, 1.0)?,
        stamp_duty_options_buy: check_rate(
            "stamp_duty_options_buy",
            spec.stamp_duty_options_buy,
            1.0,
        )?,
        stamp_duty_futures_buy: check_rate(
            "stamp_duty_futures_buy",
            spec.stamp_duty_futures_buy,
            1.0,
        )?,
        sebi_fee: check_rate("sebi_fee", spec.sebi_fee, 1.0)?,
        gst: check_rate("gst", spec.gst, 1.0)?,
    })
}

fn build_config(spec: ConfigSpec, bars: &[Bar]) -> Result<BacktestConfig, String> {
    let mut cfg = BacktestConfig::default();
    if let Some(v) = spec.initial_equity {
        if !(v.is_finite() && v > 0.0) {
            return Err("config.initial_equity must be a positive number".into());
        }
        cfg.initial_equity = v;
    }
    if let Some(v) = spec.qty {
        if !(v.is_finite() && v > 0.0) {
            return Err("config.qty must be a positive number".into());
        }
        cfg.qty = v;
    }
    if let Some(v) = spec.slippage_bps {
        if !(v.is_finite() && (0.0..=1000.0).contains(&v)) {
            return Err("config.slippage_bps must be within 0..=1000".into());
        }
        cfg.slippage_bps = v;
    }
    if let Some(seg) = spec.segment {
        cfg.segment = match seg.to_ascii_lowercase().as_str() {
            "options" => Segment::Options,
            "futures" => Segment::Futures,
            other => return Err(format!("config.segment: unknown segment {other:?}")),
        };
    }
    if let Some(v) = spec.close_at_end {
        cfg.close_at_end = v;
    }
    // Exchange + commodity class resolve the cost market.
    let exchange = match spec.exchange {
        Some(raw) => {
            let e = raw.trim().to_ascii_uppercase();
            if e.is_empty() {
                "NSE".to_string()
            } else {
                e
            }
        }
        None => "NSE".to_string(),
    };
    let commodity_class = spec
        .commodity_class
        .map(|c| c.trim().to_ascii_lowercase())
        .filter(|c| !c.is_empty());
    cfg.market = match exchange.as_str() {
        "NSE" | "BSE" => {
            if let Some(c) = commodity_class {
                return Err(format!(
                    "config.commodity_class: {c:?} is only valid with config.exchange MCX"
                ));
            }
            CostMarket::EquityFno
        }
        "MCX" => match commodity_class.as_deref() {
            None | Some("non_agri") => CostMarket::McxNonAgri,
            Some("agri") => CostMarket::McxAgri,
            Some(other) => {
                return Err(format!(
                    "config.commodity_class: unknown class {other:?} (want non_agri or agri)"
                ))
            }
        },
        other => {
            return Err(format!(
                "config.exchange: unknown exchange {other:?} (want NSE, BSE or MCX)"
            ))
        }
    };
    if let Some(s) = spec.cost_schedule {
        let id = s.trim();
        if !id.is_empty() && !id.eq_ignore_ascii_case("auto") {
            let sched = find_schedule(id).ok_or_else(|| {
                let known: Vec<&str> = COST_SCHEDULES.iter().map(|s| s.id).collect();
                format!(
                    "config.cost_schedule: unknown schedule {id:?} (known: auto, {})",
                    known.join(", ")
                )
            })?;
            if sched.market != cfg.market {
                return Err(format!(
                    "config.cost_schedule: schedule {:?} applies to market {} but config resolves to {}",
                    sched.id,
                    sched.market.as_str(),
                    cfg.market.as_str()
                ));
            }
            cfg.cost_schedule = Some(sched);
        }
    }
    if let Some(o) = spec.cost_overrides {
        cfg.cost_overrides = build_overrides(o)?;
    }
    if let Some(p) = spec.max_participation_pct {
        if !(p.is_finite() && p > 0.0 && p <= 100.0) {
            return Err("config.max_participation_pct must be within (0, 100]".into());
        }
        cfg.max_participation_pct = Some(p);
    }
    if let Some(c) = spec.contract {
        if spec.qty.is_some() {
            return Err("config.qty must be omitted when config.contract is set".into());
        }
        let lots = c
            .lots
            .ok_or_else(|| "config.contract.lots is required".to_string())?;
        let lot_size = c
            .lot_size
            .ok_or_else(|| "config.contract.lot_size is required".to_string())?;
        let lot_changes: Vec<LotChange> = c
            .lot_changes
            .into_iter()
            .map(|lc| LotChange {
                from_ts: lc.from_ts,
                lot_size: lc.lot_size,
            })
            .collect();
        let contract = ContractSpec {
            expiry_ts: c.expiry_ts,
            lots,
            lot_size,
            lot_changes,
        };
        validate_contract(bars, &contract)?;
        cfg.contract = Some(contract);
    }
    if bars.len() < 2 {
        return Err("bars: at least 2 bars required".into());
    }
    Ok(cfg)
}

/// Resolve order sizing: explicit units, or lots × lot_size when a contract is set.
fn resolve_units(
    qty: Option<f64>,
    defaulted: bool,
    cfg: &BacktestConfig,
) -> Result<UnitsSpec, String> {
    if let Some(c) = &cfg.contract {
        if qty.is_some() {
            return Err("strategy.qty must be omitted when config.contract is set".into());
        }
        return Ok(UnitsSpec::Lots {
            lots: c.lots as f64,
            lot_size: c.lot_size,
            changes: c.lot_changes.clone(),
        });
    }
    let q = match qty {
        Some(v) => v,
        None if defaulted => 1.0,
        None => return Err("strategy.qty is required when config.contract is not set".into()),
    };
    if !(q.is_finite() && q > 0.0) {
        return Err("strategy.qty must be a positive number".into());
    }
    Ok(UnitsSpec::Fixed(q))
}

fn validate_bars(bars: &[Bar]) -> Result<(), String> {
    for (i, b) in bars.iter().enumerate() {
        let finite = [b.open, b.high, b.low, b.close, b.volume]
            .iter()
            .all(|v| v.is_finite());
        if !finite || b.open <= 0.0 || b.high <= 0.0 || b.low <= 0.0 || b.close <= 0.0 {
            return Err(format!("bars[{i}]: prices must be finite and positive"));
        }
        if b.high < b.low
            || b.high < b.open
            || b.high < b.close
            || b.low > b.open
            || b.low > b.close
        {
            return Err(format!("bars[{i}]: inconsistent high/low"));
        }
        if b.volume < 0.0 {
            return Err(format!("bars[{i}]: volume must be >= 0"));
        }
    }
    Ok(())
}

fn backtest(req: Request) -> Result<Value, String> {
    let defaulted = req.strategy.is_none();
    let spec = req.strategy.unwrap_or(StrategySpec::EmaCross {
        fast: 9,
        slow: 21,
        qty: None,
    });
    let cfg = build_config(req.config.unwrap_or_default(), &req.bars)?;
    validate_bars(&req.bars)?;

    let mut strategy: Box<dyn Strategy> = match spec {
        StrategySpec::EmaCross { fast, slow, qty } => {
            if fast == 0 {
                return Err("strategy.fast must be >= 1".into());
            }
            if slow <= fast {
                return Err("strategy.slow must be > strategy.fast".into());
            }
            if slow > req.bars.len() {
                return Err("strategy.slow must be <= number of bars".into());
            }
            let units = resolve_units(qty, defaulted, &cfg)?;
            Box::new(EmaCross { fast, slow, units })
        }
        StrategySpec::BuyAndHold { qty } => {
            let units = resolve_units(qty, defaulted, &cfg)?;
            Box::new(BuyAndHold {
                units,
                bought: false,
            })
        }
    };

    let report = run(&req.bars, strategy.as_mut(), &cfg);
    Ok(json!({"ok": true, "report": report}))
}

fn regime(req: Request) -> Result<Value, String> {
    if req.bars.is_empty() {
        return Err("bars: at least 1 bar required".into());
    }
    validate_bars(&req.bars)?;
    let mut cfg = RegimeConfig::default();
    let spec = req.regime.unwrap_or_default();
    if let Some(v) = spec.min_dwell_bars {
        if !(1..=1000).contains(&v) {
            return Err("regime.min_dwell_bars must be within 1..=1000".into());
        }
        cfg.min_dwell_bars = v;
    }
    if let Some(v) = spec.confidence_threshold {
        if !(v.is_finite() && (0.0..=1.0).contains(&v)) {
            return Err("regime.confidence_threshold must be within 0..=1".into());
        }
        cfg.confidence_threshold = v;
    }
    let exchange = match spec.exchange.as_deref().unwrap_or("nse") {
        "nse" | "NSE" => Exchange::Nse,
        "bse" | "BSE" => Exchange::Bse,
        other => return Err(format!("regime.exchange: unknown exchange {other:?}")),
    };
    let report = classify_report(&req.bars, &cfg, exchange, &HolidayCalendar::default())
        .ok_or_else(|| "regime: no report for empty bars".to_string())?;
    Ok(json!({"ok": true, "report": report}))
}

fn walkforward(req: Request) -> Result<Value, String> {
    let cfg = build_config(req.config.unwrap_or_default(), &req.bars)?;
    if cfg.contract.is_some() {
        return Err("config.contract is not supported in walk-forward".into());
    }
    validate_bars(&req.bars)?;
    let spec = req.walkforward.unwrap_or_default();
    let train_bars = spec
        .train_bars
        .ok_or_else(|| "walkforward.train_bars is required".to_string())?;
    let test_bars = spec
        .test_bars
        .ok_or_else(|| "walkforward.test_bars is required".to_string())?;
    let fast_grid = match spec.fast_grid {
        Some(g) if g.is_empty() => return Err("walkforward.fast_grid must not be empty".into()),
        Some(g) => g,
        None => DEFAULT_FAST_GRID.to_vec(),
    };
    let slow_grid = match spec.slow_grid {
        Some(g) if g.is_empty() => return Err("walkforward.slow_grid must not be empty".into()),
        Some(g) => g,
        None => DEFAULT_SLOW_GRID.to_vec(),
    };
    let wf = WalkForwardConfig {
        train_bars,
        test_bars,
        fast_grid,
        slow_grid,
        qty: cfg.qty,
        initial_equity: cfg.initial_equity,
        slippage_bps: cfg.slippage_bps,
        segment: cfg.segment,
        market: cfg.market,
        cost_schedule: cfg.cost_schedule,
        cost_overrides: cfg.cost_overrides,
        max_participation_pct: cfg.max_participation_pct,
    };
    let report = run_walkforward(&req.bars, &wf)?;
    Ok(json!({"ok": true, "report": report}))
}

fn payoff(req: Request) -> Result<Value, String> {
    let spec = req.payoff.unwrap_or_default();
    let spot = spec
        .spot
        .ok_or_else(|| "payoff.spot is required".to_string())?;
    let cfg = PayoffConfig {
        spot,
        legs: spec.legs,
        price_range_pct: spec.price_range_pct.unwrap_or(DEFAULT_PRICE_RANGE_PCT),
        price_steps: spec.price_steps.unwrap_or(DEFAULT_PRICE_STEPS),
        days_to_expiry: spec.days_to_expiry,
        days_passed: spec.days_passed.unwrap_or(0.0),
        iv_shift_pct: spec.iv_shift_pct.unwrap_or(DEFAULT_IV_SHIFT_PCT),
        rate: spec.rate.unwrap_or(DEFAULT_RATE),
        dividend_yield: spec.dividend_yield.unwrap_or(0.0),
    };
    let report = run_payoff(&cfg)?;
    Ok(json!({"ok": true, "report": report}))
}

const MAX_INDICATOR_SPECS: usize = 12;
const MAX_INDICATOR_PERIOD: usize = 500;

fn check_indicator_period(label: &str, period: usize) -> Result<(), String> {
    if !(1..=MAX_INDICATOR_PERIOD).contains(&period) {
        return Err(format!("{label} must be within 1..={MAX_INDICATOR_PERIOD}"));
    }
    Ok(())
}

fn indicator_line(name: &str, values: Vec<Option<f64>>) -> Value {
    let latest = values.iter().rev().find_map(|v| *v);
    json!({"name": name, "values": values, "latest": latest})
}

fn indicators(req: Request) -> Result<Value, String> {
    if req.bars.is_empty() {
        return Err("bars: at least 1 bar required".into());
    }
    validate_bars(&req.bars)?;
    let specs = req.indicators.unwrap_or_default();
    if specs.is_empty() {
        return Err("indicators: at least 1 indicator spec required".into());
    }
    if specs.len() > MAX_INDICATOR_SPECS {
        return Err(format!(
            "indicators: at most {MAX_INDICATOR_SPECS} specs allowed"
        ));
    }
    let closes: Vec<f64> = req.bars.iter().map(|b| b.close).collect();
    let highs: Vec<f64> = req.bars.iter().map(|b| b.high).collect();
    let lows: Vec<f64> = req.bars.iter().map(|b| b.low).collect();
    let volumes: Vec<f64> = req.bars.iter().map(|b| b.volume).collect();

    let mut series = Vec::with_capacity(specs.len());
    for (i, spec) in specs.into_iter().enumerate() {
        let prefix = format!("indicators[{i}]");
        let item = match spec {
            IndicatorSpec::Sma { period } => {
                check_indicator_period(&format!("{prefix}.period"), period)?;
                json!({
                    "type": "sma",
                    "params": {"period": period},
                    "lines": [indicator_line("value", sma(&closes, period))]
                })
            }
            IndicatorSpec::Ema { period } => {
                check_indicator_period(&format!("{prefix}.period"), period)?;
                json!({
                    "type": "ema",
                    "params": {"period": period},
                    "lines": [indicator_line("value", ema(&closes, period))]
                })
            }
            IndicatorSpec::Rsi { period } => {
                check_indicator_period(&format!("{prefix}.period"), period)?;
                json!({
                    "type": "rsi",
                    "params": {"period": period},
                    "lines": [indicator_line("value", rsi(&closes, period))]
                })
            }
            IndicatorSpec::Atr { period } => {
                check_indicator_period(&format!("{prefix}.period"), period)?;
                json!({
                    "type": "atr",
                    "params": {"period": period},
                    "lines": [indicator_line("value", atr(&highs, &lows, &closes, period))]
                })
            }
            IndicatorSpec::Bollinger { period, stddev } => {
                check_indicator_period(&format!("{prefix}.period"), period)?;
                let stddev = stddev.unwrap_or(2.0);
                if !(stddev.is_finite() && stddev > 0.0 && stddev <= 10.0) {
                    return Err(format!("{prefix}.stddev must be within (0, 10]"));
                }
                let (middle, upper, lower) = bollinger(&closes, period, stddev);
                json!({
                    "type": "bollinger",
                    "params": {"period": period, "stddev": stddev},
                    "lines": [
                        indicator_line("middle", middle),
                        indicator_line("upper", upper),
                        indicator_line("lower", lower)
                    ]
                })
            }
            IndicatorSpec::Macd { fast, slow, signal } => {
                let fast = fast.unwrap_or(12);
                let slow = slow.unwrap_or(26);
                let signal = signal.unwrap_or(9);
                check_indicator_period(&format!("{prefix}.fast"), fast)?;
                check_indicator_period(&format!("{prefix}.slow"), slow)?;
                check_indicator_period(&format!("{prefix}.signal"), signal)?;
                if slow <= fast {
                    return Err(format!("{prefix}.slow must be > {prefix}.fast"));
                }
                let (m, s, h) = macd(&closes, fast, slow, signal);
                json!({
                    "type": "macd",
                    "params": {"fast": fast, "slow": slow, "signal": signal},
                    "lines": [
                        indicator_line("macd", m),
                        indicator_line("signal", s),
                        indicator_line("histogram", h)
                    ]
                })
            }
            IndicatorSpec::Vwap => {
                let typical: Vec<f64> = req
                    .bars
                    .iter()
                    .map(|b| (b.high + b.low + b.close) / 3.0)
                    .collect();
                json!({
                    "type": "vwap",
                    "params": {},
                    "lines": [indicator_line("value", vwap(&typical, &volumes))]
                })
            }
        };
        series.push(item);
    }

    Ok(json!({
        "ok": true,
        "report": {
            "version": "indicators-v1",
            "bars": req.bars.len(),
            "series": series
        }
    }))
}

fn handle(input: &str) -> (u8, String) {
    let req: Request = match serde_json::from_str(input) {
        Ok(r) => r,
        Err(e) => return (1, err_json(&format!("invalid request JSON: {e}"))),
    };
    match req.action.as_str() {
        "version" => (
            0,
            json!({"ok": true, "name": "mp-engine", "version": env!("CARGO_PKG_VERSION")})
                .to_string(),
        ),
        "backtest" => match backtest(req) {
            Ok(v) => (0, v.to_string()),
            Err(msg) => (1, err_json(&msg)),
        },
        "regime" => match regime(req) {
            Ok(v) => (0, v.to_string()),
            Err(msg) => (1, err_json(&msg)),
        },
        "walkforward" => match walkforward(req) {
            Ok(v) => (0, v.to_string()),
            Err(msg) => (1, err_json(&msg)),
        },
        "payoff" => match payoff(req) {
            Ok(v) => (0, v.to_string()),
            Err(msg) => (1, err_json(&msg)),
        },
        "indicators" => match indicators(req) {
            Ok(v) => (0, v.to_string()),
            Err(msg) => (1, err_json(&msg)),
        },
        other => (1, err_json(&format!("unknown action: {other}"))),
    }
}

fn main() -> ExitCode {
    let mut input = String::new();
    if let Err(e) = io::stdin().read_to_string(&mut input) {
        eprintln!("mp-engine: failed to read stdin: {e}");
        return ExitCode::from(2);
    }
    let (code, out) = handle(&input);
    let mut stdout = io::stdout().lock();
    let _ = writeln!(stdout, "{out}");
    let _ = stdout.flush();
    ExitCode::from(code)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn rising_bars(n: usize) -> Value {
        let mut bars = Vec::with_capacity(n);
        for i in 0..n {
            let base = 100.0 + i as f64;
            bars.push(json!({
                "ts": 1_000 + i as i64 * 300,
                "open": base,
                "high": base + 1.0,
                "low": base - 1.0,
                "close": base + 0.5,
                "volume": 1000.0
            }));
        }
        Value::Array(bars)
    }

    /// Oscillating series so fast/slow EMAs actually cross.
    fn wavy_bars(n: usize) -> Value {
        let mut bars = Vec::with_capacity(n);
        for i in 0..n {
            let close = 100.0 + 5.0 * ((i as f64) * 0.45).sin() + (i as f64) * 0.05;
            let open = close - 0.3 * ((i as f64) * 0.9).cos();
            bars.push(json!({
                "ts": 1_000 + i as i64 * 300,
                "open": open,
                "high": open.max(close) + 0.5,
                "low": open.min(close) - 0.5,
                "close": close,
                "volume": 1000.0
            }));
        }
        Value::Array(bars)
    }

    fn parse(out: &str) -> Value {
        serde_json::from_str(out).expect("handler output must be JSON")
    }

    #[test]
    fn version_action() {
        let (code, out) = handle(r#"{"action":"version"}"#);
        assert_eq!(code, 0);
        let v = parse(&out);
        assert_eq!(v["ok"], true);
        assert_eq!(v["name"], "mp-engine");
        assert!(v["version"].is_string());
    }

    #[test]
    fn backtest_ema_cross_ok() {
        let req = json!({
            "action": "backtest",
            "bars": wavy_bars(60),
            "strategy": {"type": "ema_cross", "fast": 3, "slow": 5, "qty": 10.0},
            "config": {"initial_equity": 50000.0, "slippage_bps": 1.0, "segment": "futures"}
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 0, "out={out}");
        let v = parse(&out);
        assert_eq!(v["ok"], true);
        let rep = &v["report"];
        assert!(rep["final_equity"].as_f64().unwrap() > 0.0);
        assert!(rep["trades"].is_array());
        assert!(
            !rep["trades"].as_array().unwrap().is_empty(),
            "expected at least one trade: {out}"
        );
        assert!(rep["total_costs"].as_f64().unwrap() > 0.0);
        assert!(rep["equity_curve"].as_array().unwrap().len() == 60);
    }

    #[test]
    fn backtest_buy_and_hold_ok() {
        let req = json!({
            "action": "backtest",
            "bars": rising_bars(10),
            "strategy": {"type": "buy_and_hold", "qty": 5.0},
            "config": {"segment": "options"}
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 0, "out={out}");
        let v = parse(&out);
        assert_eq!(v["ok"], true);
        assert_eq!(v["report"]["trades"].as_array().unwrap().len(), 1);
    }

    /// Bars from 2026-04-01 09:15 IST onward (nse-fno-2026-04 schedule).
    fn apr26_bars(n: usize) -> Value {
        let start = 1_774_981_800 + 9 * 900; // 2026-04-01 02:15 IST (same IST day → nse-fno-2026-04)
        let mut bars = Vec::with_capacity(n);
        for i in 0..n {
            let base = 100.0 + i as f64;
            bars.push(json!({
                "ts": start + i as i64 * 300,
                "open": base,
                "high": base + 1.0,
                "low": base - 1.0,
                "close": base + 0.5,
                "volume": 1000.0
            }));
        }
        Value::Array(bars)
    }

    #[test]
    fn backtest_v2_report_shape_and_contract_mode() {
        let bars = apr26_bars(8);
        let last_ts = bars.as_array().unwrap().last().unwrap()["ts"]
            .as_i64()
            .unwrap();
        let req = json!({
            "action": "backtest",
            "bars": bars,
            "strategy": {"type": "buy_and_hold"},
            "config": {
                "initial_equity": 200000.0,
                "slippage_bps": 1.0,
                "segment": "futures",
                "contract": {"expiry_ts": last_ts, "lots": 2, "lot_size": 50.0}
            }
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 0, "out={out}");
        let v = parse(&out);
        let rep = &v["report"];
        assert_eq!(rep["version"], "backtest-v2");
        assert!(rep["engine_version"].is_string());
        assert!(rep["assumptions"].as_array().unwrap().len() >= 4);
        assert_eq!(rep["execution"]["cost_schedule"], "auto");
        assert_eq!(
            rep["execution"]["cost_schedules_used"],
            json!(["nse-fno-2026-04"])
        );
        // Contract sizing: 2 lots × 50 = 100 units, settled at expiry close.
        let trades = rep["trades"].as_array().unwrap();
        assert_eq!(trades.len(), 1);
        assert_eq!(trades[0]["qty"], 100.0);
        assert_eq!(trades[0]["fills"], 2);
        assert!(trades[0]["entry_cost"].as_f64().unwrap() > 0.0);
        assert_eq!(rep["contract"]["expiry_ts"], last_ts);
        assert_eq!(rep["contract"]["lots"], 2);
        assert_eq!(rep["contract"]["lot_size"], 50.0);
        assert_eq!(rep["contract"]["expired_in_position"], true);
        assert!(rep["warnings"]
            .as_array()
            .unwrap()
            .iter()
            .any(|w| w.as_str().unwrap().contains("expiry session close")));
        // Cost breakdown reconciles with totals.
        let breakdown = &rep["cost_breakdown"];
        let sum: f64 = [
            "brokerage",
            "stt",
            "exchange_txn",
            "stamp_duty",
            "sebi_fee",
            "gst",
        ]
        .iter()
        .map(|k| breakdown[*k].as_f64().unwrap())
        .sum();
        assert!((sum - rep["total_costs"].as_f64().unwrap()).abs() < 1e-9);
        assert_eq!(breakdown["brokerage"], 40.0);
        let friction =
            rep["total_costs"].as_f64().unwrap() + rep["slippage_cost"].as_f64().unwrap();
        assert!((friction - rep["total_friction"].as_f64().unwrap()).abs() < 1e-9);
        assert!(rep["slippage_cost"].as_f64().unwrap() > 0.0);
    }

    #[test]
    fn backtest_v2_rejects_bad_cost_liquidity_and_contract_config() {
        let bars = apr26_bars(6);
        let last_ts = bars.as_array().unwrap().last().unwrap()["ts"]
            .as_i64()
            .unwrap();
        let contract = json!({"expiry_ts": last_ts, "lots": 1, "lot_size": 50.0});
        let cases: Vec<(Value, &str)> = vec![
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold","qty":5.0},
                       "config":{"contract":contract.clone()}}),
                "strategy.qty must be omitted",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold"},
                       "config":{"qty":5.0,"contract":contract.clone()}}),
                "config.qty must be omitted",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold"}}),
                "strategy.qty is required",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold","qty":5.0},
                       "config":{"cost_schedule":"nse-fno-1999"}}),
                "unknown schedule",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold","qty":5.0},
                       "config":{"cost_overrides":{"stt_futures_sell":-0.1}}}),
                "stt_futures_sell",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold","qty":5.0},
                       "config":{"cost_overrides":{"gst":1.5}}}),
                "gst",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold","qty":5.0},
                       "config":{"cost_overrides":{"brokerage_per_order":2000000.0}}}),
                "brokerage_per_order",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold","qty":5.0},
                       "config":{"cost_overrides":{"bogus":1.0}}}),
                "invalid request JSON",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold","qty":5.0},
                       "config":{"max_participation_pct":0.0}}),
                "max_participation_pct",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold","qty":5.0},
                       "config":{"max_participation_pct":100.5}}),
                "max_participation_pct",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold"},
                       "config":{"contract":{"expiry_ts":last_ts - 1000,"lots":1,"lot_size":50.0}}}),
                "beyond contract expiry",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold"},
                       "config":{"contract":{"expiry_ts":last_ts,"lots":0,"lot_size":50.0}}}),
                "lots",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold"},
                       "config":{"contract":{"expiry_ts":last_ts,"lots":1}}}),
                "lot_size is required",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold"},
                       "config":{"contract":{"expiry_ts":last_ts,"lots":1,"lot_size":50.0,
                                             "lot_changes":[{"from_ts":last_ts - 10,"lot_size":75.0},
                                                            {"from_ts":last_ts - 20,"lot_size":80.0}]}}}),
                "strictly increasing",
            ),
            (
                json!({"action":"walkforward","bars":wavy_bars(40),"config":{"contract":contract},
                       "walkforward":{"train_bars":20,"test_bars":10}}),
                "not supported in walk-forward",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold","qty":5.0},
                       "config":{"exchange":"NYSE"}}),
                "config.exchange: unknown exchange",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold","qty":5.0},
                       "config":{"exchange":"NSE","commodity_class":"agri"}}),
                "only valid with config.exchange MCX",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold","qty":5.0},
                       "config":{"exchange":"MCX","commodity_class":"energy"}}),
                "config.commodity_class: unknown class",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold","qty":5.0},
                       "config":{"exchange":"MCX","cost_schedule":"nse-fno-2026-04"}}),
                "applies to market equity_fno",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold","qty":5.0},
                       "config":{"exchange":"MCX","commodity_class":"agri",
                                 "cost_schedule":"mcx-com-2026-04"}}),
                "applies to market mcx_non_agri",
            ),
            (
                json!({"action":"backtest","bars":bars,"strategy":{"type":"buy_and_hold","qty":5.0},
                       "config":{"exchange":"NSE","cost_schedule":"mcx-com-2026-04"}}),
                "applies to market mcx_non_agri",
            ),
        ];
        for (req, needle) in cases {
            let (code, out) = handle(&req.to_string());
            assert_eq!(code, 1, "expected rejection for {req}: {out}");
            let err = parse(&out)["error"].as_str().unwrap_or("").to_string();
            assert!(
                err.contains(needle),
                "error {err:?} should mention {needle:?}"
            );
        }
    }

    #[test]
    fn backtest_v2_wires_overrides_participation_and_pinned_schedule() {
        // Overrides: zero the flat brokerage and futures STT.
        let req = json!({
            "action": "backtest",
            "bars": rising_bars(10),
            "strategy": {"type": "buy_and_hold", "qty": 10.0},
            "config": {
                "segment": "futures",
                "cost_overrides": {"brokerage_per_order": 0.0, "stt_futures_sell": 0.0}
            }
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 0, "out={out}");
        let v = parse(&out);
        let rep = &v["report"];
        assert_eq!(rep["cost_breakdown"]["brokerage"], 0.0);
        assert_eq!(rep["cost_breakdown"]["stt"], 0.0);
        assert_eq!(
            rep["execution"]["cost_overrides"]["brokerage_per_order"],
            0.0
        );
        assert_eq!(rep["execution"]["cost_overrides"]["stt_futures_sell"], 0.0);
        // Auto schedule for 1970 bars is the earliest modelled schedule.
        assert_eq!(
            rep["execution"]["cost_schedules_used"],
            json!(["nse-fno-2023-04"])
        );
        assert!(rep["assumptions"]
            .as_array()
            .unwrap()
            .iter()
            .any(|a| a.as_str().unwrap().contains("overrides")));

        // Participation cap 0.25% of 1000 = 2.5 units per bar → 10 units need 4 entry fills.
        let req = json!({
            "action": "backtest",
            "bars": rising_bars(10),
            "strategy": {"type": "buy_and_hold", "qty": 10.0},
            "config": {
                "max_participation_pct": 0.25,
                "cost_schedule": "nse-fno-2024-10"
            }
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 0, "out={out}");
        let v = parse(&out);
        let rep = &v["report"];
        assert_eq!(rep["execution"]["max_participation_pct"], 0.25);
        assert_eq!(rep["execution"]["cost_schedule"], "nse-fno-2024-10");
        assert_eq!(
            rep["execution"]["cost_schedules_used"],
            json!(["nse-fno-2024-10"])
        );
        assert_eq!(rep["execution"]["fills"], 5);
        assert_eq!(rep["cost_breakdown"]["brokerage"], 100.0);
        let t = &rep["trades"][0];
        assert_eq!(t["qty"], 10.0);
        assert_eq!(t["fills"], 5);
        assert!(rep["warnings"]
            .as_array()
            .unwrap()
            .iter()
            .any(|w| w.as_str().unwrap().contains("truncated")));
        assert!(rep["warnings"]
            .as_array()
            .unwrap()
            .iter()
            .any(|w| w.as_str().unwrap().contains("forced exit")));
    }

    #[test]
    fn backtest_mcx_exchange_and_commodity_class_wire_market() {
        // Non-agri MCX futures: exchange "MCX" (case/space tolerant) picks mcx-com-2026-04.
        let req = json!({
            "action": "backtest",
            "bars": apr26_bars(8),
            "strategy": {"type": "buy_and_hold", "qty": 100.0},
            "config": {"exchange": " mcx ", "segment": "futures"}
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 0, "out={out}");
        let v = parse(&out);
        let rep = &v["report"];
        assert_eq!(rep["execution"]["market"], "mcx_non_agri");
        assert_eq!(
            rep["execution"]["cost_schedules_used"],
            json!(["mcx-com-2026-04"])
        );
        assert!(rep["cost_breakdown"]["stt"].as_f64().unwrap() > 0.0);
        assert!(rep["assumptions"].as_array().unwrap().iter().any(|a| a
            .as_str()
            .unwrap()
            .contains("MCX commodity schedules (non-agri")));

        // Agri MCX: CTT exempt, agri schedule used, pinned schedule accepted.
        let req = json!({
            "action": "backtest",
            "bars": apr26_bars(8),
            "strategy": {"type": "buy_and_hold", "qty": 100.0},
            "config": {"exchange": "MCX", "commodity_class": "agri", "segment": "futures",
                       "cost_schedule": "mcx-com-agri-2026-04"}
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 0, "out={out}");
        let v = parse(&out);
        let rep = &v["report"];
        assert_eq!(rep["execution"]["market"], "mcx_agri");
        assert_eq!(rep["execution"]["cost_schedule"], "mcx-com-agri-2026-04");
        assert_eq!(
            rep["execution"]["cost_schedules_used"],
            json!(["mcx-com-agri-2026-04"])
        );
        assert_eq!(rep["cost_breakdown"]["stt"], 0.0);

        // Walk-forward forwards the market into every window.
        let req = json!({
            "action": "walkforward",
            "bars": wavy_bars(40),
            "config": {"exchange": "MCX", "segment": "futures", "qty": 10.0,
                       "cost_schedule": "mcx-com-2026-04"},
            "walkforward": {"train_bars": 20, "test_bars": 10}
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 0, "out={out}");
    }

    #[test]
    fn rejects_invalid_strategy_and_unknown_action() {
        let bad = json!({
            "action": "backtest",
            "bars": rising_bars(10),
            "strategy": {"type": "ema_cross", "fast": 9, "slow": 5, "qty": 1.0}
        });
        let (code, out) = handle(&bad.to_string());
        assert_eq!(code, 1);
        let v = parse(&out);
        assert_eq!(v["ok"], false);
        assert!(v["error"].as_str().unwrap().contains("slow"));

        let (code, out) = handle(r#"{"action":"nope"}"#);
        assert_eq!(code, 1);
        assert_eq!(parse(&out)["ok"], false);

        let (code, out) = handle("not json");
        assert_eq!(code, 1);
        assert_eq!(parse(&out)["ok"], false);
    }

    #[test]
    fn rejects_bad_bars_and_segment() {
        let mut bars = rising_bars(10);
        bars[3]["high"] = json!(1.0); // below low
        let req = json!({
            "action": "backtest",
            "bars": bars,
            "strategy": {"type": "buy_and_hold", "qty": 1.0}
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 1);
        assert!(parse(&out)["error"].as_str().unwrap().contains("high/low"));

        let req = json!({
            "action": "backtest",
            "bars": rising_bars(10),
            "strategy": {"type": "buy_and_hold", "qty": 1.0},
            "config": {"segment": "commodities"}
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 1);
        assert!(parse(&out)["error"].as_str().unwrap().contains("segment"));
    }

    #[test]
    fn regime_action_ok() {
        let req = json!({
            "action": "regime",
            "bars": rising_bars(60),
            "regime": {"min_dwell_bars": 3, "confidence_threshold": 0.55, "exchange": "nse"}
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 0, "out={out}");
        let v = parse(&out);
        assert_eq!(v["ok"], true);
        let rep = &v["report"];
        assert_eq!(rep["version"], "regime-v1");
        assert_eq!(rep["bars"], 60);
        assert_eq!(rep["timeline"].as_array().unwrap().len(), 60);
        let dims = rep["snapshot"]["dimensions"].as_array().unwrap();
        assert_eq!(dims.len(), 4);
        assert_eq!(dims[0]["name"], "trend");
        assert_eq!(dims[0]["state"], "trend-up");
        assert!(dims[0]["confidence"].as_f64().unwrap() > 0.0);
    }

    #[test]
    fn regime_rejects_bad_input() {
        let req = json!({"action": "regime", "bars": []});
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 1);
        assert!(parse(&out)["error"]
            .as_str()
            .unwrap()
            .contains("at least 1"));

        let req = json!({
            "action": "regime",
            "bars": rising_bars(10),
            "regime": {"confidence_threshold": 1.5}
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 1);
        assert!(parse(&out)["error"]
            .as_str()
            .unwrap()
            .contains("confidence_threshold"));

        let req = json!({
            "action": "regime",
            "bars": rising_bars(10),
            "regime": {"exchange": "nyse"}
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 1);
        assert!(parse(&out)["error"].as_str().unwrap().contains("exchange"));

        let req = json!({
            "action": "regime",
            "bars": rising_bars(10),
            "regime": {"min_dwell_bars": 0}
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 1);
        assert!(parse(&out)["error"]
            .as_str()
            .unwrap()
            .contains("min_dwell_bars"));
    }

    #[test]
    fn walkforward_action_ok() {
        let req = json!({
            "action": "walkforward",
            "bars": wavy_bars(90),
            "config": {"initial_equity": 200000.0, "qty": 10.0, "slippage_bps": 1.0, "segment": "futures"},
            "walkforward": {"train_bars": 30, "test_bars": 15, "fast_grid": [3, 5], "slow_grid": [8, 13]}
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 0, "out={out}");
        let v = parse(&out);
        assert_eq!(v["ok"], true);
        let rep = &v["report"];
        assert_eq!(rep["version"], "walkforward-v2");
        assert_eq!(rep["windows"].as_array().unwrap().len(), 4);
        assert_eq!(rep["oos_equity_curve"].as_array().unwrap().len(), 60);
        assert_eq!(rep["candidates_per_window"], 4);
        assert_eq!(rep["total_bars"], 90);
        assert_eq!(rep["oos_bars"], 60);
        assert!(rep["oos"]["final_equity"].as_f64().unwrap() > 0.0);
        assert!(rep["benchmark"]["final_equity"].as_f64().unwrap() > 0.0);
        let w0 = &rep["windows"][0];
        assert_eq!(w0["index"], 0);
        assert_eq!(w0["train_bars"], 30);
        assert_eq!(w0["test_bars"], 15);
        assert!(w0["fast"].as_u64().unwrap() < w0["slow"].as_u64().unwrap());
    }

    #[test]
    fn walkforward_defaults_grids_and_rejects_bad_input() {
        // Omitted grids use the engine defaults (fast [3,5,8,13] × slow [13,21,34]);
        // with train_bars 40 the valid pairs are all except fast=13/slow=13 → 11.
        let req = json!({
            "action": "walkforward",
            "bars": wavy_bars(120),
            "config": {"qty": 5.0},
            "walkforward": {"train_bars": 40, "test_bars": 20}
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 0, "out={out}");
        let v = parse(&out);
        assert_eq!(v["report"]["candidates_per_window"], 11);
        assert_eq!(v["report"]["windows"].as_array().unwrap().len(), 4);

        let cases = [
            json!({"action":"walkforward","bars":wavy_bars(20),"walkforward":{"test_bars":5}}),
            json!({"action":"walkforward","bars":wavy_bars(20),"walkforward":{"train_bars":10}}),
            json!({"action":"walkforward","bars":wavy_bars(20),"walkforward":{"train_bars":10,"test_bars":5,"fast_grid":[]}}),
            json!({"action":"walkforward","bars":wavy_bars(20),"walkforward":{"train_bars":10,"test_bars":5,"fast_grid":[3],"slow_grid":[40]}}),
            json!({"action":"walkforward","bars":wavy_bars(10),"walkforward":{"train_bars":10,"test_bars":5,"fast_grid":[3],"slow_grid":[5]}}),
        ];
        for req in cases {
            let (code, out) = handle(&req.to_string());
            assert_eq!(code, 1, "expected rejection: {out}");
            assert_eq!(parse(&out)["ok"], false);
        }

        let req = json!({
            "action": "walkforward",
            "bars": wavy_bars(20),
            "walkforward": {"train_bars": 10, "test_bars": 5},
            "config": {"qty": 5.0, "segment": "commodities"}
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 1);
        assert!(parse(&out)["error"].as_str().unwrap().contains("segment"));
    }

    #[test]
    fn payoff_action_ok() {
        // Bull call spread with IVs and 7 days to expiry: expiry shape plus Greeks
        // and a 3-column scenario matrix.
        let req = json!({
            "action": "payoff",
            "payoff": {
                "spot": 100.0,
                "price_range_pct": 20.0,
                "price_steps": 9,
                "days_to_expiry": 7.0,
                "iv_shift_pct": 10.0,
                "legs": [
                    {"action": "long", "type": "ce", "strike": 100.0, "premium": 6.0, "qty": 1.0, "iv": 0.15},
                    {"action": "sell", "type": "call", "strike": 105.0, "premium": 2.0, "qty": 1.0, "iv": 0.15}
                ]
            }
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 0, "out={out}");
        let v = parse(&out);
        assert_eq!(v["ok"], true);
        let rep = &v["report"];
        assert_eq!(rep["version"], "payoff-v1");
        assert_eq!(rep["expiry"].as_array().unwrap().len(), 9);
        assert!((rep["net_premium"].as_f64().unwrap() - 4.0).abs() < 1e-9);
        assert!((rep["max_profit"].as_f64().unwrap() - 1.0).abs() < 1e-9);
        assert!((rep["max_loss"].as_f64().unwrap() + 4.0).abs() < 1e-9);
        assert_eq!(rep["unbounded_profit"], false);
        assert_eq!(rep["unbounded_loss"], false);
        assert_eq!(rep["breakevens"], json!([104.0]));
        assert!(rep["assumptions"].as_array().unwrap().len() >= 4);
        assert!(rep["greeks"]["net"]["delta"].as_f64().unwrap() > 0.0);
        assert_eq!(rep["greeks"]["legs"].as_array().unwrap().len(), 2);
        assert_eq!(rep["scenarios"]["iv_shifts_pct"], json!([-10.0, 0.0, 10.0]));
        assert_eq!(rep["scenarios"]["pnl"].as_array().unwrap().len(), 9);
        assert_eq!(rep["scenarios"]["pnl"][0].as_array().unwrap().len(), 3);

        // Expiry-only short straddle: unbounded loss is reported as null.
        let req = json!({
            "action": "payoff",
            "payoff": {
                "spot": 100.0,
                "legs": [
                    {"action": "sell", "type": "ce", "strike": 100.0, "premium": 5.0, "qty": 1.0},
                    {"action": "sell", "type": "pe", "strike": 100.0, "premium": 4.0, "qty": 1.0}
                ]
            }
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 0, "out={out}");
        let v = parse(&out);
        let rep = &v["report"];
        assert_eq!(rep["unbounded_loss"], true);
        assert!(rep["max_loss"].is_null());
        assert!(
            rep["unbounded_profit"] == false && rep["max_profit"].as_f64().unwrap() > 9.0 - 1e-9
        );
        assert!(rep["greeks"].is_null() && rep["scenarios"].is_null());
        let be = rep["breakevens"].as_array().unwrap();
        assert_eq!(be.len(), 2);
        assert!((be[0].as_f64().unwrap() - 91.0).abs() < 1e-9);
        assert!((be[1].as_f64().unwrap() - 109.0).abs() < 1e-9);
    }

    #[test]
    fn payoff_rejects_bad_input() {
        let cases = [
            json!({"action": "payoff"}),
            json!({"action": "payoff", "payoff": {"spot": 100.0, "legs": []}}),
            json!({"action": "payoff", "payoff": {"spot": 100.0, "legs": [
                {"action": "buy", "type": "straddle", "strike": 100.0, "premium": 5.0, "qty": 1.0}
            ]}}),
            json!({"action": "payoff", "payoff": {"spot": 100.0, "legs": [
                {"action": "buy", "type": "call", "strike": -5.0, "premium": 5.0, "qty": 1.0}
            ]}}),
            json!({"action": "payoff", "payoff": {"spot": 100.0, "price_steps": 2, "legs": [
                {"action": "buy", "type": "call", "strike": 100.0, "premium": 5.0, "qty": 1.0}
            ]}}),
            json!({"action": "payoff", "payoff": {"spot": 100.0, "days_to_expiry": 5.0, "days_passed": 6.0, "legs": [
                {"action": "buy", "type": "call", "strike": 100.0, "premium": 5.0, "qty": 1.0}
            ]}}),
        ];
        for req in cases {
            let (code, out) = handle(&req.to_string());
            assert_eq!(code, 1, "expected rejection for {req}: {out}");
            assert_eq!(parse(&out)["ok"], false);
        }
    }

    #[test]
    fn indicators_action_ok() {
        let req = json!({
            "action": "indicators",
            "bars": rising_bars(60),
            "indicators": [
                {"type": "sma", "period": 5},
                {"type": "ema", "period": 12},
                {"type": "rsi", "period": 14},
                {"type": "atr", "period": 14},
                {"type": "bollinger", "period": 20},
                {"type": "macd"},
                {"type": "vwap"}
            ]
        });
        let (code, out) = handle(&req.to_string());
        assert_eq!(code, 0, "out={out}");
        let v = parse(&out);
        assert_eq!(v["ok"], true);
        let rep = &v["report"];
        assert_eq!(rep["version"], "indicators-v1");
        assert_eq!(rep["bars"], 60);
        let series = rep["series"].as_array().unwrap();
        assert_eq!(series.len(), 7);

        // SMA(5) over closes 100.5..159.5: 4 leading nulls, then mean(100.5..104.5) = 102.5.
        assert_eq!(series[0]["type"], "sma");
        assert_eq!(series[0]["params"], json!({"period": 5}));
        let sma_line = &series[0]["lines"][0];
        assert_eq!(sma_line["name"], "value");
        let sma_vals = sma_line["values"].as_array().unwrap();
        assert_eq!(sma_vals.len(), 60);
        assert!(sma_vals[3].is_null());
        assert!((sma_vals[4].as_f64().unwrap() - 102.5).abs() < 1e-9);
        assert!((sma_line["latest"].as_f64().unwrap() - 157.5).abs() < 1e-9);

        // RSI of a strictly rising series saturates at 100.
        assert_eq!(series[2]["type"], "rsi");
        assert!((series[2]["lines"][0]["latest"].as_f64().unwrap() - 100.0).abs() < 1e-9);

        // ATR is undefined before index `period` and defined at `period`.
        let atr_line = &series[3]["lines"][0];
        let atr_vals = atr_line["values"].as_array().unwrap();
        assert!(atr_vals[13].is_null());
        assert!(atr_vals[14].is_number());

        // Bollinger emits middle/upper/lower bands in that order.
        let names: Vec<&str> = series[4]["lines"]
            .as_array()
            .unwrap()
            .iter()
            .map(|l| l["name"].as_str().unwrap())
            .collect();
        assert_eq!(names, vec!["middle", "upper", "lower"]);
        assert_eq!(series[4]["params"], json!({"period": 20, "stddev": 2.0}));
        let upper = series[4]["lines"][1]["latest"].as_f64().unwrap();
        let middle = series[4]["lines"][0]["latest"].as_f64().unwrap();
        let lower = series[4]["lines"][2]["latest"].as_f64().unwrap();
        assert!(upper > middle && middle > lower);

        // MACD defaults to 12/26/9; the MACD line starts at index slow - 1 = 25.
        assert_eq!(
            series[5]["params"],
            json!({"fast": 12, "slow": 26, "signal": 9})
        );
        let macd_vals = series[5]["lines"][0]["values"].as_array().unwrap();
        assert!(macd_vals[24].is_null());
        assert!(macd_vals[25].is_number());

        // VWAP over the rising series sits inside the price range.
        assert_eq!(series[6]["type"], "vwap");
        assert_eq!(series[6]["params"], json!({}));
        let vwap_latest = series[6]["lines"][0]["latest"].as_f64().unwrap();
        assert!(vwap_latest > 100.5 && vwap_latest < 159.5);
    }

    #[test]
    fn indicators_rejects_bad_input() {
        let too_many = json!({
            "action": "indicators",
            "bars": rising_bars(10),
            "indicators": vec![json!({"type": "sma", "period": 5}); 13]
        });
        let missing_period = json!({
            "action": "indicators",
            "bars": rising_bars(10),
            "indicators": [{"type": "sma"}]
        });
        let cases = [
            json!({"action": "indicators", "bars": rising_bars(10)}),
            json!({"action": "indicators", "bars": rising_bars(10), "indicators": []}),
            json!({"action": "indicators", "bars": [], "indicators": [{"type": "vwap"}]}),
            json!({"action": "indicators", "bars": rising_bars(10), "indicators": [{"type": "sma", "period": 0}]}),
            json!({"action": "indicators", "bars": rising_bars(10), "indicators": [{"type": "ema", "period": 501}]}),
            json!({"action": "indicators", "bars": rising_bars(10), "indicators": [{"type": "bollinger", "period": 5, "stddev": -1.0}]}),
            json!({"action": "indicators", "bars": rising_bars(10), "indicators": [{"type": "macd", "fast": 26, "slow": 12}]}),
            json!({"action": "indicators", "bars": rising_bars(10), "indicators": [{"type": "wma", "period": 5}]}),
            too_many,
            missing_period,
        ];
        for req in cases {
            let (code, out) = handle(&req.to_string());
            assert_eq!(code, 1, "expected rejection for {req}: {out}");
            assert_eq!(parse(&out)["ok"], false);
        }
    }
}
