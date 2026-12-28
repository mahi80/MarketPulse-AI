// Dev-only fixture generator for tests/indicators_golden.rs.
//
// Produces tests/golden/indicators.json: a deterministic 60-bar OHLCV series
// plus expected outputs for every indicator, computed with an independent
// JavaScript re-implementation of the documented definitions. Run from this
// directory with: node gen_indicators_golden.mjs
//
// The fixture pins the Rust indicator library against regressions; Rust tests
// fail if any defined value drifts by more than `tolerance` or if a null
// position changes.

import { writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));

// --- Deterministic bars (integer paise arithmetic, then /100) ---
function makeBars(n) {
  const bars = [];
  let prevClose = 2400000; // 24000.00
  for (let i = 0; i < n; i++) {
    const openC = prevClose;
    const drift = Math.round(
      180 * Math.sin(i * 0.42) + 90 * Math.cos(i * 0.17) + 25 * ((i % 7) - 3),
    );
    const closeC = Math.max(1000, openC + drift);
    const highC = Math.max(openC, closeC) + Math.round(40 + 25 * Math.abs(Math.sin(i * 0.31)));
    const lowC = Math.min(openC, closeC) - Math.round(35 + 20 * Math.abs(Math.cos(i * 0.23)));
    const volume = Math.round(1000 + 400 * Math.abs(Math.sin(i * 0.5)) + (i % 5) * 120);
    bars.push({
      ts: 1735300000 + i * 300,
      open: openC / 100,
      high: highC / 100,
      low: lowC / 100,
      close: closeC / 100,
      volume,
    });
    prevClose = closeC;
  }
  return bars;
}

const round10 = (x) => (x === null ? null : Number(x.toFixed(10)));

function sma(values, period) {
  const out = Array(values.length).fill(null);
  if (period === 0 || period > values.length) return out;
  for (let i = period - 1; i < values.length; i++) {
    let sum = 0;
    for (let j = i - period + 1; j <= i; j++) sum += values[j];
    out[i] = sum / period;
  }
  return out;
}

function ema(values, period) {
  const out = Array(values.length).fill(null);
  if (period === 0 || period > values.length) return out;
  let seed = 0;
  for (let i = 0; i < period; i++) seed += values[i];
  let current = seed / period;
  out[period - 1] = current;
  const alpha = 2 / (period + 1);
  for (let i = period; i < values.length; i++) {
    current = alpha * values[i] + (1 - alpha) * current;
    out[i] = current;
  }
  return out;
}

function rsiFromAvgs(avgGain, avgLoss) {
  if (avgLoss === 0) return avgGain === 0 ? 50 : 100;
  return 100 - 100 / (1 + avgGain / avgLoss);
}

function rsi(values, period) {
  const out = Array(values.length).fill(null);
  if (period === 0 || values.length <= period) return out;
  let gain = 0;
  let loss = 0;
  for (let i = 1; i <= period; i++) {
    const ch = values[i] - values[i - 1];
    if (ch >= 0) gain += ch;
    else loss -= ch;
  }
  let avgGain = gain / period;
  let avgLoss = loss / period;
  out[period] = rsiFromAvgs(avgGain, avgLoss);
  for (let i = period + 1; i < values.length; i++) {
    const ch = values[i] - values[i - 1];
    const g = ch >= 0 ? ch : 0;
    const l = ch >= 0 ? 0 : -ch;
    avgGain = (avgGain * (period - 1) + g) / period;
    avgLoss = (avgLoss * (period - 1) + l) / period;
    out[i] = rsiFromAvgs(avgGain, avgLoss);
  }
  return out;
}

function trueRange(bars) {
  return bars.map((b, i) => {
    if (i === 0) return b.high - b.low;
    const prev = bars[i - 1].close;
    return Math.max(b.high - b.low, Math.abs(b.high - prev), Math.abs(b.low - prev));
  });
}

function atr(bars, period) {
  const out = Array(bars.length).fill(null);
  if (period === 0 || bars.length <= period) return out;
  const tr = trueRange(bars);
  let sum = 0;
  for (let i = 1; i <= period; i++) sum += tr[i];
  let current = sum / period;
  out[period] = current;
  for (let i = period + 1; i < bars.length; i++) {
    current = (current * (period - 1) + tr[i]) / period;
    out[i] = current;
  }
  return out;
}

function bollinger(values, period, mult) {
  const n = values.length;
  const middle = sma(values, period);
  const upper = Array(n).fill(null);
  const lower = Array(n).fill(null);
  if (period === 0 || period > n) return { middle, upper, lower };
  for (let i = period - 1; i < n; i++) {
    const mean = middle[i];
    let sq = 0;
    for (let j = i - period + 1; j <= i; j++) {
      const d = values[j] - mean;
      sq += d * d;
    }
    const sd = Math.sqrt(sq / period);
    upper[i] = mean + mult * sd;
    lower[i] = mean - mult * sd;
  }
  return { middle, upper, lower };
}

function macd(values, fast, slow, signal) {
  const n = values.length;
  const line = Array(n).fill(null);
  const sig = Array(n).fill(null);
  const hist = Array(n).fill(null);
  if (fast === 0 || slow === 0 || signal === 0 || fast >= slow || slow > n) {
    return { line, sig, hist };
  }
  const ef = ema(values, fast);
  const es = ema(values, slow);
  const offset = slow - 1;
  const defined = [];
  for (let i = offset; i < n; i++) {
    if (ef[i] !== null && es[i] !== null) {
      const m = ef[i] - es[i];
      line[i] = m;
      defined.push(m);
    }
  }
  const s = ema(defined, signal);
  for (let j = 0; j < s.length; j++) {
    if (s[j] !== null) {
      const idx = offset + j;
      sig[idx] = s[j];
      if (line[idx] !== null) hist[idx] = line[idx] - s[j];
    }
  }
  return { line, sig, hist };
}

function vwap(bars) {
  const out = Array(bars.length).fill(null);
  let cumPv = 0;
  let cumV = 0;
  for (let i = 0; i < bars.length; i++) {
    const tp = (bars[i].high + bars[i].low + bars[i].close) / 3;
    cumPv += tp * bars[i].volume;
    cumV += bars[i].volume;
    if (cumV > 0) out[i] = cumPv / cumV;
  }
  return out;
}

// --- Build fixture ---
const bars = makeBars(60);
const closes = bars.map((b) => b.close);

const sma5 = sma(closes, 5);
const ema12 = ema(closes, 12);
const rsi14 = rsi(closes, 14);
const atr14 = atr(bars, 14);
const bb = bollinger(closes, 20, 2);
const md = macd(closes, 12, 26, 9);
const vw = vwap(bars);

// --- Sanity invariants (independent of Rust) ---
const definedCount = (a) => a.filter((v) => v !== null).length;
if (definedCount(sma5) !== 56) throw new Error("sma5 defined count");
if (sma5[3] !== null || sma5[4] === null) throw new Error("sma5 alignment");
const manualSma4 = (closes[0] + closes[1] + closes[2] + closes[3] + closes[4]) / 5;
if (Math.abs(sma5[4] - manualSma4) > 1e-12) throw new Error("sma5 manual mismatch");
for (const v of rsi14) {
  if (v !== null && (v < 0 || v > 100)) throw new Error("rsi out of range");
}
if (bb.middle[18] !== null || bb.middle[19] === null) throw new Error("bollinger alignment");
for (let i = 0; i < bars.length; i++) {
  if (bb.middle[i] !== null) {
    if (!(bb.upper[i] >= bb.middle[i] && bb.middle[i] >= bb.lower[i])) {
      throw new Error("bollinger ordering");
    }
  }
  if (md.line[i] !== null && md.sig[i] !== null) {
    if (Math.abs(md.line[i] - md.sig[i] - md.hist[i]) > 1e-9) throw new Error("macd hist");
  }
}
if (atr14[13] !== null || atr14[14] === null) throw new Error("atr alignment");
if (md.line[24] !== null || md.line[25] === null) throw new Error("macd line alignment");
if (md.sig[32] !== null || md.sig[33] === null) throw new Error("macd signal alignment");
if (vw.some((v) => v === null)) throw new Error("vwap defined count");

const fixture = {
  description:
    "Deterministic 60-bar OHLCV fixture and expected indicator outputs; regenerate with node gen_indicators_golden.mjs",
  generated_by: "gen_indicators_golden.mjs",
  tolerance: 1e-8,
  bars,
  cases: {
    sma_5: {
      type: "sma",
      params: { period: 5 },
      lines: { value: sma5.map(round10) },
    },
    ema_12: {
      type: "ema",
      params: { period: 12 },
      lines: { value: ema12.map(round10) },
    },
    rsi_14: {
      type: "rsi",
      params: { period: 14 },
      lines: { value: rsi14.map(round10) },
    },
    atr_14: {
      type: "atr",
      params: { period: 14 },
      lines: { value: atr14.map(round10) },
    },
    bollinger_20_2: {
      type: "bollinger",
      params: { period: 20, stddev: 2 },
      lines: {
        middle: bb.middle.map(round10),
        upper: bb.upper.map(round10),
        lower: bb.lower.map(round10),
      },
    },
    macd_12_26_9: {
      type: "macd",
      params: { fast: 12, slow: 26, signal: 9 },
      lines: {
        macd: md.line.map(round10),
        signal: md.sig.map(round10),
        histogram: md.hist.map(round10),
      },
    },
    vwap: {
      type: "vwap",
      params: {},
      lines: { value: vw.map(round10) },
    },
  },
};

const outPath = join(here, "indicators.json");
writeFileSync(outPath, JSON.stringify(fixture, null, 2) + "\n");
console.log(`wrote ${outPath}`);
console.log("spot checks:", {
  sma5_4: sma5[4],
  sma5_59: round10(sma5[59]),
  ema12_11: round10(ema12[11]),
  ema12_59: round10(ema12[59]),
  rsi14_14: round10(rsi14[14]),
  rsi14_59: round10(rsi14[59]),
  atr14_14: round10(atr14[14]),
  atr14_59: round10(atr14[59]),
  bb_mid_19: round10(bb.middle[19]),
  macd_25: round10(md.line[25]),
  macd_sig_33: round10(md.sig[33]),
  vwap_0: round10(vw[0]),
  vwap_59: round10(vw[59]),
});
