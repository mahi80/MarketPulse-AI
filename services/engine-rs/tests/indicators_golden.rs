//! Golden tests for the indicator library.
//!
//! `golden/indicators.json` is a deterministic 60-bar fixture whose expected
//! outputs were produced by an independent JavaScript re-implementation (see
//! `golden/gen_indicators_golden.mjs`). Every defined value must match within
//! the fixture tolerance and every undefined slot must remain `null`.

use mp_engine::backtest::Bar;
use mp_engine::indicators::{atr, bollinger, ema, macd, rsi, sma, vwap};
use serde_json::Value;

const GOLDEN: &str = include_str!("golden/indicators.json");

fn parse_line(v: &Value) -> Vec<Option<f64>> {
    v.as_array()
        .expect("line must be an array")
        .iter()
        .map(|x| {
            if x.is_null() {
                None
            } else {
                Some(x.as_f64().expect("number"))
            }
        })
        .collect()
}

fn assert_line(actual: &[Option<f64>], expected: &[Option<f64>], tol: f64, label: &str) {
    assert_eq!(
        actual.len(),
        expected.len(),
        "{label}: length {} != {}",
        actual.len(),
        expected.len()
    );
    for (i, (a, e)) in actual.iter().zip(expected.iter()).enumerate() {
        match (a, e) {
            (None, None) => {}
            (Some(av), Some(ev)) => {
                let diff = (av - ev).abs();
                assert!(
                    diff <= tol,
                    "{label}[{i}]: got {av}, expected {ev} (diff {diff:e} > tol {tol:e})"
                );
            }
            _ => panic!("{label}[{i}]: definedness mismatch: got {a:?}, expected {e:?}"),
        }
    }
}

fn last_defined(values: &[Option<f64>]) -> Option<f64> {
    values.iter().rev().find_map(|v| *v)
}

#[test]
fn golden_fixture_matches_rust_indicators() {
    let root: Value = serde_json::from_str(GOLDEN).expect("golden json parses");
    let tol = root["tolerance"].as_f64().expect("tolerance");
    let bars: Vec<Bar> = serde_json::from_value(root["bars"].clone()).expect("bars parse");
    assert_eq!(bars.len(), 60);
    let cases = root["cases"].as_object().expect("cases object");

    let closes: Vec<f64> = bars.iter().map(|b| b.close).collect();
    let highs: Vec<f64> = bars.iter().map(|b| b.high).collect();
    let lows: Vec<f64> = bars.iter().map(|b| b.low).collect();
    let volumes: Vec<f64> = bars.iter().map(|b| b.volume).collect();
    let typical: Vec<f64> = bars
        .iter()
        .map(|b| (b.high + b.low + b.close) / 3.0)
        .collect();

    // SMA
    {
        let c = &cases["sma_5"];
        assert_eq!(c["type"], "sma");
        let period = c["params"]["period"].as_u64().unwrap() as usize;
        let actual = sma(&closes, period);
        assert_line(&actual, &parse_line(&c["lines"]["value"]), tol, "sma_5");
    }

    // EMA
    {
        let c = &cases["ema_12"];
        assert_eq!(c["type"], "ema");
        let period = c["params"]["period"].as_u64().unwrap() as usize;
        let actual = ema(&closes, period);
        assert_line(&actual, &parse_line(&c["lines"]["value"]), tol, "ema_12");
    }

    // RSI (Wilder)
    {
        let c = &cases["rsi_14"];
        assert_eq!(c["type"], "rsi");
        let period = c["params"]["period"].as_u64().unwrap() as usize;
        let actual = rsi(&closes, period);
        assert_line(&actual, &parse_line(&c["lines"]["value"]), tol, "rsi_14");
        for v in actual.iter().flatten() {
            assert!((0.0..=100.0).contains(v), "rsi out of bounds: {v}");
        }
    }

    // ATR (Wilder, seeded from TR[1..=period])
    {
        let c = &cases["atr_14"];
        assert_eq!(c["type"], "atr");
        let period = c["params"]["period"].as_u64().unwrap() as usize;
        let actual = atr(&highs, &lows, &closes, period);
        assert_line(&actual, &parse_line(&c["lines"]["value"]), tol, "atr_14");
        assert!(actual[..period].iter().all(|v| v.is_none()));
        assert!(actual[period].is_some());
    }

    // Bollinger Bands
    {
        let c = &cases["bollinger_20_2"];
        assert_eq!(c["type"], "bollinger");
        let period = c["params"]["period"].as_u64().unwrap() as usize;
        let mult = c["params"]["stddev"].as_f64().unwrap();
        let (mid, up, lo) = bollinger(&closes, period, mult);
        assert_line(
            &mid,
            &parse_line(&c["lines"]["middle"]),
            tol,
            "bollinger.middle",
        );
        assert_line(
            &up,
            &parse_line(&c["lines"]["upper"]),
            tol,
            "bollinger.upper",
        );
        assert_line(
            &lo,
            &parse_line(&c["lines"]["lower"]),
            tol,
            "bollinger.lower",
        );
        for i in 0..bars.len() {
            if let (Some(m), Some(u), Some(l)) = (mid[i], up[i], lo[i]) {
                assert!(u >= m && m >= l, "bollinger ordering broken at {i}");
            }
        }
    }

    // MACD
    {
        let c = &cases["macd_12_26_9"];
        assert_eq!(c["type"], "macd");
        let fast = c["params"]["fast"].as_u64().unwrap() as usize;
        let slow = c["params"]["slow"].as_u64().unwrap() as usize;
        let signal = c["params"]["signal"].as_u64().unwrap() as usize;
        let (line, sig, hist) = macd(&closes, fast, slow, signal);
        assert_line(&line, &parse_line(&c["lines"]["macd"]), tol, "macd.line");
        assert_line(&sig, &parse_line(&c["lines"]["signal"]), tol, "macd.signal");
        assert_line(
            &hist,
            &parse_line(&c["lines"]["histogram"]),
            tol,
            "macd.histogram",
        );
        // Alignment pinned by the fixture: line starts at slow-1, signal at
        // slow-1 + signal-1.
        assert_eq!(line[slow - 2], None);
        assert!(line[slow - 1].is_some());
        assert_eq!(sig[slow + signal - 3], None);
        assert!(sig[slow + signal - 2].is_some());
    }

    // Session VWAP (whole fixture treated as one session)
    {
        let c = &cases["vwap"];
        assert_eq!(c["type"], "vwap");
        let actual = vwap(&typical, &volumes);
        assert_line(&actual, &parse_line(&c["lines"]["value"]), tol, "vwap");
    }
}

#[test]
fn golden_latest_values_are_last_defined_samples() {
    let root: Value = serde_json::from_str(GOLDEN).expect("golden json parses");
    let tol = root["tolerance"].as_f64().expect("tolerance");
    let bars: Vec<Bar> = serde_json::from_value(root["bars"].clone()).expect("bars parse");
    let closes: Vec<f64> = bars.iter().map(|b| b.close).collect();
    let cases = root["cases"].as_object().expect("cases object");

    // The `latest` value exposed by the API must be the last defined sample.
    let checks: [(&str, Vec<Option<f64>>); 3] = [
        ("sma_5", sma(&closes, 5)),
        ("ema_12", ema(&closes, 12)),
        ("rsi_14", rsi(&closes, 14)),
    ];
    for (key, actual) in checks {
        let expected = parse_line(&cases[key]["lines"]["value"]);
        let want_latest = expected.iter().rev().find_map(|v| *v).unwrap();
        let got_latest = last_defined(&actual).unwrap();
        assert!(
            (got_latest - want_latest).abs() <= tol,
            "{key} latest: got {got_latest}, expected {want_latest}"
        );
    }
}
