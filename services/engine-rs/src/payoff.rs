//! Options strategy payoff, breakevens, max profit/loss and scenario stress.
//!
//! Stage 1 deliverable "Strategy payoff engine and explicit assumptions"
//! (planning/UPDATED_EXECUTION_PLAN_2026-12-27.md) and the options-side input to
//! the playbook/workbench. Deterministic and self-contained:
//!
//! - Expiry payoff is exact piecewise-linear intrinsic value:
//!   `P&L(S) = Σ side·qty·(intrinsic(S) − premium)`.
//! - Max profit / max loss are evaluated at spot 0, every strike and the scenario
//!   grid, with analytic unboundedness detection: net long calls ⇒ unbounded
//!   upside, net short calls ⇒ unbounded loss as S → ∞. Spot cannot go below 0,
//!   so puts never create unbounded loss.
//! - Breakevens are solved per linear segment between strikes (plus the outer
//!   right ray where slope = net call quantity).
//! - When `days_to_expiry` is set and every leg carries an `iv`, the report adds
//!   Black–Scholes–Merton mark-to-market Greeks ([`crate::greeks`]) and a scenario
//!   matrix over spot × relative IV shocks at the chosen `days_passed`.
//!
//! Explicitly excluded: brokerage/STT/slippage (add the cost model separately for
//! net-of-cost estimates), early exercise (European), dividends beyond a
//! continuous yield, and any margin requirement.

use crate::greeks::{greeks, BsmInput};
use serde::{Deserialize, Serialize};

/// Pinned output version. Bump when payoff semantics or report shape change.
pub const PAYOFF_VERSION: &str = "payoff-v1";

pub const DEFAULT_RATE: f64 = 0.065;
pub const DEFAULT_PRICE_RANGE_PCT: f64 = 10.0;
pub const DEFAULT_PRICE_STEPS: usize = 21;
pub const DEFAULT_IV_SHIFT_PCT: f64 = 10.0;
pub const MAX_LEGS: usize = 8;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum LegAction {
    #[serde(alias = "long")]
    Buy,
    #[serde(alias = "short")]
    Sell,
}

impl LegAction {
    pub fn sign(self) -> f64 {
        match self {
            LegAction::Buy => 1.0,
            LegAction::Sell => -1.0,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum OptionType {
    #[serde(alias = "ce")]
    Call,
    #[serde(alias = "pe")]
    Put,
}

impl OptionType {
    pub fn is_call(self) -> bool {
        matches!(self, OptionType::Call)
    }
}

/// One option leg. `qty` is in units (lots × lot size); `premium` is per unit.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Leg {
    pub action: LegAction,
    #[serde(rename = "type")]
    pub option_type: OptionType,
    pub strike: f64,
    pub premium: f64,
    pub qty: f64,
    /// Per-leg annualised volatility (e.g. 0.15 = 15%). Required for Greeks and
    /// scenario repricing; optional for expiry-only payoff.
    #[serde(default)]
    pub iv: Option<f64>,
}

#[derive(Debug, Clone)]
pub struct PayoffConfig {
    pub spot: f64,
    pub legs: Vec<Leg>,
    pub price_range_pct: f64,
    pub price_steps: usize,
    pub days_to_expiry: Option<f64>,
    pub days_passed: f64,
    pub iv_shift_pct: f64,
    pub rate: f64,
    pub dividend_yield: f64,
}

impl PayoffConfig {
    pub fn new(spot: f64, legs: Vec<Leg>) -> Self {
        Self {
            spot,
            legs,
            price_range_pct: DEFAULT_PRICE_RANGE_PCT,
            price_steps: DEFAULT_PRICE_STEPS,
            days_to_expiry: None,
            days_passed: 0.0,
            iv_shift_pct: DEFAULT_IV_SHIFT_PCT,
            rate: DEFAULT_RATE,
            dividend_yield: 0.0,
        }
    }
}

#[derive(Debug, Clone, Serialize)]
pub struct PayoffPoint {
    pub spot: f64,
    /// Strategy value at expiry before subtracting net premium paid.
    pub payoff: f64,
    /// Net P&L at expiry including premiums.
    pub pnl: f64,
}

#[derive(Debug, Clone, Serialize)]
pub struct LegGreeks {
    pub action: LegAction,
    #[serde(rename = "type")]
    pub option_type: OptionType,
    pub strike: f64,
    pub qty: f64,
    pub iv: f64,
    /// Per-unit BSM theoretical price at the current spot.
    pub price: f64,
    pub delta: f64,
    pub gamma: f64,
    pub vega: f64,
    pub theta: f64,
    pub rho: f64,
}

/// Position-weighted (signed, qty-scaled) aggregate Greeks.
#[derive(Debug, Clone, Serialize)]
pub struct AggregateGreeks {
    pub delta: f64,
    pub gamma: f64,
    pub vega: f64,
    pub theta: f64,
    pub rho: f64,
}

#[derive(Debug, Clone, Serialize)]
pub struct GreeksBlock {
    pub net: AggregateGreeks,
    pub legs: Vec<LegGreeks>,
}

/// Scenario stress grid: rows are spots, columns are relative IV shocks.
/// `pnl[row][col] = value[row][col] - net_premium`.
#[derive(Debug, Clone, Serialize)]
pub struct ScenarioMatrix {
    pub days_passed: f64,
    pub time_to_expiry_years: f64,
    pub spots: Vec<f64>,
    pub iv_shifts_pct: Vec<f64>,
    pub pnl: Vec<Vec<f64>>,
    pub value: Vec<Vec<f64>>,
}

#[derive(Debug, Clone, Serialize)]
pub struct PayoffReport {
    pub version: String,
    pub spot: f64,
    /// Positive = net debit paid; negative = net credit received.
    pub net_premium: f64,
    pub expiry: Vec<PayoffPoint>,
    /// `None` when profit is unbounded (see `unbounded_profit`).
    pub max_profit: Option<f64>,
    /// `None` when loss is unbounded (see `unbounded_loss`). Negative values are losses.
    pub max_loss: Option<f64>,
    pub unbounded_profit: bool,
    pub unbounded_loss: bool,
    pub breakevens: Vec<f64>,
    pub assumptions: Vec<String>,
    pub greeks: Option<GreeksBlock>,
    pub scenarios: Option<ScenarioMatrix>,
}

pub fn intrinsic_value(option_type: OptionType, spot: f64, strike: f64) -> f64 {
    match option_type {
        OptionType::Call => (spot - strike).max(0.0),
        OptionType::Put => (strike - spot).max(0.0),
    }
}

fn expiry_pnl(legs: &[Leg], spot: f64) -> f64 {
    legs.iter()
        .map(|l| {
            l.action.sign() * l.qty * (intrinsic_value(l.option_type, spot, l.strike) - l.premium)
        })
        .sum()
}

fn validate(cfg: &PayoffConfig) -> Result<(), String> {
    if !(cfg.spot.is_finite() && cfg.spot > 0.0) {
        return Err("payoff.spot must be a positive number".into());
    }
    if cfg.legs.is_empty() {
        return Err("payoff.legs must contain at least 1 leg".into());
    }
    if cfg.legs.len() > MAX_LEGS {
        return Err(format!("payoff.legs: at most {MAX_LEGS} legs"));
    }
    for (i, leg) in cfg.legs.iter().enumerate() {
        if !(leg.strike.is_finite() && leg.strike > 0.0) {
            return Err(format!("legs[{i}].strike must be a positive number"));
        }
        if !(leg.premium.is_finite() && leg.premium >= 0.0) {
            return Err(format!("legs[{i}].premium must be >= 0"));
        }
        if !(leg.qty.is_finite() && leg.qty > 0.0) {
            return Err(format!("legs[{i}].qty must be a positive number"));
        }
        if let Some(iv) = leg.iv {
            if !(iv.is_finite() && (0.0001..=5.0).contains(&iv)) {
                return Err(format!("legs[{i}].iv must be within 0.0001..=5"));
            }
        }
    }
    if !(cfg.price_range_pct.is_finite() && (0.5..=50.0).contains(&cfg.price_range_pct)) {
        return Err("payoff.price_range_pct must be within 0.5..=50".into());
    }
    if !(3..=101).contains(&cfg.price_steps) {
        return Err("payoff.price_steps must be within 3..=101".into());
    }
    if let Some(days) = cfg.days_to_expiry {
        if !(days.is_finite() && days > 0.0 && days <= 3650.0) {
            return Err("payoff.days_to_expiry must be within 0..=3650".into());
        }
        if !(cfg.days_passed.is_finite() && cfg.days_passed >= 0.0 && cfg.days_passed <= days) {
            return Err("payoff.days_passed must be within 0..=days_to_expiry".into());
        }
        if cfg.legs.iter().any(|l| l.iv.is_some()) && cfg.legs.iter().any(|l| l.iv.is_none()) {
            return Err(
                "payoff.legs: either every leg or no leg must carry an iv for Greeks/scenarios"
                    .into(),
            );
        }
    } else if cfg.days_passed != 0.0 {
        return Err("payoff.days_passed requires payoff.days_to_expiry".into());
    }
    if !(cfg.iv_shift_pct.is_finite() && (0.0..=100.0).contains(&cfg.iv_shift_pct)) {
        return Err("payoff.iv_shift_pct must be within 0..=100".into());
    }
    if !(cfg.rate.is_finite() && (0.0..=0.25).contains(&cfg.rate)) {
        return Err("payoff.rate must be within 0..=0.25".into());
    }
    if !(cfg.dividend_yield.is_finite() && (0.0..=0.25).contains(&cfg.dividend_yield)) {
        return Err("payoff.dividend_yield must be within 0..=0.25".into());
    }
    Ok(())
}

fn breakevens_of(legs: &[Leg], strikes: &[f64], net_calls: f64) -> Vec<f64> {
    let f = |s: f64| expiry_pnl(legs, s);
    let mut bounds: Vec<f64> = Vec::with_capacity(strikes.len() + 1);
    bounds.push(0.0);
    bounds.extend(strikes.iter().copied());
    let mut roots: Vec<f64> = Vec::new();
    for w in bounds.windows(2) {
        let (a, b) = (w[0], w[1]);
        let (fa, fb) = (f(a), f(b));
        if fa.abs() <= 1e-9 {
            roots.push(a);
        }
        if fa * fb < 0.0 {
            roots.push(a + (b - a) * fa / (fa - fb));
        }
        if fb.abs() <= 1e-9 {
            roots.push(b);
        }
    }
    // Beyond the highest strike the payoff is linear with slope `net_calls`.
    if net_calls.abs() > 1e-12 {
        if let Some(&last) = bounds.last() {
            let root = last - f(last) / net_calls;
            if root > last + 1e-9 {
                roots.push(root);
            }
        }
    }
    roots.retain(|r| r.is_finite() && *r >= 0.0);
    roots.sort_by(|a, b| a.partial_cmp(b).unwrap());
    roots.dedup_by(|a, b| (*a - *b).abs() <= 1e-6);
    roots
}

/// Runs payoff analytics for the given option legs.
pub fn run_payoff(cfg: &PayoffConfig) -> Result<PayoffReport, String> {
    validate(cfg)?;
    let spot = cfg.spot;
    let lo = spot * (1.0 - cfg.price_range_pct / 100.0);
    let hi = spot * (1.0 + cfg.price_range_pct / 100.0);
    let steps = cfg.price_steps;
    let grid: Vec<f64> = (0..steps)
        .map(|i| lo + (hi - lo) * i as f64 / (steps as f64 - 1.0))
        .collect();

    let net_premium: f64 = cfg
        .legs
        .iter()
        .map(|l| l.action.sign() * l.qty * l.premium)
        .sum();

    let expiry: Vec<PayoffPoint> = grid
        .iter()
        .map(|&s| {
            let pnl = expiry_pnl(&cfg.legs, s);
            PayoffPoint {
                spot: s,
                payoff: pnl + net_premium,
                pnl,
            }
        })
        .collect();

    let net_calls: f64 = cfg
        .legs
        .iter()
        .filter(|l| l.option_type.is_call())
        .map(|l| l.action.sign() * l.qty)
        .sum();

    let mut strikes: Vec<f64> = cfg.legs.iter().map(|l| l.strike).collect();
    strikes.sort_by(|a, b| a.partial_cmp(b).unwrap());
    strikes.dedup_by(|a, b| (*a - *b).abs() < 1e-9);

    // Extrema of the piecewise-linear expiry payoff occur at spot 0, at a strike
    // or on the sampled grid (unless unbounded at S → ∞).
    let mut candidates: Vec<f64> = Vec::with_capacity(strikes.len() + grid.len() + 1);
    candidates.push(0.0);
    candidates.extend(strikes.iter().copied());
    candidates.extend(grid.iter().copied());
    let mut max_pnl = f64::NEG_INFINITY;
    let mut min_pnl = f64::INFINITY;
    for &s in &candidates {
        let p = expiry_pnl(&cfg.legs, s);
        if p > max_pnl {
            max_pnl = p;
        }
        if p < min_pnl {
            min_pnl = p;
        }
    }
    let unbounded_profit = net_calls > 1e-9;
    let unbounded_loss = net_calls < -1e-9;
    let max_profit = if unbounded_profit {
        None
    } else {
        Some(max_pnl)
    };
    let max_loss = if unbounded_loss { None } else { Some(min_pnl) };

    let breakevens = breakevens_of(&cfg.legs, &strikes, net_calls);

    // Greeks and scenario repricing need a time to expiry and every leg's IV.
    let mut greeks_block: Option<GreeksBlock> = None;
    let mut scenarios: Option<ScenarioMatrix> = None;
    if let Some(days) = cfg.days_to_expiry {
        if cfg.legs.iter().all(|l| l.iv.is_some()) {
            let remaining_days = (days - cfg.days_passed).max(0.0);
            let t_years = remaining_days / 365.0;

            let mut net = AggregateGreeks {
                delta: 0.0,
                gamma: 0.0,
                vega: 0.0,
                theta: 0.0,
                rho: 0.0,
            };
            let mut legs_out = Vec::with_capacity(cfg.legs.len());
            for leg in &cfg.legs {
                let iv = leg.iv.unwrap_or(0.0);
                let inp = BsmInput {
                    spot,
                    strike: leg.strike,
                    rate: cfg.rate,
                    dividend_yield: cfg.dividend_yield,
                    vol: iv,
                    time_to_expiry: t_years,
                };
                let g = greeks(&inp, leg.option_type.is_call());
                let w = leg.action.sign() * leg.qty;
                net.delta += g.delta * w;
                net.gamma += g.gamma * w;
                net.vega += g.vega * w;
                net.theta += g.theta * w;
                net.rho += g.rho * w;
                legs_out.push(LegGreeks {
                    action: leg.action,
                    option_type: leg.option_type,
                    strike: leg.strike,
                    qty: leg.qty,
                    iv,
                    price: g.price,
                    delta: g.delta,
                    gamma: g.gamma,
                    vega: g.vega,
                    theta: g.theta,
                    rho: g.rho,
                });
            }
            greeks_block = Some(GreeksBlock {
                net,
                legs: legs_out,
            });

            let shifts: Vec<f64> = if cfg.iv_shift_pct > 0.0 {
                vec![-cfg.iv_shift_pct, 0.0, cfg.iv_shift_pct]
            } else {
                vec![0.0]
            };
            let mut pnl_mat: Vec<Vec<f64>> = Vec::with_capacity(grid.len());
            let mut value_mat: Vec<Vec<f64>> = Vec::with_capacity(grid.len());
            for &s in &grid {
                let mut pnl_row = Vec::with_capacity(shifts.len());
                let mut val_row = Vec::with_capacity(shifts.len());
                for &shift in &shifts {
                    let mut v = 0.0;
                    for leg in &cfg.legs {
                        let iv = (leg.iv.unwrap_or(0.0) * (1.0 + shift / 100.0)).max(0.0001);
                        let inp = BsmInput {
                            spot: s,
                            strike: leg.strike,
                            rate: cfg.rate,
                            dividend_yield: cfg.dividend_yield,
                            vol: iv,
                            time_to_expiry: t_years,
                        };
                        v += leg.action.sign()
                            * leg.qty
                            * greeks(&inp, leg.option_type.is_call()).price;
                    }
                    val_row.push(v);
                    pnl_row.push(v - net_premium);
                }
                pnl_mat.push(pnl_row);
                value_mat.push(val_row);
            }
            scenarios = Some(ScenarioMatrix {
                days_passed: cfg.days_passed,
                time_to_expiry_years: t_years,
                spots: grid.clone(),
                iv_shifts_pct: shifts,
                pnl: pnl_mat,
                value: value_mat,
            });
        }
    }

    let mut assumptions = vec![
        "European exercise; expiry payoff ignores early exercise, margin and transaction costs (add the F&O cost model for net-of-cost estimates)."
            .to_string(),
        "Premiums are per unit and qty is in units; leg P&L = side × qty × (intrinsic − premium), side = +1 buy, −1 sell."
            .to_string(),
        format!(
            "Extrema are checked at spot 0, every strike and the price grid; net long calls are flagged unbounded upside, net short calls unbounded loss as spot → ∞."
        ),
    ];
    if greeks_block.is_some() {
        assumptions.push(format!(
            "Greeks and scenarios use Black–Scholes–Merton with rate r={:.3}, dividend yield q={:.3}, T=({} − {} days)/365.",
            cfg.rate, cfg.dividend_yield, cfg.days_to_expiry.unwrap_or(0.0), cfg.days_passed
        ));
        assumptions.push(
            "IV shock is relative: iv' = iv × (1 + shift). Vega is per 1.00 of volatility, theta per year, rho per 1.00 of rate; all aggregates are signed and qty-scaled."
                .to_string(),
        );
    } else {
        assumptions.push(
            "Provide days_to_expiry and an iv on every leg to enable BSM Greeks and the spot × IV scenario matrix."
                .to_string(),
        );
    }

    Ok(PayoffReport {
        version: PAYOFF_VERSION.to_string(),
        spot,
        net_premium,
        expiry,
        max_profit,
        max_loss,
        unbounded_profit,
        unbounded_loss,
        breakevens,
        assumptions,
        greeks: greeks_block,
        scenarios,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn leg(action: LegAction, option_type: OptionType, strike: f64, premium: f64, qty: f64) -> Leg {
        Leg {
            action,
            option_type,
            strike,
            premium,
            qty,
            iv: None,
        }
    }

    #[test]
    fn long_call_expiry_payoff_and_breakeven() {
        let legs = vec![leg(LegAction::Buy, OptionType::Call, 100.0, 5.0, 1.0)];
        let cfg = PayoffConfig::new(100.0, legs);
        let rep = run_payoff(&cfg).unwrap();
        assert_eq!(rep.version, "payoff-v1");
        assert!((rep.net_premium - 5.0).abs() < 1e-9);
        assert_eq!(rep.expiry.len(), DEFAULT_PRICE_STEPS);
        assert!(rep.unbounded_profit);
        assert!(!rep.unbounded_loss);
        assert_eq!(rep.max_profit, None);
        assert!((rep.max_loss.unwrap() + 5.0).abs() < 1e-9);
        assert_eq!(rep.breakevens.len(), 1);
        assert!((rep.breakevens[0] - 105.0).abs() < 1e-9);
        // spot 110 → pnl = (10 - 5) = +5; spot 90 → -5.
        let p110 = rep
            .expiry
            .iter()
            .max_by(|a, b| a.spot.partial_cmp(&b.spot).unwrap())
            .unwrap();
        assert!((p110.spot - 110.0).abs() < 1e-9);
        assert!((p110.pnl - 5.0).abs() < 1e-9);
        assert!((p110.payoff - 10.0).abs() < 1e-9);
        let p90 = rep
            .expiry
            .iter()
            .min_by(|a, b| a.spot.partial_cmp(&b.spot).unwrap())
            .unwrap();
        assert!((p90.spot - 90.0).abs() < 1e-9);
        assert!((p90.pnl + 5.0).abs() < 1e-9);
        // Expiry-only request has no Greeks or scenarios.
        assert!(rep.greeks.is_none());
        assert!(rep.scenarios.is_none());
        assert!(rep.assumptions.iter().any(|a| a.contains("days_to_expiry")));
    }

    #[test]
    fn long_put_is_bounded_with_max_at_zero_spot() {
        let legs = vec![leg(LegAction::Buy, OptionType::Put, 100.0, 4.0, 2.0)];
        let cfg = PayoffConfig::new(100.0, legs);
        let rep = run_payoff(&cfg).unwrap();
        assert!(!rep.unbounded_profit && !rep.unbounded_loss);
        // Max profit at spot 0: (100 - 4) × 2 = 192; max loss = -8 (premium × qty).
        assert!((rep.max_profit.unwrap() - 192.0).abs() < 1e-9);
        assert!((rep.max_loss.unwrap() + 8.0).abs() < 1e-9);
        assert_eq!(rep.breakevens.len(), 1);
        assert!((rep.breakevens[0] - 96.0).abs() < 1e-9);
    }

    #[test]
    fn bull_call_spread_bounded_between_strikes() {
        let legs = vec![
            leg(LegAction::Buy, OptionType::Call, 100.0, 6.0, 1.0),
            leg(LegAction::Sell, OptionType::Call, 105.0, 2.0, 1.0),
        ];
        let cfg = PayoffConfig::new(100.0, legs);
        let rep = run_payoff(&cfg).unwrap();
        assert!((rep.net_premium - 4.0).abs() < 1e-9);
        assert!(!rep.unbounded_profit && !rep.unbounded_loss);
        assert!((rep.max_profit.unwrap() - 1.0).abs() < 1e-9);
        assert!((rep.max_loss.unwrap() + 4.0).abs() < 1e-9);
        assert_eq!(rep.breakevens.len(), 1);
        assert!((rep.breakevens[0] - 104.0).abs() < 1e-9);
    }

    #[test]
    fn short_straddle_has_two_breakevens_and_unbounded_loss() {
        let legs = vec![
            leg(LegAction::Sell, OptionType::Call, 100.0, 5.0, 1.0),
            leg(LegAction::Sell, OptionType::Put, 100.0, 4.0, 1.0),
        ];
        let cfg = PayoffConfig::new(100.0, legs);
        let rep = run_payoff(&cfg).unwrap();
        assert!((rep.net_premium + 9.0).abs() < 1e-9, "net credit = -9");
        assert!(rep.unbounded_loss && !rep.unbounded_profit);
        assert!((rep.max_profit.unwrap() - 9.0).abs() < 1e-9);
        assert_eq!(rep.max_loss, None);
        assert_eq!(rep.breakevens.len(), 2);
        assert!((rep.breakevens[0] - 91.0).abs() < 1e-9);
        assert!((rep.breakevens[1] - 109.0).abs() < 1e-9);
    }

    #[test]
    fn iron_condor_breakevens_and_bounded_extremes() {
        let legs = vec![
            leg(LegAction::Buy, OptionType::Put, 90.0, 1.0, 1.0),
            leg(LegAction::Sell, OptionType::Put, 95.0, 2.5, 1.0),
            leg(LegAction::Sell, OptionType::Call, 105.0, 2.5, 1.0),
            leg(LegAction::Buy, OptionType::Call, 110.0, 1.0, 1.0),
        ];
        let cfg = PayoffConfig::new(100.0, legs);
        let rep = run_payoff(&cfg).unwrap();
        // Net credit 2.5+2.5-1-1 = 3 → breakevens 95−3 = 92 and 105+3 = 108.
        assert!((rep.net_premium + 3.0).abs() < 1e-9);
        assert!(!rep.unbounded_profit && !rep.unbounded_loss);
        assert!((rep.max_profit.unwrap() - 3.0).abs() < 1e-9);
        // Max loss = width − credit = 5 − 3 = 2 below 90 or above 110.
        assert!((rep.max_loss.unwrap() + 2.0).abs() < 1e-9);
        assert_eq!(rep.breakevens.len(), 2);
        let want = [92.0, 108.0];
        for (got, w) in rep.breakevens.iter().zip(want) {
            assert!((got - w).abs() < 1e-9, "got {got}, want {w}");
        }
    }

    #[test]
    fn greeks_match_bsm_and_scale_by_side_and_qty() {
        let mut legs = vec![leg(LegAction::Buy, OptionType::Call, 100.0, 0.0, 2.0)];
        legs[0].iv = Some(0.2);
        let mut cfg = PayoffConfig::new(100.0, legs);
        cfg.days_to_expiry = Some(30.0);
        let rep = run_payoff(&cfg).unwrap();
        let gb = rep.greeks.as_ref().expect("greeks present");
        let direct = greeks(
            &BsmInput {
                spot: 100.0,
                strike: 100.0,
                rate: cfg.rate,
                dividend_yield: 0.0,
                vol: 0.2,
                time_to_expiry: 30.0 / 365.0,
            },
            true,
        );
        assert!((gb.net.delta - direct.delta * 2.0).abs() < 1e-12);
        assert!((gb.net.gamma - direct.gamma * 2.0).abs() < 1e-12);
        assert!((gb.net.vega - direct.vega * 2.0).abs() < 1e-12);
        assert!((gb.net.theta - direct.theta * 2.0).abs() < 1e-12);
        assert!((gb.net.rho - direct.rho * 2.0).abs() < 1e-12);
        assert!(gb.net.delta > 0.0 && gb.net.delta < 2.0);
        assert!(gb.net.theta < 0.0, "long option loses time value");
        assert_eq!(gb.legs.len(), 1);
        assert!((gb.legs[0].price - direct.price).abs() < 1e-12);

        // Scenario base cell (shift 0, spot 100) equals BSM price × qty − premium.
        let sc = rep.scenarios.as_ref().expect("scenarios present");
        assert_eq!(sc.iv_shifts_pct, vec![-10.0, 0.0, 10.0]);
        assert_eq!(sc.spots.len(), DEFAULT_PRICE_STEPS);
        let mid = (DEFAULT_PRICE_STEPS - 1) / 2;
        assert!((sc.spots[mid] - 100.0).abs() < 1e-9);
        assert!((sc.value[mid][1] - direct.price * 2.0).abs() < 1e-9);
        // Premium is 0 here → pnl = value.
        assert!((sc.pnl[mid][1] - direct.price * 2.0).abs() < 1e-9);
        // Higher IV at the same spot increases a long option's value.
        assert!(sc.value[mid][2] > sc.value[mid][1] && sc.value[mid][1] > sc.value[mid][0]);
        // Other cells: pnl = value − net_premium.
        for (r, row) in sc.pnl.iter().enumerate() {
            for (c, p) in row.iter().enumerate() {
                assert!((p - (sc.value[r][c] - rep.net_premium)).abs() < 1e-9);
            }
        }
    }

    #[test]
    fn scenario_matrix_shape_and_zero_shift_dedupe() {
        let mut legs = vec![leg(LegAction::Sell, OptionType::Put, 100.0, 3.0, 1.0)];
        legs[0].iv = Some(0.18);
        let mut cfg = PayoffConfig::new(100.0, legs);
        cfg.days_to_expiry = Some(10.0);
        cfg.price_range_pct = 10.0;
        cfg.price_steps = 5;
        cfg.iv_shift_pct = 0.0;
        let rep = run_payoff(&cfg).unwrap();
        let sc = rep.scenarios.unwrap();
        assert_eq!(sc.spots.len(), 5);
        assert_eq!(sc.iv_shifts_pct, vec![0.0]);
        assert_eq!(sc.pnl.len(), 5);
        assert!(sc.pnl.iter().all(|row| row.len() == 1));
        assert!((sc.spots[0] - 90.0).abs() < 1e-9 && (sc.spots[4] - 110.0).abs() < 1e-9);
        // Short put: deeper in the money as spot falls → the position loses value.
        assert!(sc.pnl[0][0] < sc.pnl[4][0]);
        // The net delta of a short put is positive.
        assert!(rep.greeks.unwrap().net.delta > 0.0);
    }

    #[test]
    fn rejects_invalid_input() {
        let ok = PayoffConfig::new(
            100.0,
            vec![leg(LegAction::Buy, OptionType::Call, 100.0, 5.0, 1.0)],
        );
        assert!(run_payoff(&ok).is_ok());

        let mut bad = ok.clone();
        bad.spot = 0.0;
        assert!(run_payoff(&bad).unwrap_err().contains("spot"));

        let mut bad = ok.clone();
        bad.legs = vec![];
        assert!(run_payoff(&bad).unwrap_err().contains("at least 1"));

        let mut bad = ok.clone();
        bad.legs = vec![ok.legs[0].clone(); MAX_LEGS + 1];
        assert!(run_payoff(&bad).unwrap_err().contains("at most"));

        let mut bad = ok.clone();
        bad.legs[0].strike = -1.0;
        assert!(run_payoff(&bad).unwrap_err().contains("strike"));

        let mut bad = ok.clone();
        bad.legs[0].premium = -0.5;
        assert!(run_payoff(&bad).unwrap_err().contains("premium"));

        let mut bad = ok.clone();
        bad.legs[0].qty = 0.0;
        assert!(run_payoff(&bad).unwrap_err().contains("qty"));

        let mut bad = ok.clone();
        bad.legs[0].iv = Some(9.0);
        assert!(run_payoff(&bad).unwrap_err().contains("iv"));

        let mut bad = ok.clone();
        bad.price_range_pct = 0.0;
        assert!(run_payoff(&bad).unwrap_err().contains("price_range_pct"));

        let mut bad = ok.clone();
        bad.price_steps = 2;
        assert!(run_payoff(&bad).unwrap_err().contains("price_steps"));

        let mut bad = ok.clone();
        bad.days_to_expiry = Some(10.0);
        bad.days_passed = 11.0;
        assert!(run_payoff(&bad).unwrap_err().contains("days_passed"));

        let mut bad = ok.clone();
        bad.days_passed = 2.0;
        assert!(run_payoff(&bad).unwrap_err().contains("days_to_expiry"));

        let mut bad = ok.clone();
        bad.iv_shift_pct = 200.0;
        assert!(run_payoff(&bad).unwrap_err().contains("iv_shift_pct"));

        let mut bad = ok.clone();
        bad.rate = 1.0;
        assert!(run_payoff(&bad).unwrap_err().contains("rate"));

        // Mixed IV presence with days_to_expiry is rejected.
        let mut legs = vec![
            leg(LegAction::Buy, OptionType::Call, 100.0, 5.0, 1.0),
            leg(LegAction::Sell, OptionType::Call, 105.0, 2.0, 1.0),
        ];
        legs[0].iv = Some(0.2);
        let mut bad = PayoffConfig::new(100.0, legs);
        bad.days_to_expiry = Some(7.0);
        assert!(run_payoff(&bad).unwrap_err().contains("every leg"));
    }

    #[test]
    fn expiry_only_with_days_but_no_iv_has_no_greeks() {
        let legs = vec![leg(LegAction::Buy, OptionType::Call, 100.0, 5.0, 1.0)];
        let mut cfg = PayoffConfig::new(100.0, legs);
        cfg.days_to_expiry = Some(7.0);
        let rep = run_payoff(&cfg).unwrap();
        assert!(rep.greeks.is_none());
        assert!(rep.scenarios.is_none());
    }
}
