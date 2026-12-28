import { describe, expect, it } from "vitest";
import { buildBacktestBody, runSubtitle, type BacktestFormInput } from "./runModel";
import type { Run } from "../types";

function baseInput(overrides: Partial<BacktestFormInput> = {}): BacktestFormInput {
  return {
    symbol: "SIMNIFTY",
    strategyType: "ema_cross",
    fast: 9,
    slow: 21,
    qty: 75,
    initialEquity: 200000,
    slippageBps: 1,
    segment: "futures",
    exchange: "NSE",
    commodityClass: "non_agri",
    costSchedule: "auto",
    participation: "5",
    contractMode: false,
    expiry: "",
    lots: 1,
    lotSize: 75,
    ...overrides,
  };
}

describe("buildBacktestBody", () => {
  it("fixed-quantity mode puts qty on the strategy and omits contract", () => {
    const body = buildBacktestBody(baseInput());
    expect(body).toEqual({
      symbol: "SIMNIFTY",
      strategy: { type: "ema_cross", fast: 9, slow: 21, qty: 75 },
      config: {
        initial_equity: 200000,
        slippage_bps: 1,
        segment: "futures",
        exchange: "NSE",
        cost_schedule: "auto",
        max_participation_pct: 5,
      },
    });
    expect(body.config.contract).toBeUndefined();
    expect(body.config.commodity_class).toBeUndefined();
  });

  it("sends commodity_class only for MCX runs", () => {
    const nonAgri = buildBacktestBody(
      baseInput({ exchange: "MCX", commodityClass: "non_agri", costSchedule: "mcx-com-2026-04" }),
    );
    expect(nonAgri.config.exchange).toBe("MCX");
    expect(nonAgri.config.commodity_class).toBe("non_agri");
    expect(nonAgri.config.cost_schedule).toBe("mcx-com-2026-04");

    const agri = buildBacktestBody(
      baseInput({
        exchange: "MCX",
        commodityClass: "agri",
        contractMode: true,
        expiry: "2026-04-28",
        lots: 1,
        lotSize: 100,
        costSchedule: "mcx-com-agri-2026-04",
      }),
    );
    expect(agri.config.exchange).toBe("MCX");
    expect(agri.config.commodity_class).toBe("agri");
    expect(agri.config.contract).toEqual({ expiry: "2026-04-28", lots: 1, lot_size: 100 });
    expect("qty" in agri.strategy).toBe(false);

    const bse = buildBacktestBody(baseInput({ exchange: "BSE", commodityClass: "agri" }));
    expect(bse.config.exchange).toBe("BSE");
    expect("commodity_class" in bse.config).toBe(false);
  });

  it("contract mode omits strategy.qty and adds config.contract", () => {
    const body = buildBacktestBody(
      baseInput({
        contractMode: true,
        expiry: "2026-04-28",
        lots: 2,
        lotSize: 50,
        costSchedule: "nse-fno-2026-04",
      }),
    );
    expect(body.strategy).toEqual({ type: "ema_cross", fast: 9, slow: 21 });
    expect("qty" in body.strategy).toBe(false);
    expect(body.config.contract).toEqual({ expiry: "2026-04-28", lots: 2, lot_size: 50 });
    expect(body.config.cost_schedule).toBe("nse-fno-2026-04");
  });

  it("buy_and_hold respects contract mode", () => {
    const fixed = buildBacktestBody(baseInput({ strategyType: "buy_and_hold", qty: 10 }));
    expect(fixed.strategy).toEqual({ type: "buy_and_hold", qty: 10 });
    const contract = buildBacktestBody(
      baseInput({ strategyType: "buy_and_hold", contractMode: true, expiry: "2026-04-28" }),
    );
    expect(contract.strategy).toEqual({ type: "buy_and_hold" });
    expect(contract.strategy.fast).toBeUndefined();
  });

  it("blank or whitespace participation omits the cap (unlimited)", () => {
    for (const participation of ["", "   "]) {
      const body = buildBacktestBody(baseInput({ participation }));
      expect("max_participation_pct" in body.config).toBe(false);
    }
    const body = buildBacktestBody(baseInput({ participation: " 0.5 " }));
    expect(body.config.max_participation_pct).toBe(0.5);
  });

  it("keeps segment and slippage as provided", () => {
    const body = buildBacktestBody(
      baseInput({ segment: "options", slippageBps: 2.5, initialEquity: 500000 }),
    );
    expect(body.config.segment).toBe("options");
    expect(body.config.slippage_bps).toBe(2.5);
    expect(body.config.initial_equity).toBe(500000);
  });
});

function run(overrides: Partial<Run> = {}): Run {
  return {
    id: "r-1",
    created_at: "2026-04-28T10:00:00Z",
    symbol: "SIMNIFTY",
    bars: 120,
    strategy: { type: "ema_cross", fast: 5, slow: 13, qty: 75 },
    config: { segment: "futures" },
    report: {
      trades: [],
      final_equity: 200000,
      total_return_pct: 0,
      max_drawdown_pct: 0,
      total_costs: 0,
      equity_curve: [],
    },
    ...overrides,
  };
}

describe("runSubtitle", () => {
  it("summarises a fixed-quantity v1 run", () => {
    const s = runSubtitle(run());
    expect(s).toContain("SIMNIFTY");
    expect(s).toContain("EMA 5/13");
    expect(s).toContain("qty 75");
    expect(s).toContain("120 bars");
    expect(s).toContain("futures");
    expect(s).toContain("run r-1");
  });

  it("prefers report.contract size and includes the report version", () => {
    const r = run({
      strategy: { type: "buy_and_hold" },
      config: { segment: "options" },
      report: {
        version: "backtest-v2",
        trades: [],
        final_equity: 100000,
        total_return_pct: 0,
        max_drawdown_pct: 0,
        total_costs: 0,
        equity_curve: [],
        contract: {
          expiry_ts: 1777370400,
          lots: 2,
          lot_size: 50,
          lot_changes: [],
          expired_in_position: false,
        },
      },
    });
    const s = runSubtitle(r);
    expect(s).toContain("buy & hold");
    expect(s).toContain("lots 2 × 50");
    expect(s).toContain("backtest-v2");
    expect(s).toContain("options");
  });

  it("falls back to config.contract before report.contract exists", () => {
    const r = run({
      config: { segment: "futures", contract: { expiry: "2026-04-28", lots: 3, lot_size: 25 } },
      strategy: { type: "buy_and_hold" },
    });
    expect(runSubtitle(r)).toContain("lots 3 × 25");
  });

  it("labels inline-bar runs when no symbol is stored", () => {
    expect(runSubtitle(run({ symbol: undefined }))).toContain("inline bars");
  });

  it("tags commodity markets in the subtitle", () => {
    const base = run().report;
    const nonAgri = run({
      config: { segment: "futures", exchange: "MCX" },
      report: {
        ...base,
        execution: {
          bars: 120,
          first_ts: 0,
          last_ts: 0,
          segment: "futures",
          market: "mcx_non_agri",
          slippage_bps: 1,
          close_at_end: false,
          max_participation_pct: null,
          cost_schedule: "auto",
          cost_schedules_used: ["mcx-com-2026-04"],
          cost_overrides: {},
          fills: 0,
        },
      },
    });
    expect(runSubtitle(nonAgri)).toContain("MCX non-agri");

    const agri = run({
      config: { segment: "futures", exchange: "MCX", commodity_class: "agri" },
      report: {
        ...base,
        execution: {
          ...nonAgri.report.execution!,
          market: "mcx_agri",
          cost_schedules_used: ["mcx-com-agri-2026-04"],
        },
      },
    });
    expect(runSubtitle(agri)).toContain("MCX agri");
    expect(runSubtitle(run())).not.toContain("MCX");
  });
});
