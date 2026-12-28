export interface Bar {
  ts: number;
  open: number;
  high: number;
  low: number;
  close: number;
  volume: number;
}

export interface SymbolInfo {
  symbol: string;
  count: number;
  first_ts: number;
  last_ts: number;
}

export interface ImportResult {
  symbol: string;
  rows: number;
  total: number;
  first_ts: number;
  last_ts: number;
}

export type StrategyType = "ema_cross" | "buy_and_hold";

export interface StrategySpec {
  type: StrategyType;
  fast?: number;
  slow?: number;
  qty: number;
}

export type Segment = "options" | "futures";

export interface BacktestConfig {
  initial_equity?: number;
  slippage_bps?: number;
  segment?: Segment;
  close_at_end?: boolean;
}

export interface Trade {
  entry_ts: number;
  entry_price: number;
  exit_ts: number;
  exit_price: number;
  qty: number;
  gross_pnl: number;
  costs: number;
  net_pnl: number;
}

export interface Report {
  trades: Trade[];
  final_equity: number;
  total_return_pct: number;
  max_drawdown_pct: number;
  total_costs: number;
  equity_curve: [number, number][];
}

export interface Run {
  id: string;
  created_at: string;
  symbol?: string;
  bars: number;
  strategy: StrategySpec;
  config: BacktestConfig;
  report: Report;
}

export interface RunSummary {
  id: string;
  created_at: string;
  symbol?: string;
  strategy: string;
  bars: number;
  trades: number;
  final_equity: number;
  total_return_pct: number;
  max_drawdown_pct: number;
  total_costs: number;
}

export interface Meta {
  name: string;
  version: string;
  env: string;
  execution: string;
  backtest_enabled: boolean;
}
