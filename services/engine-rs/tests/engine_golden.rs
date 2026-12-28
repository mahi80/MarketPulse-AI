//! Independent golden-vector tests for the compute engine.
//!
//! `golden/engine_vectors.json` is produced outside the Rust engine by
//! `golden/gen_engine_golden.py` (plain Python standard library math and a
//! standalone re-implementation of the documented rules). The fixture covers
//! the exchange calendar/expiry/session rules, effective-dated Indian charge
//! schedules, Black-Scholes-Merton Greeks and implied vol, option payoff
//! analytics, and backtest position accounting (slippage, partial fills,
//! zero-volume bars, force-close, IST expiry settlement, lot-size revisions,
//! schedule switching, overrides, drawdown and cost breakdowns).

use std::collections::BTreeMap;

use chrono::{NaiveDate, NaiveDateTime};
use mp_engine::backtest::{
    run, validate_contract, BacktestConfig, Bar, ContractSpec, LotChange, Order, Strategy,
    UnitsSpec,
};
use mp_engine::calendar::{Exchange, HolidayCalendar};
use mp_engine::costs::{
    find_schedule, leg_cost, round_trip, schedule_for, CostConfig, CostMarket, CostOverrides,
    Segment, Side,
};
use mp_engine::greeks::{greeks, implied_vol, BsmInput, Greeks};
use mp_engine::payoff::{run_payoff, Leg, PayoffConfig};
use serde::Deserialize;
use serde_json::Value;

const GOLDEN: &str = include_str!("golden/engine_vectors.json");

#[derive(Deserialize)]
struct Tolerance {
    costs_abs: f64,
    greeks_rel: f64,
    payoff_abs: f64,
    backtest_rel: f64,
}

#[derive(Deserialize)]
struct Root {
    tolerance: Tolerance,
    calendar: CalendarFixture,
    costs: CostsFixture,
    greeks: GreeksFixture,
    payoff: PayoffFixture,
    backtests: BacktestsFixture,
}

fn assert_close(actual: f64, expected: f64, rel: f64, label: &str) {
    let tol = rel * expected.abs().max(1.0);
    assert!(
        (actual - expected).abs() <= tol,
        "{label}: got {actual}, expected {expected} (diff {:e} > tol {tol:e})",
        (actual - expected).abs()
    );
}

fn assert_abs(actual: f64, expected: f64, abs_tol: f64, label: &str) {
    assert!(
        (actual - expected).abs() <= abs_tol,
        "{label}: got {actual}, expected {expected} (diff {:e} > tol {abs_tol:e})",
        (actual - expected).abs()
    );
}

fn parse_exchange(s: &str) -> Exchange {
    match s {
        "nse" => Exchange::Nse,
        "bse" => Exchange::Bse,
        other => panic!("unknown exchange {other}"),
    }
}

fn parse_segment(s: &str) -> Segment {
    match s {
        "options" => Segment::Options,
        "futures" => Segment::Futures,
        other => panic!("unknown segment {other}"),
    }
}

fn parse_side(s: &str) -> Side {
    match s {
        "buy" => Side::Buy,
        "sell" => Side::Sell,
        other => panic!("unknown side {other}"),
    }
}

// ---------------------------------------------------------------------------
// Calendar
// ---------------------------------------------------------------------------
#[derive(Deserialize)]
struct CalendarFixture {
    holidays: Vec<String>,
    cases: Vec<CalCase>,
    session_cases: Vec<SessionCase>,
}

#[derive(Deserialize)]
struct CalCase {
    exchange: String,
    date: String,
    is_trading_day: bool,
    weekly_expiry: String,
    is_weekly_expiry: bool,
    is_monthly_expiry: bool,
}

#[derive(Deserialize)]
struct SessionCase {
    datetime: String,
    market_open: bool,
    pre_open: bool,
    minutes_since_open: i64,
    near_close_window: i64,
    near_close: bool,
}

fn parse_date(s: &str) -> NaiveDate {
    NaiveDate::parse_from_str(s, "%Y-%m-%d").unwrap_or_else(|e| panic!("bad date {s}: {e}"))
}

fn parse_dt(s: &str) -> NaiveDateTime {
    NaiveDateTime::parse_from_str(s, "%Y-%m-%d %H:%M")
        .unwrap_or_else(|e| panic!("bad datetime {s}: {e}"))
}

fn check_calendar(c: &CalendarFixture) {
    let cal = HolidayCalendar::new(c.holidays.iter().map(|s| parse_date(s)));
    for case in &c.cases {
        let d = parse_date(&case.date);
        let exch = parse_exchange(&case.exchange);
        let label = format!("calendar {} {}", case.exchange, case.date);
        assert_eq!(
            cal.is_trading_day(d),
            case.is_trading_day,
            "{label} trading"
        );
        assert_eq!(
            cal.weekly_expiry_for_week(exch, d),
            parse_date(&case.weekly_expiry),
            "{label} weekly_expiry"
        );
        assert_eq!(
            cal.is_weekly_expiry(exch, d),
            case.is_weekly_expiry,
            "{label} is_weekly_expiry"
        );
        assert_eq!(
            cal.is_monthly_expiry(exch, d),
            case.is_monthly_expiry,
            "{label} is_monthly_expiry"
        );
    }
    for case in &c.session_cases {
        let at = parse_dt(&case.datetime);
        let label = format!("session {}", case.datetime);
        assert_eq!(
            cal.is_market_open(Exchange::Nse, at),
            case.market_open,
            "{label} market_open"
        );
        assert_eq!(
            cal.is_pre_open(Exchange::Bse, at),
            case.pre_open,
            "{label} pre_open"
        );
        assert_eq!(
            HolidayCalendar::minutes_since_open(at),
            case.minutes_since_open,
            "{label} minutes_since_open"
        );
        assert_eq!(
            HolidayCalendar::is_near_close(at, case.near_close_window),
            case.near_close,
            "{label} near_close"
        );
    }
}

// ---------------------------------------------------------------------------
// Costs
// ---------------------------------------------------------------------------
#[derive(Deserialize)]
struct CostConfigFixture {
    brokerage_per_order: f64,
    stt_options_sell: f64,
    stt_futures_sell: f64,
    exchange_txn_options: f64,
    exchange_txn_futures: f64,
    stamp_duty_options_buy: f64,
    stamp_duty_futures_buy: f64,
    sebi_fee: f64,
    gst: f64,
}

impl CostConfigFixture {
    fn to_config(&self) -> CostConfig {
        CostConfig {
            brokerage_per_order: self.brokerage_per_order,
            stt_options_sell: self.stt_options_sell,
            stt_futures_sell: self.stt_futures_sell,
            exchange_txn_options: self.exchange_txn_options,
            exchange_txn_futures: self.exchange_txn_futures,
            stamp_duty_options_buy: self.stamp_duty_options_buy,
            stamp_duty_futures_buy: self.stamp_duty_futures_buy,
            sebi_fee: self.sebi_fee,
            gst: self.gst,
        }
    }
}

#[derive(Deserialize)]
struct ScheduleFixture {
    id: String,
    market: String,
    effective_from_ts: i64,
    config: CostConfigFixture,
}

#[derive(Deserialize)]
struct SelectionCase {
    market: String,
    ts: i64,
    schedule_id: String,
}

#[derive(Deserialize)]
struct BreakdownFixture {
    brokerage: f64,
    stt: f64,
    exchange_txn: f64,
    stamp_duty: f64,
    sebi_fee: f64,
    gst: f64,
}

impl BreakdownFixture {
    fn check(&self, actual: &mp_engine::costs::CostBreakdown, tol: f64, label: &str) {
        assert_abs(
            actual.brokerage,
            self.brokerage,
            tol,
            &format!("{label} brokerage"),
        );
        assert_abs(actual.stt, self.stt, tol, &format!("{label} stt"));
        assert_abs(
            actual.exchange_txn,
            self.exchange_txn,
            tol,
            &format!("{label} exchange_txn"),
        );
        assert_abs(
            actual.stamp_duty,
            self.stamp_duty,
            tol,
            &format!("{label} stamp_duty"),
        );
        assert_abs(
            actual.sebi_fee,
            self.sebi_fee,
            tol,
            &format!("{label} sebi_fee"),
        );
        assert_abs(actual.gst, self.gst, tol, &format!("{label} gst"));
    }
}

#[derive(Deserialize)]
struct LegCase {
    schedule_id: String,
    segment: String,
    side: String,
    turnover: f64,
    breakdown: BreakdownFixture,
    total: f64,
}

#[derive(Deserialize)]
struct RoundTripCase {
    schedule_id: String,
    segment: String,
    entry_price: f64,
    exit_price: f64,
    quantity: f64,
    breakdown: BreakdownFixture,
    total: f64,
}

#[derive(Deserialize)]
struct CostsFixture {
    schedules: Vec<ScheduleFixture>,
    selection: Vec<SelectionCase>,
    legs: Vec<LegCase>,
    round_trips: Vec<RoundTripCase>,
}

fn check_costs(c: &CostsFixture, tol: f64) {
    for s in &c.schedules {
        let got = find_schedule(&s.id).unwrap_or_else(|| panic!("missing schedule {}", s.id));
        assert_eq!(got.market.as_str(), s.market, "schedule {} market", s.id);
        assert_eq!(
            got.effective_from_ts, s.effective_from_ts,
            "schedule {} effective_from_ts",
            s.id
        );
        let want = s.config.to_config();
        assert_eq!(got.config, want, "schedule {} config", s.id);
    }
    for case in &c.selection {
        let market =
            CostMarket::parse(&case.market).unwrap_or_else(|| panic!("bad market {}", case.market));
        let got = schedule_for(market, case.ts);
        assert_eq!(
            got.id, case.schedule_id,
            "schedule_for({}, {})",
            case.market, case.ts
        );
    }
    for case in &c.legs {
        let sched = find_schedule(&case.schedule_id).unwrap();
        let got = leg_cost(
            &sched.config,
            parse_segment(&case.segment),
            parse_side(&case.side),
            case.turnover,
        );
        let label = format!("leg {} {} {}", case.schedule_id, case.segment, case.side);
        case.breakdown.check(&got, tol, &label);
        assert_abs(got.total(), case.total, tol, &format!("{label} total"));
    }
    for case in &c.round_trips {
        let sched = find_schedule(&case.schedule_id).unwrap();
        let got = round_trip(
            &sched.config,
            parse_segment(&case.segment),
            case.entry_price,
            case.exit_price,
            case.quantity,
        );
        let label = format!("round_trip {}", case.schedule_id);
        case.breakdown.check(&got, tol, &label);
        assert_abs(got.total(), case.total, tol, &format!("{label} total"));
    }
}

// ---------------------------------------------------------------------------
// Greeks
// ---------------------------------------------------------------------------
#[derive(Deserialize)]
struct BsmInputFixture {
    spot: f64,
    strike: f64,
    rate: f64,
    dividend_yield: f64,
    vol: f64,
    time_to_expiry: f64,
    is_call: bool,
}

impl BsmInputFixture {
    fn build(&self) -> BsmInput {
        BsmInput {
            spot: self.spot,
            strike: self.strike,
            rate: self.rate,
            dividend_yield: self.dividend_yield,
            vol: self.vol,
            time_to_expiry: self.time_to_expiry,
        }
    }
}

#[derive(Deserialize)]
struct GreeksExpected {
    price: f64,
    delta: f64,
    gamma: f64,
    vega: f64,
    theta: f64,
    rho: f64,
}

impl GreeksExpected {
    fn check(&self, actual: &Greeks, rel: f64, label: &str) {
        assert_close(actual.price, self.price, rel, &format!("{label} price"));
        assert_close(actual.delta, self.delta, rel, &format!("{label} delta"));
        assert_close(actual.gamma, self.gamma, rel, &format!("{label} gamma"));
        assert_close(actual.vega, self.vega, rel, &format!("{label} vega"));
        assert_close(actual.theta, self.theta, rel, &format!("{label} theta"));
        assert_close(actual.rho, self.rho, rel, &format!("{label} rho"));
    }
}

#[derive(Deserialize)]
struct GreekCase {
    input: BsmInputFixture,
    expected: GreeksExpected,
}

#[derive(Deserialize)]
struct IVCase {
    price: f64,
    spot: f64,
    strike: f64,
    rate: f64,
    dividend_yield: f64,
    time_to_expiry: f64,
    is_call: bool,
    #[serde(default)]
    vol: Option<f64>,
}

#[derive(Deserialize)]
struct GreeksFixture {
    cases: Vec<GreekCase>,
    implied_vol_cases: Vec<IVCase>,
    invalid_iv_cases: Vec<IVCase>,
}

fn check_greeks(g: &GreeksFixture, rel: f64) {
    for (i, case) in g.cases.iter().enumerate() {
        let got = greeks(&case.input.build(), case.input.is_call);
        case.expected.check(&got, rel, &format!("greeks case {i}"));
    }
    for (i, case) in g.implied_vol_cases.iter().enumerate() {
        let got = implied_vol(
            case.price,
            case.spot,
            case.strike,
            case.rate,
            case.dividend_yield,
            case.time_to_expiry,
            case.is_call,
        )
        .unwrap_or_else(|| panic!("implied_vol case {i} did not converge"));
        assert_abs(
            got,
            case.vol.expect("vol expected in round-trip case"),
            1e-4,
            &format!("implied_vol case {i}"),
        );
    }
    for (i, case) in g.invalid_iv_cases.iter().enumerate() {
        let got = implied_vol(
            case.price,
            case.spot,
            case.strike,
            case.rate,
            case.dividend_yield,
            case.time_to_expiry,
            case.is_call,
        );
        assert!(got.is_none(), "invalid iv case {i} returned {got:?}");
    }
}

// ---------------------------------------------------------------------------
// Payoff
// ---------------------------------------------------------------------------
#[derive(Debug, Deserialize)]
struct AggFixture {
    delta: f64,
    gamma: f64,
    vega: f64,
    theta: f64,
    rho: f64,
}

#[derive(Deserialize)]
struct PayoffExpected {
    net_premium: f64,
    max_profit: Option<f64>,
    max_loss: Option<f64>,
    unbounded_profit: bool,
    unbounded_loss: bool,
    breakevens: Vec<f64>,
    expiry_pnl: Vec<f64>,
    expiry_spot: Vec<f64>,
    #[serde(default)]
    greeks_net: Option<AggFixture>,
    #[serde(default)]
    scenario_value: Option<Vec<Vec<f64>>>,
    #[serde(default)]
    scenario_pnl: Option<Vec<Vec<f64>>>,
}

#[derive(Deserialize)]
struct PayoffCase {
    name: String,
    spot: f64,
    price_range_pct: f64,
    price_steps: usize,
    #[serde(default)]
    days_to_expiry: Option<f64>,
    #[serde(default)]
    days_passed: f64,
    iv_shift_pct: f64,
    rate: f64,
    dividend_yield: f64,
    legs: Vec<Leg>,
    expected: PayoffExpected,
}

#[derive(Deserialize)]
struct PayoffFixture {
    cases: Vec<PayoffCase>,
}

fn check_optional_close(actual: Option<f64>, expected: Option<f64>, abs_tol: f64, label: &str) {
    match (actual, expected) {
        (None, None) => {}
        (Some(a), Some(e)) => assert_abs(a, e, abs_tol, label),
        other => panic!("{label}: definedness mismatch {other:?}"),
    }
}

fn check_payoff(p: &PayoffFixture, abs_tol: f64, greeks_rel: f64) {
    for case in &p.cases {
        let mut cfg = PayoffConfig::new(case.spot, case.legs.clone());
        cfg.price_range_pct = case.price_range_pct;
        cfg.price_steps = case.price_steps;
        cfg.days_to_expiry = case.days_to_expiry;
        cfg.days_passed = case.days_passed;
        cfg.iv_shift_pct = case.iv_shift_pct;
        cfg.rate = case.rate;
        cfg.dividend_yield = case.dividend_yield;
        let rep = run_payoff(&cfg).unwrap_or_else(|e| panic!("{}: {e}", case.name));
        let label = &case.name;
        assert_eq!(
            rep.expiry.len(),
            case.expected.expiry_pnl.len(),
            "{label} expiry len"
        );
        assert_abs(
            rep.net_premium,
            case.expected.net_premium,
            abs_tol,
            &format!("{label} net_premium"),
        );
        check_optional_close(
            rep.max_profit,
            case.expected.max_profit,
            abs_tol,
            &format!("{label} max_profit"),
        );
        check_optional_close(
            rep.max_loss,
            case.expected.max_loss,
            abs_tol,
            &format!("{label} max_loss"),
        );
        assert_eq!(
            rep.unbounded_profit, case.expected.unbounded_profit,
            "{label} unbounded_profit"
        );
        assert_eq!(
            rep.unbounded_loss, case.expected.unbounded_loss,
            "{label} unbounded_loss"
        );
        assert_eq!(
            rep.breakevens.len(),
            case.expected.breakevens.len(),
            "{label} breakevens {rep:?}",
            rep = rep.breakevens
        );
        for (i, (got, want)) in rep
            .breakevens
            .iter()
            .zip(&case.expected.breakevens)
            .enumerate()
        {
            assert_abs(*got, *want, abs_tol, &format!("{label} breakeven[{i}]"));
        }
        for (i, (point, want_pnl)) in rep.expiry.iter().zip(&case.expected.expiry_pnl).enumerate() {
            assert_abs(
                point.spot,
                case.expected.expiry_spot[i],
                abs_tol,
                &format!("{label} spot[{i}]"),
            );
            assert_abs(point.pnl, *want_pnl, abs_tol, &format!("{label} pnl[{i}]"));
        }

        match (&rep.greeks, &case.expected.greeks_net) {
            (None, None) => {
                assert!(rep.scenarios.is_none(), "{label} scenarios without greeks");
            }
            (Some(block), Some(want)) => {
                assert_close(
                    block.net.delta,
                    want.delta,
                    greeks_rel,
                    &format!("{label} net delta"),
                );
                assert_close(
                    block.net.gamma,
                    want.gamma,
                    greeks_rel,
                    &format!("{label} net gamma"),
                );
                assert_close(
                    block.net.vega,
                    want.vega,
                    greeks_rel,
                    &format!("{label} net vega"),
                );
                assert_close(
                    block.net.theta,
                    want.theta,
                    greeks_rel,
                    &format!("{label} net theta"),
                );
                assert_close(
                    block.net.rho,
                    want.rho,
                    greeks_rel,
                    &format!("{label} net rho"),
                );
                let scenarios = rep.scenarios.as_ref().expect("scenario matrix");
                let want_value = case
                    .expected
                    .scenario_value
                    .as_ref()
                    .expect("scenario_value");
                let want_pnl = case.expected.scenario_pnl.as_ref().expect("scenario_pnl");
                assert_eq!(
                    scenarios.value.len(),
                    want_value.len(),
                    "{label} scenario rows"
                );
                for (row_idx, want_row) in want_value.iter().enumerate() {
                    assert_eq!(
                        scenarios.value[row_idx].len(),
                        want_row.len(),
                        "{label} row {row_idx} len"
                    );
                    for (col_idx, want) in want_row.iter().enumerate() {
                        assert_close(
                            scenarios.value[row_idx][col_idx],
                            *want,
                            greeks_rel,
                            &format!("{label} value[{row_idx}][{col_idx}]"),
                        );
                        assert_close(
                            scenarios.pnl[row_idx][col_idx],
                            want_pnl[row_idx][col_idx],
                            greeks_rel,
                            &format!("{label} pnl[{row_idx}][{col_idx}]"),
                        );
                    }
                }
            }
            other => panic!("{label}: greeks definedness mismatch {other:?}"),
        }
    }
}

// ---------------------------------------------------------------------------
// Backtests
// ---------------------------------------------------------------------------
#[derive(Deserialize, Default)]
struct OverridesFixture {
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

impl OverridesFixture {
    fn to_overrides(&self) -> CostOverrides {
        CostOverrides {
            brokerage_per_order: self.brokerage_per_order,
            stt_options_sell: self.stt_options_sell,
            stt_futures_sell: self.stt_futures_sell,
            exchange_txn_options: self.exchange_txn_options,
            exchange_txn_futures: self.exchange_txn_futures,
            stamp_duty_options_buy: self.stamp_duty_options_buy,
            stamp_duty_futures_buy: self.stamp_duty_futures_buy,
            sebi_fee: self.sebi_fee,
            gst: self.gst,
        }
    }
}

#[derive(Debug, Deserialize)]
struct LotChangeFixture {
    from_ts: i64,
    lot_size: f64,
}

#[derive(Deserialize)]
struct ContractFixture {
    expiry_ts: i64,
    lots: u32,
    lot_size: f64,
    #[serde(default)]
    lot_changes: Vec<LotChangeFixture>,
}

impl ContractFixture {
    fn to_spec(&self) -> ContractSpec {
        ContractSpec {
            expiry_ts: self.expiry_ts,
            lots: self.lots,
            lot_size: self.lot_size,
            lot_changes: self
                .lot_changes
                .iter()
                .map(|c| LotChange {
                    from_ts: c.from_ts,
                    lot_size: c.lot_size,
                })
                .collect(),
        }
    }
}

#[derive(Deserialize)]
struct BtConfigFixture {
    initial_equity: f64,
    qty: f64,
    slippage_bps: f64,
    segment: String,
    market: String,
    cost_schedule: String,
    close_at_end: bool,
    #[serde(default)]
    max_participation_pct: Option<f64>,
    #[serde(default)]
    cost_overrides: OverridesFixture,
    #[serde(default)]
    contract: Option<ContractFixture>,
}

#[derive(Deserialize)]
struct TradeFixture {
    entry_ts: i64,
    entry_price: f64,
    exit_ts: i64,
    exit_price: f64,
    qty: f64,
    gross_pnl: f64,
    costs: f64,
    entry_cost: f64,
    exit_cost: f64,
    fills: u32,
    net_pnl: f64,
}

#[derive(Deserialize)]
struct ExecutionFixture {
    fills: usize,
    market: String,
    segment: String,
    cost_schedule: String,
    cost_schedules_used: Vec<String>,
}

#[derive(Debug, Deserialize)]
struct ContractExpected {
    expiry_ts: i64,
    lots: u32,
    lot_size: f64,
    lot_changes: Vec<LotChangeFixture>,
    expired_in_position: bool,
}

#[derive(Deserialize)]
struct BtExpected {
    trades: Vec<TradeFixture>,
    final_equity: f64,
    total_return_pct: f64,
    max_drawdown_pct: f64,
    total_costs: f64,
    cost_breakdown: BreakdownFixture,
    slippage_cost: f64,
    total_friction: f64,
    equity_curve: Vec<(i64, f64)>,
    execution: ExecutionFixture,
    warnings_contains: Vec<String>,
    expired_in_position: bool,
    #[serde(default)]
    contract: Option<ContractExpected>,
}

#[derive(Deserialize)]
struct BacktestCase {
    name: String,
    bars: Vec<Bar>,
    actions: BTreeMap<String, String>,
    config: BtConfigFixture,
    expected: BtExpected,
}

#[derive(Deserialize)]
struct BacktestsFixture {
    cases: Vec<BacktestCase>,
}

struct FixtureStrategy {
    actions: BTreeMap<usize, String>,
    units: UnitsSpec,
}

impl Strategy for FixtureStrategy {
    fn on_bar(&mut self, bars: &[Bar], idx: usize, in_position: bool) -> Option<Order> {
        match self.actions.get(&idx).map(String::as_str) {
            Some("enter") if !in_position => Some(Order::EnterLong {
                qty: self.units.units_at(bars[idx].ts),
            }),
            Some("exit") if in_position => Some(Order::Exit),
            _ => None,
        }
    }
}

fn check_backtests(b: &BacktestsFixture, rel: f64, costs_abs: f64) {
    for case in &b.cases {
        let label = &case.name;
        let c = &case.config;
        let contract_spec = c.contract.as_ref().map(|x| x.to_spec());
        if let Some(spec) = &contract_spec {
            validate_contract(&case.bars, spec)
                .unwrap_or_else(|e| panic!("{label}: fixture contract invalid: {e}"));
        }
        let units = match &contract_spec {
            Some(spec) => UnitsSpec::Lots {
                lots: spec.lots as f64,
                lot_size: spec.lot_size,
                changes: spec.lot_changes.clone(),
            },
            None => UnitsSpec::Fixed(c.qty),
        };
        let mut actions = BTreeMap::new();
        for (k, v) in &case.actions {
            actions.insert(k.parse::<usize>().unwrap(), v.clone());
        }
        let mut strategy = FixtureStrategy { actions, units };

        let cost_schedule = if c.cost_schedule == "auto" {
            None
        } else {
            Some(
                find_schedule(&c.cost_schedule)
                    .unwrap_or_else(|| panic!("{label}: unknown schedule {}", c.cost_schedule)),
            )
        };
        let cfg = BacktestConfig {
            initial_equity: c.initial_equity,
            qty: c.qty,
            slippage_bps: c.slippage_bps,
            segment: parse_segment(&c.segment),
            market: CostMarket::parse(&c.market)
                .unwrap_or_else(|| panic!("{label}: bad market {}", c.market)),
            cost_schedule,
            cost_overrides: c.cost_overrides.to_overrides(),
            close_at_end: c.close_at_end,
            max_participation_pct: c.max_participation_pct,
            contract: contract_spec,
        };

        let rep = run(&case.bars, &mut strategy, &cfg);
        let exp = &case.expected;

        assert_eq!(rep.trades.len(), exp.trades.len(), "{label}: trade count");
        for (i, (got, want)) in rep.trades.iter().zip(&exp.trades).enumerate() {
            let t = format!("{label} trade[{i}]");
            assert_eq!(got.entry_ts, want.entry_ts, "{t} entry_ts");
            assert_close(
                got.entry_price,
                want.entry_price,
                rel,
                &format!("{t} entry_price"),
            );
            assert_eq!(got.exit_ts, want.exit_ts, "{t} exit_ts");
            assert_close(
                got.exit_price,
                want.exit_price,
                rel,
                &format!("{t} exit_price"),
            );
            assert_close(got.qty, want.qty, rel, &format!("{t} qty"));
            assert_close(
                got.gross_pnl,
                want.gross_pnl,
                rel,
                &format!("{t} gross_pnl"),
            );
            assert_close(got.costs, want.costs, rel, &format!("{t} costs"));
            assert_close(
                got.entry_cost,
                want.entry_cost,
                rel,
                &format!("{t} entry_cost"),
            );
            assert_close(
                got.exit_cost,
                want.exit_cost,
                rel,
                &format!("{t} exit_cost"),
            );
            assert_eq!(got.fills, want.fills, "{t} fills");
            assert_close(got.net_pnl, want.net_pnl, rel, &format!("{t} net_pnl"));
        }
        assert_close(
            rep.final_equity,
            exp.final_equity,
            rel,
            &format!("{label} final_equity"),
        );
        assert_close(
            rep.total_return_pct,
            exp.total_return_pct,
            rel,
            &format!("{label} total_return_pct"),
        );
        assert_close(
            rep.max_drawdown_pct,
            exp.max_drawdown_pct,
            rel,
            &format!("{label} max_drawdown_pct"),
        );
        assert_close(
            rep.total_costs,
            exp.total_costs,
            rel,
            &format!("{label} total_costs"),
        );
        exp.cost_breakdown.check(
            &rep.cost_breakdown,
            costs_abs,
            &format!("{label} breakdown"),
        );
        assert_close(
            rep.slippage_cost,
            exp.slippage_cost,
            rel,
            &format!("{label} slippage_cost"),
        );
        assert_close(
            rep.total_friction,
            exp.total_friction,
            rel,
            &format!("{label} total_friction"),
        );

        assert_eq!(
            rep.equity_curve.len(),
            exp.equity_curve.len(),
            "{label}: equity curve len"
        );
        for (i, ((got_ts, got_eq), (want_ts, want_eq))) in
            rep.equity_curve.iter().zip(&exp.equity_curve).enumerate()
        {
            assert_eq!(got_ts, want_ts, "{label}: curve[{i}] ts");
            assert_close(
                *got_eq,
                *want_eq,
                rel,
                &format!("{label} curve[{i}] equity"),
            );
        }

        assert_eq!(
            rep.execution.fills, exp.execution.fills,
            "{label}: execution fills"
        );
        assert_eq!(
            rep.execution.market, exp.execution.market,
            "{label}: execution market"
        );
        assert_eq!(
            rep.execution.segment, exp.execution.segment,
            "{label}: execution segment"
        );
        assert_eq!(
            rep.execution.cost_schedule, exp.execution.cost_schedule,
            "{label}: cost_schedule"
        );
        assert_eq!(
            rep.execution.cost_schedules_used, exp.execution.cost_schedules_used,
            "{label}: schedules used"
        );

        if exp.warnings_contains.is_empty() {
            assert!(
                rep.warnings.is_empty(),
                "{label}: unexpected warnings {:?}",
                rep.warnings
            );
        } else {
            for needle in &exp.warnings_contains {
                assert!(
                    rep.warnings.iter().any(|w| w.contains(needle)),
                    "{label}: warnings missing {needle:?}: {:?}",
                    rep.warnings
                );
            }
        }

        match (&rep.contract, &exp.contract) {
            (None, None) => {
                assert!(
                    !exp.expired_in_position,
                    "{label}: expired flag without contract"
                );
            }
            (Some(got), Some(want)) => {
                assert_eq!(got.expiry_ts, want.expiry_ts, "{label}: contract expiry_ts");
                assert_eq!(got.lots, want.lots, "{label}: contract lots");
                assert_close(
                    got.lot_size,
                    want.lot_size,
                    rel,
                    &format!("{label} contract lot_size"),
                );
                assert_eq!(
                    got.lot_changes.len(),
                    want.lot_changes.len(),
                    "{label}: lot_changes len"
                );
                for (i, (g, w)) in got.lot_changes.iter().zip(&want.lot_changes).enumerate() {
                    assert_eq!(g.from_ts, w.from_ts, "{label}: lot_changes[{i}] from_ts");
                    assert_close(
                        g.lot_size,
                        w.lot_size,
                        rel,
                        &format!("{label} lot_changes[{i}] size"),
                    );
                }
                assert_eq!(
                    got.expired_in_position, want.expired_in_position,
                    "{label}: contract expired_in_position"
                );
                assert_eq!(
                    got.expired_in_position, exp.expired_in_position,
                    "{label}: top-level expired_in_position"
                );
            }
            other => panic!("{label}: contract definedness mismatch {other:?}"),
        }
    }
}

#[test]
fn independent_python_golden_vectors_match_engine() {
    let root: Root = serde_json::from_str(GOLDEN).expect("engine_vectors.json parses");
    // Sanity: fixture is not empty.
    let raw: Value = serde_json::from_str(GOLDEN).expect("golden json parses");
    assert!(!raw["calendar"]["cases"].as_array().unwrap().is_empty());
    assert!(!raw["backtests"]["cases"].as_array().unwrap().is_empty());

    check_calendar(&root.calendar);
    check_costs(&root.costs, root.tolerance.costs_abs);
    check_greeks(&root.greeks, root.tolerance.greeks_rel);
    check_payoff(
        &root.payoff,
        root.tolerance.payoff_abs,
        root.tolerance.greeks_rel,
    );
    check_backtests(
        &root.backtests,
        root.tolerance.backtest_rel,
        root.tolerance.costs_abs,
    );
}
