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
  qty?: number;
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
  regime_enabled?: boolean;
  walkforward_enabled?: boolean;
}

// ---- Regime engine (Adaptive Regime Engine Phase 1) ----

export type RegimeDimensionName = "trend" | "volatility" | "participation" | "event";

export interface RegimeDimension {
  name: RegimeDimensionName;
  state: string;
  confidence: number;
  evidence?: string[];
}

export interface RegimeSnapshot {
  version: string;
  as_of_ts: number;
  bar_index: number;
  dimensions: RegimeDimension[];
}

export interface RegimeTimelinePoint {
  ts: number;
  trend: string;
  volatility: string;
  participation: string;
  event: string;
}

export interface RegimeReport {
  version: string;
  as_of_ts: number;
  bars: number;
  snapshot: RegimeSnapshot;
  timeline: RegimeTimelinePoint[];
}

export interface PlaybookBounds {
  max_qty: number;
  size_multiplier: number;
  stop_multiple: number;
  entry_cutoff_ist: string;
  max_holding_minutes: number;
}

export interface Playbook {
  id: string;
  version: string;
  name: string;
  mode: "paper-proposal" | "alert-only";
  priority: number;
  strategy: string;
  summary: string;
  controls: string[];
  bounds: PlaybookBounds;
  fallback: boolean;
}

export interface PlaybookSelection {
  registry_version: string;
  playbook: Playbook;
  mode: "paper-proposal" | "alert-only";
  fallback: boolean;
  matched_confidence: number;
  rationale: string;
}

export interface RegimeConfig {
  min_dwell_bars?: number;
  confidence_threshold?: number;
  exchange?: "nse" | "bse";
}

export interface RegimeResponse {
  symbol: string;
  report: RegimeReport;
  playbook: PlaybookSelection;
}

// ---- Walk-forward validation (slow-loop foundation) ----

export interface WalkForwardSpec {
  train_bars: number;
  test_bars: number;
  fast_grid?: number[];
  slow_grid?: number[];
}

export interface SliceMetrics {
  trades: number;
  final_equity: number;
  total_return_pct: number;
  max_drawdown_pct: number;
  total_costs: number;
  win_rate: number | null;
  profit_factor: number | null;
}

export interface WalkForwardWindow {
  index: number;
  train_start_ts: number;
  train_end_ts: number;
  test_start_ts: number;
  test_end_ts: number;
  train_bars: number;
  test_bars: number;
  fast: number;
  slow: number;
  train: SliceMetrics;
  test: SliceMetrics;
}

export interface WalkForwardReport {
  version: string;
  windows: WalkForwardWindow[];
  oos: SliceMetrics;
  oos_equity_curve: [number, number][];
  benchmark: SliceMetrics;
  oos_bars: number;
  total_bars: number;
  candidates_per_window: number;
}

export interface WalkForwardResponse {
  symbol: string;
  report: WalkForwardReport;
}
