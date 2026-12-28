import type {
  BacktestConfig,
  CommodityClass,
  MarketExchange,
  Run,
  Segment,
  StrategySpec,
  StrategyType,
} from "../types";
import { fmtDateTime } from "../format";

/** Raw form state captured by the Backtest tab before it is turned into an API body. */
export interface BacktestFormInput {
  symbol: string;
  strategyType: StrategyType;
  fast: number;
  slow: number;
  qty: number;
  initialEquity: number;
  slippageBps: number;
  segment: Segment;
  /** NSE/BSE resolve to the equity+F&O cost market; MCX to commodity costs. */
  exchange: MarketExchange;
  /** MCX commodity class; ignored unless exchange is "MCX". */
  commodityClass: CommodityClass;
  costSchedule: string;
  /** Free-text input: blank/whitespace means "unlimited" (field omitted). */
  participation: string;
  contractMode: boolean;
  expiry: string;
  lots: number;
  lotSize: number;
}

export interface BacktestBody {
  symbol: string;
  strategy: StrategySpec;
  config: BacktestConfig;
}

/**
 * Turns the Backtest form state into a `POST /api/v1/backtests` body.
 * In contract mode the strategy omits `qty` (size comes from lots × lot_size).
 */
export function buildBacktestBody(input: BacktestFormInput): BacktestBody {
  const strategy: StrategySpec =
    input.strategyType === "ema_cross"
      ? input.contractMode
        ? { type: "ema_cross", fast: input.fast, slow: input.slow }
        : { type: "ema_cross", fast: input.fast, slow: input.slow, qty: input.qty }
      : input.contractMode
        ? { type: "buy_and_hold" }
        : { type: "buy_and_hold", qty: input.qty };

  const config: BacktestConfig = {
    initial_equity: input.initialEquity,
    slippage_bps: input.slippageBps,
    segment: input.segment,
    exchange: input.exchange,
    cost_schedule: input.costSchedule,
  };
  if (input.exchange === "MCX") {
    config.commodity_class = input.commodityClass;
  }
  if (input.participation.trim() !== "") {
    config.max_participation_pct = Number(input.participation);
  }
  if (input.contractMode) {
    config.contract = { expiry: input.expiry, lots: input.lots, lot_size: input.lotSize };
  }
  return { symbol: input.symbol, strategy, config };
}

/** One-line summary shown above a run's report (works for v1 and v2 reports). */
export function runSubtitle(run: Run): string {
  const strat =
    run.strategy.type === "ema_cross"
      ? `EMA ${run.strategy.fast}/${run.strategy.slow}`
      : "buy & hold";
  const contract = run.report.contract ?? null;
  const size = contract
    ? `lots ${contract.lots} × ${contract.lot_size}`
    : run.config.contract
      ? `lots ${run.config.contract.lots ?? 1} × ${run.config.contract.lot_size ?? 0}`
      : `qty ${run.strategy.qty ?? 0}`;
  const version = run.report.version ? ` · ${run.report.version}` : "";
  const market = run.report.execution?.market;
  const marketTag =
    market === "mcx_non_agri" ? " · MCX non-agri" : market === "mcx_agri" ? " · MCX agri" : "";
  return `${run.symbol ?? "inline bars"} · ${strat} · ${size} · ${run.bars} bars · ${
    run.config.segment ?? "options"
  }${marketTag}${version} · run ${run.id} · ${fmtDateTime(run.created_at)}`;
}
