import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { AttributionReportView } from "./AttributionPanel";
import type { AttributionBucket, AttributionReport } from "../types";

const bucket = (over: Partial<AttributionBucket> = {}): AttributionBucket => ({
  state: "trend-up",
  trades: 32,
  wins: 20,
  losses: 10,
  breakeven: 2,
  win_rate: 0.625,
  win_rate_ci: { low: 0.455, high: 0.769, confidence: 0.95, method: "wilson" },
  gross_pnl: 1100,
  net_pnl: 900,
  costs: 200,
  avg_net_pnl: 28.1,
  net_pnl_ci: { low: 5.5, high: 50.5, confidence: 0.95, method: "normal" },
  share: 0.64,
  sample_tier: "adequate",
  ...over,
});

const report: AttributionReport = {
  version: "attribution-v1",
  run_id: "run-42",
  run_created_at: "2026-12-28T03:30:00Z",
  symbol: "RELIANCE",
  strategy: "ema_cross",
  inputs_fingerprint: "sha256:abcdef0123456789",
  trades: 55,
  attributed: 50,
  wins: 33,
  losses: 20,
  breakeven: 2,
  win_rate: 0.6,
  win_rate_ci: { low: 0.268, high: 0.732, confidence: 0.95, method: "wilson" },
  gross_pnl: 1500,
  net_pnl: 1200,
  costs: 300,
  avg_net_pnl: 21.82,
  net_pnl_ci: { low: 2.5, high: 26.3, confidence: 0.95, method: "normal" },
  bars: 250,
  bars_first_ts: 1777261500,
  bars_last_ts: 1777275900,
  dataset: {
    symbol: "RELIANCE",
    source: "csv-import",
    licence: "own",
    entitlement: "own",
    bars: 250,
    first_ts: 1777261500,
    last_ts: 1777275900,
  },
  regime_version: "regime-v1",
  regime_as_of_ts: 1777275900,
  current_states: {
    trend: "trend-up",
    volatility: "normal",
    participation: "heavy",
    event: "normal",
  },
  dimensions: [
    {
      name: "trend",
      buckets: [
        bucket(),
        bucket({
          state: "range",
          trades: 13,
          wins: 6,
          losses: 7,
          breakeven: 0,
          win_rate: 0.4615,
          win_rate_ci: { low: 0.232, high: 0.708, confidence: 0.95, method: "wilson" },
          gross_pnl: 200,
          net_pnl: 100,
          costs: 100,
          avg_net_pnl: 7.69,
          net_pnl_ci: { low: -8.1, high: 23.5, confidence: 0.95, method: "normal" },
          share: 0.26,
          sample_tier: "small",
        }),
        bucket({
          state: "trend-down",
          trades: 5,
          wins: 1,
          losses: 4,
          breakeven: 0,
          win_rate: 0.2,
          win_rate_ci: { low: 0.036, high: 0.624, confidence: 0.95, method: "wilson" },
          gross_pnl: -50,
          net_pnl: -100,
          costs: 50,
          avg_net_pnl: -20,
          net_pnl_ci: undefined,
          share: 0.1,
          sample_tier: "insufficient",
        }),
      ],
    },
    { name: "volatility", buckets: [] },
    {
      name: "participation",
      buckets: [
        bucket({
          state: "heavy",
          trades: 50,
          wins: 33,
          losses: 15,
          breakeven: 2,
          win_rate: 0.66,
          gross_pnl: 1500,
          net_pnl: 1200,
          costs: 300,
          avg_net_pnl: 24,
          net_pnl_ci: { low: 4, high: 44, confidence: 0.95, method: "normal" },
          share: 1,
        }),
      ],
    },
    {
      name: "event",
      buckets: [bucket({ state: "normal", share: 1, trades: 50, net_pnl: 1200 })],
    },
  ],
  trade_attribution: [
    {
      index: 0,
      entry_ts: 1777261500,
      exit_ts: 1777263300,
      qty: 75,
      gross_pnl: 47.5,
      costs: 5,
      net_pnl: 42.5,
      win: true,
      attributed: true,
      regime_ts: 1777261200,
      trend: "trend-up",
      volatility: "normal",
      participation: "heavy",
      event: "normal",
    },
    {
      index: 1,
      entry_ts: 1777250000,
      exit_ts: 1777251800,
      qty: 75,
      gross_pnl: -10,
      costs: 5,
      net_pnl: -15,
      win: false,
      attributed: false,
      regime_ts: 0,
      trend: "unknown",
      volatility: "unknown",
      participation: "unknown",
      event: "unknown",
    },
    {
      index: 2,
      entry_ts: 1777276000,
      exit_ts: 1777276100,
      qty: 75,
      gross_pnl: 0,
      costs: 0,
      net_pnl: 0,
      win: false,
      attributed: true,
      regime_ts: 1777275900,
      trend: "trend-up",
      volatility: "normal",
      participation: "heavy",
      event: "normal",
    },
  ],
  thresholds: { insufficient_below: 10, small_below: 30, confidence_level: 0.95 },
  warnings: [
    "12 of 16 regime buckets have fewer than 10 trades (insufficient sample); treat them as anecdotal",
  ],
  assumptions: [
    "Trade t is attributed to the latest stabilized regime timeline point whose ts is strictly before entry_ts (next-bar-open fills).",
    "Wins are net_pnl > 0; break-even is tracked separately; win_rate = wins / trades.",
    "Win-rate intervals use the Wilson score interval at 95%; mean net P&L intervals use mean ± 1.96 standard errors.",
    "Sample tiers: <10 insufficient, 10–29 small, >=30 adequate (precision only, not significance).",
    "Attribution is observational: regime states describe context, not causal drivers.",
  ],
  limitations: [
    "Regime labels come from the current classifier and change if it is re-tuned.",
    "Attribution is per-symbol; broader market context is not modelled.",
    "Small-sample buckets have wide intervals; do not infer patterns from them.",
    "P&L and costs are modelled by the backtester; reconcile actual fills separately.",
  ],
};

const render = (over: Partial<AttributionReport> = {}) =>
  renderToStaticMarkup(<AttributionReportView report={{ ...report, ...over }} />);

describe("AttributionReportView", () => {
  it("renders the header, sample badge and headline stats with intervals", () => {
    const html = render();
    expect(html).toContain("Regime attribution");
    expect(html).toContain("RELIANCE");
    expect(html).toContain("run-42");
    expect(html).toContain("ema_cross");
    expect(html).toContain("regime-v1");
    expect(html).toContain("attribution-v1");
    expect(html).toContain("adequate sample (50 attributed)");

    expect(html).toContain("50 attributed");
    expect(html).toContain("60.0%");
    expect(html).toContain("26.8%–73.2% · 95% Wilson");
    expect(html).toContain("33 / 20");
    expect(html).toContain("2 break-even");
    expect(html).toContain("+1,200.00");
    expect(html).toContain("avg +21.82 · CI +2.5 to +26.3");
    expect(html).toContain("300.00");
  });

  it("maps overall sample size to the badge tone", () => {
    expect(render({ attributed: 0 })).toContain("no attributed trades");
    expect(render({ attributed: 5 })).toContain("insufficient sample (5 attributed)");
    expect(render({ attributed: 20 })).toContain("small sample (20 attributed)");
  });

  it("renders the current regime vector chips", () => {
    const html = render();
    expect(html).toContain("Current regime vector");
    expect(html).toContain("Trend");
    expect(html).toContain("trend-up");
    expect(html).toContain("Volatility");
    expect(html).toContain("normal");
    expect(html).toContain("Participation");
    expect(html).toContain("heavy");
    expect(html).toContain("Event proximity");
  });

  it("renders per-dimension bucket tables with shares, CIs and sample tiers", () => {
    const html = render();
    expect(html).toContain("Trend (3 states)");
    expect(html).toContain("Volatility (0 states)");
    expect(html).toContain("No attributed trades for this dimension.");
    expect(html).toContain("Participation (1 state)");

    // trend-up bucket (adequate)
    expect(html).toContain(">trend-up</span>");
    expect(html).toContain("64.0%");
    expect(html).toContain("62.5%");
    expect(html).toContain("45.5%–76.9%");
    expect(html).toContain("+28.10");
    expect(html).toContain("+900.00");
    expect(html).toContain("+5.5 to +50.5");
    expect(html).toContain(">adequate</span>");

    // range bucket (small)
    expect(html).toContain(">range</span>");
    expect(html).toContain("46.2%");
    expect(html).toContain("23.2%–70.8%");
    expect(html).toContain("+7.69");
    expect(html).toContain(">small</span>");

    // trend-down bucket (insufficient, single-metric CI missing)
    expect(html).toContain(">trend-down</span>");
    expect(html).toContain("20.0%");
    expect(html).toContain("-20.00");
    expect(html).toContain("-100.00");
    expect(html).toContain(">insufficient</span>");
    expect(html).toContain("—");

    expect(html).toContain("Share is of 50 attributed trade");
    expect(html).toContain("&lt;10 insufficient · 10–29 small · ≥30 adequate");
  });

  it("renders trade attribution rows, unknown states and break-even", () => {
    const html = render();
    expect(html).toContain("Trade attribution (3)");
    expect(html).toContain("+42.50");
    expect(html).toContain("-15.00");
    expect(html).toContain(">win</span>");
    expect(html).toContain(">loss</span>");
    expect(html).toContain(">break-even</span>");
    expect(html).toContain("unknown");
    expect(html).toContain("unattributed trades are excluded from buckets");
  });

  it("renders warnings, evidence, provenance and thresholds", () => {
    const html = render();
    expect(html).toContain("report-warnings");
    expect(html).toContain("12 of 16 regime buckets have fewer than 10 trades");

    expect(html).toContain("Evidence &amp; thresholds");
    expect(html).toContain("50 of 55 trades");
    expect(html).toContain("95% (Wilson win rate, normal mean net)");
    expect(html).toContain("250 ·");
    expect(html).toContain("RELIANCE · csv-import · licence own · own");
    expect(html).toContain("sha256:abcdef0123456789");

    expect(html).toContain("Assumptions");
    expect(html).toContain("latest stabilized regime timeline point");
    expect(html).toContain("Limitations");
    expect(html).toContain("do not infer patterns from them");
  });

  it("handles a run with no trades", () => {
    const html = render({
      trades: 0,
      attributed: 0,
      wins: 0,
      losses: 0,
      breakeven: 0,
      win_rate: 0,
      win_rate_ci: undefined,
      gross_pnl: 0,
      net_pnl: 0,
      costs: 0,
      avg_net_pnl: 0,
      net_pnl_ci: undefined,
      dimensions: [{ name: "trend", buckets: [] }],
      trade_attribution: [],
      warnings: ["backtest run has no trades to attribute"],
    });
    expect(html).toContain("no attributed trades");
    expect(html).toContain("no interval");
    expect(html).toContain("This run has no trades to attribute.");
    expect(html).toContain("backtest run has no trades to attribute");
    expect(html).toContain("0.0%");
  });
});
