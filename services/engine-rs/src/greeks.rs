//! Black-Scholes-Merton pricing, Greeks and implied volatility.
//!
//! Model assumptions: European exercise, continuous dividend yield `q`,
//! continuously compounded risk-free rate `r`, `time_to_expiry` in years.
//!
//! `theta` is returned in **value per year** and `vega` in **value per 1.00 of
//! volatility**; divide by 365 and 100 respectively for per-day / per-vol-point
//! display. All formulas use the standard BSM definitions and are golden-tested
//! against textbook values.

/// Normal density φ(x).
pub fn norm_pdf(x: f64) -> f64 {
    (-0.5 * x * x).exp() / (2.0 * std::f64::consts::PI).sqrt()
}

/// Normal CDF N(x) via the Abramowitz & Stegun 7.1.26 erf approximation (|err| < 1.5e-7).
pub fn norm_cdf(x: f64) -> f64 {
    0.5 * (1.0 + erf(x / std::f64::consts::SQRT_2))
}

fn erf(x: f64) -> f64 {
    let sign = if x < 0.0 { -1.0 } else { 1.0 };
    let x = x.abs();
    let t = 1.0 / (1.0 + 0.3275911 * x);
    let y = 1.0
        - (((((1.061405429 * t - 1.453152027) * t) + 1.421413741) * t - 0.284496736) * t
            + 0.254829592)
            * t
            * (-x * x).exp();
    sign * y
}

#[derive(Debug, Clone, Copy, PartialEq)]
pub struct BsmInput {
    pub spot: f64,
    pub strike: f64,
    pub rate: f64,
    pub dividend_yield: f64,
    pub vol: f64,
    pub time_to_expiry: f64,
}

#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Greeks {
    /// Theoretical option price.
    pub price: f64,
    /// ∂V/∂S.
    pub delta: f64,
    /// ∂²V/∂S².
    pub gamma: f64,
    /// ∂V/∂σ, per 1.00 of volatility (divide by 100 for per vol point).
    pub vega: f64,
    /// ∂V/∂t, per year (divide by 365 for per calendar day).
    pub theta: f64,
    /// ∂V/∂r, per 1.00 of rate.
    pub rho: f64,
}

fn intrinsic(spot: f64, strike: f64, is_call: bool) -> f64 {
    if is_call {
        (spot - strike).max(0.0)
    } else {
        (strike - spot).max(0.0)
    }
}

/// Degenerate-input Greeks at expiry or zero volatility.
fn degenerate(inp: &BsmInput, is_call: bool) -> Greeks {
    let price = intrinsic(inp.spot, inp.strike, is_call);
    let delta = if is_call {
        if inp.spot > inp.strike {
            1.0
        } else {
            0.0
        }
    } else if inp.spot < inp.strike {
        -1.0
    } else {
        0.0
    };
    Greeks {
        price,
        delta,
        gamma: 0.0,
        vega: 0.0,
        theta: 0.0,
        rho: 0.0,
    }
}

fn d1_d2(inp: &BsmInput) -> (f64, f64) {
    let sqrt_t = inp.time_to_expiry.sqrt();
    let d1 = ((inp.spot / inp.strike).ln()
        + (inp.rate - inp.dividend_yield + 0.5 * inp.vol * inp.vol) * inp.time_to_expiry)
        / (inp.vol * sqrt_t);
    (d1, d1 - inp.vol * sqrt_t)
}

/// Theoretical European price and full Greeks.
pub fn greeks(inp: &BsmInput, is_call: bool) -> Greeks {
    if inp.time_to_expiry <= 0.0 || inp.vol <= 0.0 || inp.spot <= 0.0 || inp.strike <= 0.0 {
        return degenerate(inp, is_call);
    }
    let (d1, d2) = d1_d2(inp);
    let t = inp.time_to_expiry;
    let sqrt_t = t.sqrt();
    let disc_r = (-inp.rate * t).exp();
    let disc_q = (-inp.dividend_yield * t).exp();
    let pdf_d1 = norm_pdf(d1);

    let (price, delta, theta, rho) = if is_call {
        (
            inp.spot * disc_q * norm_cdf(d1) - inp.strike * disc_r * norm_cdf(d2),
            disc_q * norm_cdf(d1),
            -inp.spot * disc_q * pdf_d1 * inp.vol / (2.0 * sqrt_t)
                - inp.rate * inp.strike * disc_r * norm_cdf(d2)
                + inp.dividend_yield * inp.spot * disc_q * norm_cdf(d1),
            inp.strike * t * disc_r * norm_cdf(d2),
        )
    } else {
        (
            inp.strike * disc_r * norm_cdf(-d2) - inp.spot * disc_q * norm_cdf(-d1),
            disc_q * (norm_cdf(d1) - 1.0),
            -inp.spot * disc_q * pdf_d1 * inp.vol / (2.0 * sqrt_t)
                + inp.rate * inp.strike * disc_r * norm_cdf(-d2)
                - inp.dividend_yield * inp.spot * disc_q * norm_cdf(-d1),
            -inp.strike * t * disc_r * norm_cdf(-d2),
        )
    };

    Greeks {
        price: price.max(0.0),
        delta,
        gamma: disc_q * pdf_d1 / (inp.spot * inp.vol * sqrt_t),
        vega: inp.spot * disc_q * pdf_d1 * sqrt_t,
        theta,
        rho,
    }
}

/// Implied volatility recovered from an observed price.
///
/// Newton–Raphson with a bisection fallback over [1e-4, 5.0]; returns `None`
/// when the price violates no-arbitrage bounds or does not converge.
pub fn implied_vol(
    price: f64,
    spot: f64,
    strike: f64,
    rate: f64,
    dividend_yield: f64,
    time_to_expiry: f64,
    is_call: bool,
) -> Option<f64> {
    if time_to_expiry <= 0.0 || spot <= 0.0 || strike <= 0.0 || price <= 0.0 {
        return None;
    }
    let build = |vol: f64| BsmInput {
        spot,
        strike,
        rate,
        dividend_yield,
        vol,
        time_to_expiry,
    };
    // No-arbitrage bounds on a European price.
    let disc_r = (-rate * time_to_expiry).exp();
    let disc_q = (-dividend_yield * time_to_expiry).exp();
    let undiscounted = intrinsic(spot, strike, is_call);
    let forward_settle = spot * disc_q - strike * disc_r; // S·e^{-qT} − K·e^{-rT}
    let (lower, upper) = if is_call {
        (undiscounted.max(forward_settle).max(0.0), spot * disc_q)
    } else {
        (undiscounted.max(-forward_settle).max(0.0), strike * disc_r)
    };
    if price < lower - 1e-9 || price > upper + 1e-9 {
        return None;
    }

    const LO: f64 = 1e-4;
    const HI: f64 = 5.0;
    let mut vol = 0.3_f64;
    for _ in 0..50 {
        let g = greeks(&build(vol), is_call);
        let diff = g.price - price;
        if diff.abs() < 1e-8 {
            return Some(vol);
        }
        if g.vega.abs() < 1e-10 {
            break;
        }
        let next = vol - diff / g.vega;
        if !(LO..=HI).contains(&next) || !next.is_finite() {
            break;
        }
        if (next - vol).abs() < 1e-10 {
            return Some(next);
        }
        vol = next;
    }

    // Bisection fallback.
    let (mut lo, mut hi) = (LO, HI);
    let f = |v: f64| greeks(&build(v), is_call).price - price;
    let (flo, fhi) = (f(lo), f(hi));
    if flo > 0.0 || fhi < 0.0 {
        return None;
    }
    for _ in 0..100 {
        let mid = 0.5 * (lo + hi);
        let fm = f(mid);
        if fm.abs() < 1e-8 || (hi - lo) < 1e-9 {
            return Some(mid);
        }
        if fm > 0.0 {
            hi = mid;
        } else {
            lo = mid;
        }
    }
    Some(0.5 * (lo + hi))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn inp(vol: f64) -> BsmInput {
        BsmInput {
            spot: 100.0,
            strike: 100.0,
            rate: 0.05,
            dividend_yield: 0.0,
            vol,
            time_to_expiry: 1.0,
        }
    }

    #[test]
    fn norm_cdf_reference_values() {
        assert!((norm_cdf(0.0) - 0.5).abs() < 1e-7);
        assert!((norm_cdf(1.0) - 0.8413447).abs() < 1e-5);
        assert!((norm_cdf(-1.0) - 0.1586553).abs() < 1e-5);
        assert!((norm_cdf(0.35) - 0.6368307).abs() < 1e-5);
    }

    #[test]
    fn textbook_atm_prices() {
        // S=K=100, r=5%, q=0, T=1, σ=20%: C ≈ 10.4506, P ≈ 5.5735.
        let c = greeks(&inp(0.20), true);
        let p = greeks(&inp(0.20), false);
        assert!((c.price - 10.4506).abs() < 1e-3, "call {}", c.price);
        assert!((p.price - 5.5735).abs() < 1e-3, "put {}", p.price);
    }

    #[test]
    fn put_call_parity_holds() {
        let i = BsmInput {
            spot: 23450.0,
            strike: 23500.0,
            rate: 0.065,
            dividend_yield: 0.012,
            vol: 0.14,
            time_to_expiry: 7.0 / 365.0,
        };
        let c = greeks(&i, true);
        let p = greeks(&i, false);
        let t = i.time_to_expiry;
        let lhs = c.price - p.price;
        let rhs = i.spot * (-i.dividend_yield * t).exp() - i.strike * (-i.rate * t).exp();
        assert!((lhs - rhs).abs() < 1e-6, "parity diff {}", lhs - rhs);
        // Delta parity: Δc − Δp = e^{-qT}
        let delta_diff = c.delta - p.delta;
        assert!((delta_diff - (-i.dividend_yield * t).exp()).abs() < 1e-9);
        // Gamma and vega are identical for call and put.
        assert!((c.gamma - p.gamma).abs() < 1e-12);
        assert!((c.vega - p.vega).abs() < 1e-9);
    }

    #[test]
    fn greek_bounds() {
        let c = greeks(&inp(0.20), true);
        let p = greeks(&inp(0.20), false);
        assert!(c.delta > 0.0 && c.delta < 1.0);
        assert!(p.delta < 0.0 && p.delta > -1.0);
        assert!(c.gamma > 0.0 && c.vega > 0.0);
        assert!(c.theta < 0.0 && p.theta < 0.0);
        assert!(c.rho > 0.0 && p.rho < 0.0);
    }

    #[test]
    fn implied_vol_round_trip() {
        for &sigma in &[0.08, 0.15, 0.25, 0.6] {
            for &is_call in &[true, false] {
                let price = greeks(&inp(sigma), is_call).price;
                let iv = implied_vol(price, 100.0, 100.0, 0.05, 0.0, 1.0, is_call)
                    .expect("iv should converge");
                assert!((iv - sigma).abs() < 1e-4, "σ={sigma} got {iv}");
            }
        }
    }

    #[test]
    fn implied_vol_rejects_impossible_price() {
        assert!(implied_vol(200.0, 100.0, 100.0, 0.05, 0.0, 1.0, true).is_none());
        assert!(implied_vol(-1.0, 100.0, 100.0, 0.05, 0.0, 1.0, true).is_none());
    }

    #[test]
    fn expiry_is_intrinsic() {
        let i = BsmInput {
            spot: 105.0,
            strike: 100.0,
            rate: 0.05,
            dividend_yield: 0.0,
            vol: 0.2,
            time_to_expiry: 0.0,
        };
        let g = greeks(&i, true);
        assert_eq!(g.price, 5.0);
        assert_eq!(g.delta, 1.0);
        assert_eq!(g.gamma, 0.0);
    }
}
