//! Technical indicators with deterministic, golden-tested definitions.
//!
//! All functions return a vector aligned with the input length; positions where
//! the indicator is not yet defined are `None`.

/// Simple moving average over `period` samples.
pub fn sma(values: &[f64], period: usize) -> Vec<Option<f64>> {
    let n = values.len();
    let mut out = vec![None; n];
    if period == 0 || period > n {
        return out;
    }
    let mut sum = 0.0;
    for i in 0..n {
        sum += values[i];
        if i >= period {
            sum -= values[i - period];
        }
        if i + 1 >= period {
            out[i] = Some(sum / period as f64);
        }
    }
    out
}

/// Exponential moving average, seeded with the SMA of the first `period` values.
pub fn ema(values: &[f64], period: usize) -> Vec<Option<f64>> {
    let n = values.len();
    let mut out = vec![None; n];
    if period == 0 || period > n {
        return out;
    }
    let (alpha, prev) = {
        let seed: f64 = values[..period].iter().sum::<f64>() / period as f64;
        (2.0 / (period as f64 + 1.0), seed)
    };
    out[period - 1] = Some(prev);
    let mut current = prev;
    for i in period..n {
        current = alpha * values[i] + (1.0 - alpha) * current;
        out[i] = Some(current);
    }
    out
}

/// Relative Strength Index (Wilder smoothing).
///
/// First value at index `period`. Constant input yields `Some(50.0)`;
/// strictly rising input yields `Some(100.0)`.
pub fn rsi(values: &[f64], period: usize) -> Vec<Option<f64>> {
    let n = values.len();
    let mut out = vec![None; n];
    if period == 0 || n <= period {
        return out;
    }
    let mut avg_gain = 0.0;
    let mut avg_loss = 0.0;
    for i in 1..=period {
        let change = values[i] - values[i - 1];
        if change >= 0.0 {
            avg_gain += change;
        } else {
            avg_loss -= change;
        }
    }
    avg_gain /= period as f64;
    avg_loss /= period as f64;
    out[period] = Some(rsi_from_averages(avg_gain, avg_loss));
    for i in (period + 1)..n {
        let change = values[i] - values[i - 1];
        let (gain, loss) = if change >= 0.0 {
            (change, 0.0)
        } else {
            (0.0, -change)
        };
        avg_gain = (avg_gain * (period as f64 - 1.0) + gain) / period as f64;
        avg_loss = (avg_loss * (period as f64 - 1.0) + loss) / period as f64;
        out[i] = Some(rsi_from_averages(avg_gain, avg_loss));
    }
    out
}

fn rsi_from_averages(avg_gain: f64, avg_loss: f64) -> f64 {
    if avg_loss == 0.0 {
        if avg_gain == 0.0 {
            50.0
        } else {
            100.0
        }
    } else {
        100.0 - (100.0 / (1.0 + avg_gain / avg_loss))
    }
}

/// Session VWAP from typical prices and volumes (cumulative from the first sample).
///
/// Callers must scope the input to one trading session.
pub fn vwap(typical_price: &[f64], volume: &[f64]) -> Vec<Option<f64>> {
    let n = typical_price.len().min(volume.len());
    let mut out = vec![None; typical_price.len()];
    let mut cum_pv = 0.0;
    let mut cum_v = 0.0;
    for i in 0..n {
        cum_pv += typical_price[i] * volume[i];
        cum_v += volume[i];
        if cum_v > 0.0 {
            out[i] = Some(cum_pv / cum_v);
        }
    }
    out
}

/// Three aligned indicator lines (e.g. MACD line / signal / histogram).
pub type TripleLine = (Vec<Option<f64>>, Vec<Option<f64>>, Vec<Option<f64>>);

/// MACD: returns (macd line, signal line, histogram), all aligned with the input.
///
/// MACD line = EMA(fast) − EMA(slow), defined from index `slow - 1`.
/// Signal line = EMA(signal) of the defined MACD-line values.
/// Histogram = MACD − signal where both are defined.
pub fn macd(values: &[f64], fast: usize, slow: usize, signal: usize) -> TripleLine {
    let n = values.len();
    let mut macd_line = vec![None; n];
    let mut signal_line = vec![None; n];
    let mut histogram = vec![None; n];
    if fast == 0 || slow == 0 || signal == 0 || fast >= slow || slow > n {
        return (macd_line, signal_line, histogram);
    }
    let fast_ema = ema(values, fast);
    let slow_ema = ema(values, slow);
    let offset = slow - 1;
    let mut defined = Vec::with_capacity(n - offset);
    for i in offset..n {
        if let (Some(f), Some(s)) = (fast_ema[i], slow_ema[i]) {
            let m = f - s;
            macd_line[i] = Some(m);
            defined.push(m);
        }
    }
    let sig = ema(&defined, signal);
    for (j, s) in sig.iter().enumerate() {
        if let Some(v) = s {
            let idx = offset + j;
            signal_line[idx] = Some(*v);
            if let Some(m) = macd_line[idx] {
                histogram[idx] = Some(m - *v);
            }
        }
    }
    (macd_line, signal_line, histogram)
}

/// True range per bar: `high − low` for the first bar, otherwise
/// `max(high − low, |high − prev_close|, |low − prev_close|)`.
/// Output is aligned with `highs`.
pub fn true_range(highs: &[f64], lows: &[f64], closes: &[f64]) -> Vec<Option<f64>> {
    let n = highs.len().min(lows.len()).min(closes.len());
    let mut out = vec![None; highs.len()];
    if n == 0 {
        return out;
    }
    out[0] = Some(highs[0] - lows[0]);
    for i in 1..n {
        let prev = closes[i - 1];
        let range = highs[i] - lows[i];
        out[i] = Some(
            range
                .max((highs[i] - prev).abs())
                .max((lows[i] - prev).abs()),
        );
    }
    out
}

/// Average True Range with Wilder smoothing.
///
/// The first defined value at index `period` is the simple mean of true ranges
/// at indices `1..=period` (bar 0 has no previous close, so it is excluded).
/// Later values follow `ATR_t = (ATR_{t-1} × (period − 1) + TR_t) / period`.
/// Output is aligned with `highs`.
pub fn atr(highs: &[f64], lows: &[f64], closes: &[f64], period: usize) -> Vec<Option<f64>> {
    let n = highs.len().min(lows.len()).min(closes.len());
    let mut out = vec![None; highs.len()];
    if period == 0 || n <= period {
        return out;
    }
    let tr = true_range(&highs[..n], &lows[..n], &closes[..n]);
    let mut sum = 0.0;
    for t in &tr[1..=period] {
        sum += t.unwrap_or(0.0);
    }
    let mut current = sum / period as f64;
    out[period] = Some(current);
    for i in (period + 1)..n {
        let t = tr[i].unwrap_or(0.0);
        current = (current * (period as f64 - 1.0) + t) / period as f64;
        out[i] = Some(current);
    }
    out
}

/// Bollinger Bands: `(middle, upper, lower)` aligned with `values`.
///
/// Middle = SMA(`period`); σ = population standard deviation of the same window
/// (`sqrt(mean((x − middle)²))`); upper = middle + `mult`×σ; lower = middle −
/// `mult`×σ. Undefined positions are `None`.
pub fn bollinger(values: &[f64], period: usize, mult: f64) -> TripleLine {
    let n = values.len();
    let mut upper = vec![None; n];
    let mut lower = vec![None; n];
    let middle = sma(values, period);
    if period == 0 || period > n || !mult.is_finite() {
        return (middle, upper, lower);
    }
    for i in (period - 1)..n {
        let mean = middle[i].unwrap_or(0.0);
        let window = &values[i + 1 - period..=i];
        let var = window
            .iter()
            .map(|v| {
                let d = v - mean;
                d * d
            })
            .sum::<f64>()
            / period as f64;
        let sd = var.sqrt();
        upper[i] = Some(mean + mult * sd);
        lower[i] = Some(mean - mult * sd);
    }
    (middle, upper, lower)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn approx(a: Option<f64>, b: f64, tol: f64) {
        let a = a.expect("expected Some");
        assert!((a - b).abs() <= tol, "got {a}, expected {b}");
    }

    #[test]
    fn sma_basic() {
        let out = sma(&[1.0, 2.0, 3.0, 4.0, 5.0], 3);
        assert_eq!(out[0], None);
        assert_eq!(out[1], None);
        approx(out[2], 2.0, 1e-12);
        approx(out[3], 3.0, 1e-12);
        approx(out[4], 4.0, 1e-12);
    }

    #[test]
    fn sma_edge_cases() {
        assert!(sma(&[], 3).is_empty());
        assert_eq!(sma(&[1.0, 2.0], 3), vec![None, None]);
        assert_eq!(sma(&[1.0, 2.0], 0), vec![None, None]);
    }

    #[test]
    fn ema_seed_and_recursion() {
        // period 3: seed = SMA(1,2,3) = 2.0; alpha = 0.5
        // next: 0.5*4 + 0.5*2 = 3.0; next: 0.5*5 + 0.5*3 = 4.0
        let out = ema(&[1.0, 2.0, 3.0, 4.0, 5.0], 3);
        assert_eq!(out[0], None);
        assert_eq!(out[1], None);
        approx(out[2], 2.0, 1e-12);
        approx(out[3], 3.0, 1e-12);
        approx(out[4], 4.0, 1e-12);
    }

    #[test]
    fn rsi_bounds_and_edges() {
        let rising: Vec<f64> = (1..=20).map(|x| x as f64).collect();
        let out = rsi(&rising, 14);
        assert_eq!(out[13], None);
        approx(out[14], 100.0, 1e-12);

        let flat = vec![100.0; 20];
        approx(rsi(&flat, 14)[14], 50.0, 1e-12);

        let falling: Vec<f64> = (1..=20).rev().map(|x| x as f64).collect();
        approx(rsi(&falling, 14)[14], 0.0, 1e-12);
    }

    #[test]
    fn rsi_wilder_reference() {
        // Classic 14-period dataset. First window (indices 1..=14):
        // gains sum = 3.34, losses sum = 1.40 → avg_gain = 0.238571, avg_loss = 0.1
        // RS = 2.385714 → RSI = 100 − 100 / (1 + RS) = 70.464135…
        let closes = [
            44.34, 44.09, 44.15, 43.61, 44.33, 44.83, 45.10, 45.42, 45.84, 46.08, 45.89, 46.03,
            45.61, 46.28, 46.28, 46.00, 46.03, 46.41, 46.22, 45.64,
        ];
        let out = rsi(&closes, 14);
        approx(out[14], 70.464135, 1e-4);
        // Second value uses Wilder smoothing:
        // avg_gain = (0.238571*13 + 0)/14 = 0.221530, avg_loss = (0.1*13 + 0.28)/14 = 0.112857
        // RS = 1.962857 → RSI = 66.2497…
        approx(out[15], 66.249673, 1e-3);
    }

    #[test]
    fn vwap_basic() {
        let tp = [100.0, 102.0, 104.0];
        let vol = [10.0, 20.0, 30.0];
        let out = vwap(&tp, &vol);
        // cumulative: (1000)/10 = 100; (1000+2040)/30 = 101.3333; (+3120)/60 = 102.6667
        approx(out[0], 100.0, 1e-9);
        approx(out[1], 3040.0 / 30.0, 1e-9);
        approx(out[2], 6160.0 / 60.0, 1e-9);
    }

    #[test]
    fn vwap_zero_volume_is_none() {
        let out = vwap(&[100.0, 101.0], &[0.0, 0.0]);
        assert_eq!(out, vec![None, None]);
    }

    #[test]
    fn macd_alignment_and_definition() {
        let values: Vec<f64> = (0..60)
            .map(|i| 100.0 + (i as f64 * 0.5).sin() * 5.0 + i as f64 * 0.1)
            .collect();
        let (m, s, h) = macd(&values, 12, 26, 9);
        assert_eq!(m[24], None);
        assert!(m[25].is_some());
        // signal needs 9 defined MACD values, starting at index 25 → first at 25+8 = 33
        assert!(s[32].is_none());
        assert!(s[33].is_some());
        assert!(h[33].is_some());
        for i in 0..values.len() {
            match (m[i], s[i], h[i]) {
                (Some(mv), Some(sv), Some(hv)) => assert!((mv - sv - hv).abs() < 1e-12),
                _ => {}
            }
        }
    }

    #[test]
    fn true_range_uses_previous_close() {
        let tr = true_range(&[10.0, 12.5, 13.0], &[9.0, 11.5, 12.0], &[9.5, 12.4, 12.5]);
        // bar 0: high − low
        approx(tr[0], 1.0, 1e-12);
        // bar 1 gaps up: |high − prev_close| = |12.5 − 9.5| = 3.0 beats high − low = 1.0
        approx(tr[1], 3.0, 1e-12);
        // bar 2 inside prior range: high − low = 1.0, |13 − 12.4| = 0.6, |12 − 12.4| = 0.4 → 1.0
        approx(tr[2], 1.0, 1e-12);
        assert_eq!(true_range(&[], &[], &[]), Vec::<Option<f64>>::new());
    }

    #[test]
    fn atr_seed_and_wilder_smoothing() {
        let highs = [10.0, 11.0, 12.0, 11.0, 13.0, 14.0];
        let lows = [9.0, 10.0, 10.0, 9.0, 11.0, 12.0];
        let closes = [9.5, 10.5, 11.5, 9.5, 12.5, 13.5];
        // TR: 1.0, 1.5, 2.0, 2.5, 3.5, 2.0
        let out = atr(&highs, &lows, &closes, 3);
        assert_eq!(out[0], None);
        assert_eq!(out[1], None);
        assert_eq!(out[2], None);
        // seed at index 3: mean(TR[1..=3]) = (1.5 + 2.0 + 2.5) / 3
        approx(out[3], 2.0, 1e-12);
        // Wilder: (2.0*2 + 3.5) / 3 = 2.5
        approx(out[4], 2.5, 1e-12);
        // (2.5*2 + 2.0) / 3 = 2.3333…
        approx(out[5], 7.0 / 3.0, 1e-12);

        // Edge cases: period 0, too short, or mismatched slices clamp to shortest.
        assert_eq!(atr(&highs, &lows, &closes, 0), vec![None; 6]);
        assert_eq!(atr(&highs, &lows, &closes, 6), vec![None; 6]);
        let short = atr(&highs[..3], &lows[..3], &closes[..3], 3);
        assert_eq!(short, vec![None; 3]);
    }

    #[test]
    fn bollinger_population_stddev() {
        // window [1,2,3]: mean 2, var = 2/3, sd = sqrt(2/3) ≈ 0.81649658
        let (mid, up, lo) = bollinger(&[1.0, 2.0, 3.0, 4.0, 5.0], 3, 2.0);
        assert_eq!(mid[0], None);
        assert_eq!(mid[1], None);
        approx(mid[2], 2.0, 1e-12);
        approx(up[2], 2.0 + 2.0 * (2.0_f64 / 3.0).sqrt(), 1e-12);
        approx(lo[2], 2.0 - 2.0 * (2.0_f64 / 3.0).sqrt(), 1e-12);
        // window [2,3,4]: mean 3
        approx(mid[3], 3.0, 1e-12);
        approx(up[3], 3.0 + 2.0 * (2.0_f64 / 3.0).sqrt(), 1e-12);
        // window [3,4,5]: mean 4
        approx(mid[4], 4.0, 1e-12);

        // Constant series has zero width.
        let (m, u, l) = bollinger(&[7.0; 5], 3, 2.0);
        approx(m[4], 7.0, 1e-12);
        approx(u[4], 7.0, 1e-12);
        approx(l[4], 7.0, 1e-12);

        // Edge cases: undefined positions stay None.
        assert_eq!(bollinger(&[1.0, 2.0], 3, 2.0).0, vec![None, None]);
        assert_eq!(
            bollinger(&[1.0, 2.0, 3.0], 0, 2.0).0,
            vec![None, None, None]
        );
        let (m, u, l) = bollinger(&[1.0, 2.0, 3.0], 2, f64::NAN);
        assert!(m[1].is_some());
        assert_eq!(u, vec![None, None, None]);
        assert_eq!(l, vec![None, None, None]);
    }
}
