import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { RunDetail } from "./RunDetail";
import type { Report, Trade } from "../types";

const trade: Trade = {
  entry_ts: 1777261500,
  entry_price: 100.5,
  exit_ts: 1777283100,
  exit_price: 104,
  qty: 120,
  gross_pnl: 420,
  costs: 49.7629114,
  entry_cost: 24.050434,
  exit_cost: 25.7124774,
  fills: 3,
  net_pnl: 370.2370886,
};

const v2Report: Report = {
  version: "backtest-v2",
  engine_version: "mp-engine 0.1.0",
  trades: [trade],
  final_equity: 100370.2370886,
  total_return_pct: 0.37,
  max_drawdown_pct: 0.4,
  total_costs: 49.7629114,
  cost_breakdown: {
    brokerage: 40,
    stt: 2.5,
    exchange_txn: 1.2,
    stamp_duty: 0.3,
    sebi_fee: 0.01,
    gst: 7.55,
  },
  slippage_cost: 12.5,
  total_friction: 62.2629114,
  equity_curve: [
    [1777261500, 100000],
    [1777283100, 100370.2370886],
  ],
  warnings: ["partial fill carried to next bar"],
  assumptions: ["decisions on close execute at next open"],
  execution: {
    bars: 12,
    first_ts: 1777261500,
    last_ts: 1777283100,
    segment: "options",
    market: "equity_fno",
    slippage_bps: 1,
    close_at_end: false,
    max_participation_pct: 2.5,
    cost_schedule: "nse-fno-2026-04",
    cost_schedules_used: ["nse-fno-2026-04"],
    cost_overrides: { brokerage_per_order: 0, gst: 0.18 },
    fills: 3,
  },
  contract: {
    expiry_ts: 1777370400,
    lots: 2,
    lot_size: 60,
    lot_changes: [{ from_ts: 1777228200, lot_size: 60 }],
    expired_in_position: true,
  },
};

const legacyReport: Report = {
  trades: [],
  final_equity: 100000,
  total_return_pct: -1.5,
  max_drawdown_pct: 2,
  total_costs: 0,
  equity_curve: [[1777261500, 100000]],
};

describe("RunDetail", () => {
  it("renders v2 provenance, costs, contract and fingerprint", () => {
    const html = renderToStaticMarkup(
      <RunDetail
        report={v2Report}
        subtitle="SIMNIFTY · buy & hold · lots 2 × 60 · 12 bars"
        runId="run-4"
        fingerprint="sha256:abc123"
      />,
    );
    expect(html).toContain("Costs &amp; execution");
    expect(html).toContain("Brokerage");
    expect(html).toContain("STT / CTT");
    expect(html).toContain("Slippage cost");
    expect(html).toContain("Total friction");
    expect(html).toContain("backtest-v2");
    expect(html).toContain("mp-engine 0.1.0");
    expect(html).toContain("nse-fno-2026-04");
    expect(html).toContain("used nse-fno-2026-04");
    expect(html).toContain("Equity &amp; F&amp;O (NSE/BSE)");
    expect(html).toContain("2.5% of bar volume");
    expect(html).toContain("Fills");
    expect(html).toContain("3 across 1 trade");
    expect(html).toContain("brokerage/order = 0");
    expect(html).toContain("gst = 0.18");
    // Contract block
    expect(html).toContain("Contract");
    expect(html).toContain("2 lots × 60 = 120 units");
    expect(html).toContain("expired in position");
    expect(html).toContain("Lot revisions");
    expect(html).toContain("→ 60");
    // Warnings, fingerprint, assumptions, exports
    expect(html).toContain("partial fill carried to next bar");
    expect(html).toContain("sha256:abc123");
    expect(html).toContain("decisions on close execute at next open");
    expect(html).toContain("/api/v1/backtests/run-4/export?format=json");
    expect(html).toContain("/api/v1/backtests/run-4/export?format=csv");
    expect(html).toContain("/api/v1/backtests/run-4/export?format=equity");
    // Fills column in the trades table
    expect(html).toContain(">3</td>");
  });

  it("renders a legacy v1 report without v2 sections", () => {
    const html = renderToStaticMarkup(<RunDetail report={legacyReport} />);
    expect(html).toContain("-1.50%");
    expect(html).toContain("No trades were generated");
    expect(html).not.toContain("Costs &amp; execution");
    expect(html).not.toContain("Execution warnings");
    expect(html).not.toContain("Inputs fingerprint");
    expect(html).not.toContain("Download");
  });

  it("shows an empty flat-at-expiry state and unlimited participation", () => {
    const html = renderToStaticMarkup(
      <RunDetail
        report={{
          ...v2Report,
          warnings: [],
          total_friction: undefined,
          slippage_cost: undefined,
          execution: {
            ...v2Report.execution!,
            max_participation_pct: null,
            cost_schedules_used: [],
            cost_overrides: {},
            fills: 0,
          },
          contract: {
            expiry_ts: 1777370400,
            lots: 1,
            lot_size: 75,
            lot_changes: [],
            expired_in_position: false,
          },
        }}
      />,
    );
    expect(html).toContain("unlimited");
    expect(html).toContain("no fills");
    expect(html).toContain("flat at expiry");
    expect(html).toContain("1 lot × 75 = 75 units");
    expect(html).toContain("none");
    expect(html).not.toContain("Execution warnings");
    expect(html).not.toContain("Lot revisions");
    expect(html).not.toContain("Total friction");
  });

  it("shows the resolved commodity market and MCX schedules", () => {
    const html = renderToStaticMarkup(
      <RunDetail
        report={{
          ...v2Report,
          warnings: [],
          execution: {
            ...v2Report.execution!,
            segment: "futures",
            market: "mcx_non_agri",
            cost_schedule: "auto",
            cost_schedules_used: ["mcx-com-2026-04"],
          },
        }}
      />,
    );
    expect(html).toContain("Commodity — MCX non-agri");
    expect(html).toContain("used mcx-com-2026-04");
    expect(html).not.toContain("Equity &amp; F&amp;O (NSE/BSE)");
  });
});
