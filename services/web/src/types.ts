export interface Bar {
  ts: number;
  open: number;
  high: number;
  low: number;
  close: number;
  volume: number;
}

export interface DatasetMeta {
  symbol: string;
  source: string;
  dataset?: string;
  licence: string;
  entitlement: string;
  as_of?: string;
  imported_at?: string;
  fingerprint?: string;
  bars: number;
  first_ts: number;
  last_ts: number;
}

export interface ImportMeta {
  source?: string;
  dataset?: string;
  licence?: string;
  entitlement?: string;
  as_of?: string;
}

export interface SymbolInfo {
  symbol: string;
  count: number;
  first_ts: number;
  last_ts: number;
  meta?: DatasetMeta;
}

export interface ImportResult {
  symbol: string;
  rows: number;
  inserted: number;
  updated: number;
  total: number;
  first_ts: number;
  last_ts: number;
  meta?: DatasetMeta;
}

export type StrategyType = "ema_cross" | "buy_and_hold";

export interface StrategySpec {
  type: StrategyType;
  fast?: number;
  slow?: number;
  /** Omitted (or 0) in contract mode, where size comes from lots × lot_size. */
  qty?: number;
}

export type Segment = "options" | "futures";

/** Exchange selected for a run: NSE/BSE resolve to the equity+F&O cost market, MCX to commodities. */
export type MarketExchange = "NSE" | "BSE" | "MCX";
/** MCX commodity class: non-agri (bullion, energy, base metals) or agri. */
export type CommodityClass = "non_agri" | "agri";

/** Per-run overrides layered over the effective-dated NSE or MCX cost schedule. */
export interface CostOverrides {
  brokerage_per_order?: number;
  stt_options_sell?: number;
  stt_futures_sell?: number;
  exchange_txn_options?: number;
  exchange_txn_futures?: number;
  stamp_duty_options_buy?: number;
  stamp_duty_futures_buy?: number;
  sebi_fee?: number;
  gst?: number;
}

export interface LotChangeSpec {
  /** Inclusive effective date (YYYY-MM-DD, resolved to IST midnight by the API). */
  from?: string;
  from_ts?: number;
  lot_size: number;
}

/** Contract lifecycle spec. Provide expiry (date) or expiry_ts (epoch seconds). */
export interface ContractSpec {
  expiry?: string;
  expiry_ts?: number;
  lots?: number;
  lot_size?: number;
  lot_changes?: LotChangeSpec[];
}

export interface BacktestConfig {
  initial_equity?: number;
  slippage_bps?: number;
  segment?: Segment;
  /** Exchange for the cost market (default NSE). */
  exchange?: MarketExchange;
  /** MCX commodity class; only valid with exchange "MCX" (default non_agri). */
  commodity_class?: CommodityClass;
  close_at_end?: boolean;
  qty?: number;
  /** "auto" (match game plan date to schedule) or a pinned schedule id. */
  cost_schedule?: string;
  cost_overrides?: CostOverrides;
  /** Cap each fill at this % of the bar's volume; omitted = unlimited. */
  max_participation_pct?: number;
  contract?: ContractSpec;
}

export interface Trade {
  entry_ts: number;
  entry_price: number;
  exit_ts: number;
  exit_price: number;
  qty: number;
  gross_pnl: number;
  costs: number;
  entry_cost: number;
  exit_cost: number;
  /** Executed fills (entry + exit) that built and closed this trade. */
  fills: number;
  net_pnl: number;
}

/** Statutory + brokerage charges summed over every executed fill. */
export interface CostBreakdown {
  brokerage: number;
  stt: number;
  exchange_txn: number;
  stamp_duty: number;
  sebi_fee: number;
  gst: number;
}

/** Resolved execution settings recorded with the report. */
export interface ExecutionSummary {
  bars: number;
  first_ts: number;
  last_ts: number;
  segment: Segment;
  /** Resolved cost market: equity_fno | mcx_non_agri | mcx_agri. */
  market?: string;
  slippage_bps: number;
  close_at_end: boolean;
  max_participation_pct: number | null;
  /** "auto" or the pinned schedule id. */
  cost_schedule: string;
  /** Schedule ids actually used by at least one fill, ordered by effective date. */
  cost_schedules_used: string[];
  cost_overrides: CostOverrides;
  /** Total executed fills across all orders (one per partial fill). */
  fills: number;
}

export interface LotChangeReport {
  from_ts: number;
  lot_size: number;
}

export interface ContractReport {
  expiry_ts: number;
  lots: number;
  lot_size: number;
  lot_changes: LotChangeReport[];
  /** True when an open position was settled at the expiry session close. */
  expired_in_position: boolean;
}

export interface Report {
  version?: string;
  engine_version?: string;
  trades: Trade[];
  final_equity: number;
  total_return_pct: number;
  max_drawdown_pct: number;
  /** Statutory + brokerage charges summed over every executed fill. */
  total_costs: number;
  cost_breakdown?: CostBreakdown;
  /** Adverse price impact of slippage on every fill, in currency. */
  slippage_cost?: number;
  /** total_costs + slippage_cost. */
  total_friction?: number;
  equity_curve: [number, number][];
  warnings?: string[];
  assumptions?: string[];
  execution?: ExecutionSummary;
  contract?: ContractReport | null;
}

export interface Run {
  id: string;
  created_at: string;
  symbol?: string;
  bars: number;
  strategy: StrategySpec;
  config: BacktestConfig;
  inputs_fingerprint?: string;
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
  auth_enabled?: boolean;
  actor?: string;
  scope?: string;
  regime_enabled?: boolean;
  walkforward_enabled?: boolean;
  payoff_enabled?: boolean;
  indicators_enabled?: boolean;
  accounts_enabled?: boolean;
  assistant_enabled?: boolean;
  llm_configured?: boolean;
  stt_enabled?: boolean;
  llm_model?: string;
  prompt_version?: string;
  account_actor?: string;
  tenant_id?: string;
  tenant_name?: string;
  tenant_role?: string;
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

// ---- Options payoff & scenario analyser (payoff-v1) ----

export type PayoffLegAction = "buy" | "sell";
export type PayoffOptionType = "call" | "put";

export interface PayoffLeg {
  action: PayoffLegAction;
  type: PayoffOptionType;
  strike: number;
  premium: number;
  qty: number;
  iv?: number;
}

export interface PayoffSpec {
  spot: number;
  legs: PayoffLeg[];
  price_range_pct?: number;
  price_steps?: number;
  days_to_expiry?: number;
  days_passed?: number;
  iv_shift_pct?: number;
  rate?: number;
  dividend_yield?: number;
}

export interface PayoffPoint {
  spot: number;
  payoff: number;
  pnl: number;
}

export interface LegGreeks {
  action: PayoffLegAction;
  type: PayoffOptionType;
  strike: number;
  qty: number;
  iv: number;
  price: number;
  delta: number;
  gamma: number;
  vega: number;
  theta: number;
  rho: number;
}

export interface AggregateGreeks {
  delta: number;
  gamma: number;
  vega: number;
  theta: number;
  rho: number;
}

export interface GreeksBlock {
  net: AggregateGreeks;
  legs: LegGreeks[];
}

export interface ScenarioMatrix {
  days_passed: number;
  time_to_expiry_years: number;
  spots: number[];
  iv_shifts_pct: number[];
  /** pnl[spotIdx][shiftIdx] */
  pnl: number[][];
  value: number[][];
}

export interface PayoffReport {
  version: string;
  spot: number;
  net_premium: number;
  expiry: PayoffPoint[];
  max_profit: number | null;
  max_loss: number | null;
  unbounded_profit: boolean;
  unbounded_loss: boolean;
  breakevens: number[];
  assumptions: string[];
  greeks: GreeksBlock | null;
  scenarios: ScenarioMatrix | null;
}

export interface PayoffResponse {
  report: PayoffReport;
}

// ---- Technical indicators (indicators-v1) ----

export type IndicatorType =
  | "sma"
  | "ema"
  | "rsi"
  | "atr"
  | "bollinger"
  | "macd"
  | "vwap";

export interface IndicatorSpec {
  type: IndicatorType;
  period?: number;
  stddev?: number;
  fast?: number;
  slow?: number;
  signal?: number;
}

export interface IndicatorLine {
  name: string;
  /** Aligned 1:1 with the request bars; null where the indicator is undefined. */
  values: (number | null)[];
  latest: number | null;
}

export interface IndicatorSeries {
  type: IndicatorType;
  params: Record<string, number>;
  lines: IndicatorLine[];
}

export interface IndicatorsReport {
  version: string;
  bars: number;
  series: IndicatorSeries[];
}

export interface IndicatorsResponse {
  symbol: string;
  report: IndicatorsReport;
}

export type JournalSide = "long" | "short";
export type JournalStatus = "planned" | "open" | "closed";

export interface JournalEntry {
  id: string;
  created_at: string;
  updated_at: string;
  symbol: string;
  side: JournalSide;
  segment?: string;
  strategy?: string;
  status: JournalStatus;
  thesis: string;
  risk_plan?: string;
  review?: string;
  entry_price?: number;
  stop_loss?: number;
  target?: number;
  qty?: number;
  planned_risk?: number;
  exit_price?: number;
  exit_reason?: string;
  realized_pnl?: number;
  r_multiple?: number;
  confidence?: number;
  tags?: string[];
}

/** Create/update payload. Server derives planned_risk, realized_pnl and r_multiple. */
export interface JournalDraft {
  symbol: string;
  side: JournalSide;
  segment?: string;
  strategy?: string;
  status: JournalStatus;
  thesis: string;
  risk_plan?: string;
  review?: string;
  entry_price?: number;
  stop_loss?: number;
  target?: number;
  qty?: number;
  planned_risk?: number;
  exit_price?: number;
  exit_reason?: string;
  confidence?: number;
  tags?: string[];
}

export interface JournalEntryResponse {
  entry: JournalEntry;
}

// ---- Bar data quality ----

export type QualityStatus = "ok" | "warn" | "error";
export type QualityCheckStatus = "pass" | "info" | "warn";

export interface QualityCheck {
  id: string;
  status: QualityCheckStatus;
  summary: string;
}

export interface QualityGap {
  after_ts: number;
  before_ts: number;
  after_time_ist: string;
  before_time_ist: string;
  missing_slots: number;
}

export interface QualityMissingSession {
  date: string;
}

export interface QualityOutlier {
  ts: number;
  time_ist: string;
  prev_close: number;
  close: number;
  return_pct: number;
}

export interface QualitySummary {
  symbol: string;
  evaluated_at: string;
  bars: number;
  first_ts: number;
  last_ts: number;
  interval_seconds: number;
  intraday_gaps: number;
  missing_slots: number;
  missing_sessions_count: number;
  flat_bars: number;
  outliers: number;
  stale: boolean;
  stale_hours: number;
  status: QualityStatus;
  warnings: number;
  error?: string;
}

export interface QualityReport {
  symbol: string;
  evaluated_at: string;
  bars: number;
  first_ts: number;
  last_ts: number;
  first_time_ist: string;
  last_time_ist: string;
  interval_seconds: number;
  intraday_gaps: QualityGap[];
  missing_slots: number;
  missing_sessions: QualityMissingSession[];
  missing_sessions_count: number;
  zero_volume_bars: number;
  flat_bars: number;
  outliers: QualityOutlier[];
  stale: boolean;
  stale_hours: number;
  status: QualityStatus;
  checks: QualityCheck[];
  assumptions: string[];
}

// ---- Instrument master & session calendar ----

export type InstrumentType = "index" | "equity" | "future" | "option" | "commodity";
export type InstrumentExchange = "NSE" | "BSE" | "MCX";
export type InstrumentStatus = "active" | "inactive";

export interface Instrument {
  symbol: string;
  name: string;
  exchange: InstrumentExchange;
  segment: string;
  type: InstrumentType;
  underlying?: string;
  isin?: string;
  lot_size?: number;
  tick_size?: number;
  expiry?: string;
  strike?: number;
  option_type?: "CE" | "PE";
  currency: string;
  status: InstrumentStatus;
  aliases?: string[];
  source: string;
  builtin: boolean;
  created_at?: string;
  updated_at?: string;
}

/** Editable payload for POST /api/v1/instruments (server derives segment/source). */
export interface InstrumentInput {
  symbol: string;
  name: string;
  exchange: InstrumentExchange;
  type: InstrumentType;
  underlying?: string;
  isin?: string;
  lot_size?: number;
  tick_size?: number;
  expiry?: string;
  strike?: number;
  option_type?: "CE" | "PE";
  currency?: string;
  status?: InstrumentStatus;
  aliases?: string[];
}

export interface InstrumentListResponse {
  instruments: Instrument[];
  count: number;
  seed_version: string;
}

export interface CalendarDay {
  exchange: string;
  /** Present for MCX responses: mcx_non_agri or mcx_agri. */
  category?: string;
  date: string;
  weekday: string;
  is_session: boolean;
  reason: "session" | "weekend" | "holiday";
  pre_open_ist?: string;
  open_ist?: string;
  close_ist?: string;
  prev_session?: string;
  next_session?: string;
  note?: string;
}

export interface CalendarSession {
  date: string;
  weekday: string;
  pre_open_ist: string;
  open_ist: string;
  close_ist: string;
}

export interface CalendarSessionsResponse {
  exchange: string;
  /** Present for MCX responses: mcx_non_agri or mcx_agri. */
  category?: string;
  from: string;
  to: string;
  count: number;
  sessions: CalendarSession[];
  holidays: string[];
  note?: string;
}

// ---- Licensed dataset ingestion ----

export type IngestFormat = "nse-udiff-eod" | "column-map" | "bar-csv";

export interface IngestManifestFile {
  path: string;
  symbol?: string;
}

export interface IngestManifest {
  manifest_version: number;
  source: string;
  dataset?: string;
  licence: string;
  entitlement: string;
  as_of: string;
  exchange: string;
  commodity_class?: string;
  format: string;
  columns?: Record<string, string>;
  filters?: { column: string; values: string[] }[];
  remap?: Record<string, string>;
  files: IngestManifestFile[];
}

export interface IngestSymbolReport {
  symbol: string;
  /** Accepted delivery rows for this symbol. */
  rows: number;
  inserted: number;
  updated: number;
  unchanged: number;
  /** Bars stored for the symbol after the merge. */
  total: number;
  first_ts: number;
  last_ts: number;
  meta?: DatasetMeta;
}

export interface IngestReport {
  dry_run: boolean;
  receipt_id?: string;
  source: string;
  dataset?: string;
  licence: string;
  entitlement: string;
  as_of: string;
  exchange: string;
  commodity_class?: string;
  format: string;
  /** EOD formats only: session close timestamp used to stamp bars. */
  session_close_ist?: string;
  files: number;
  rows_read: number;
  rows_accepted: number;
  rows_filtered: number;
  /** EOD rows without trade prices (blank or all zero). */
  rows_skipped: number;
  rows_duplicate: number;
  inserted: number;
  updated: number;
  unchanged: number;
  symbols: IngestSymbolReport[];
  warnings: string[];
}

export interface IngestReceiptSummary {
  receipt_id: string;
  ingested_at: string;
  actor?: string;
  source: string;
  dataset?: string;
  licence: string;
  entitlement: string;
  as_of: string;
  exchange: string;
  commodity_class?: string;
  format: string;
  files: number;
  symbols: number;
  rows_accepted: number;
  inserted: number;
  updated: number;
  unchanged: number;
}

export interface IngestReceipt {
  receipt_id: string;
  ingested_at: string;
  actor: string;
  manifest: IngestManifest;
  report: IngestReport;
}

// ---- Broker tradebook import and fill reconciliation ----

export interface Fill {
  ts: number;
  symbol: string;
  side: "buy" | "sell";
  qty: number;
  price: number;
  order_id?: string;
  trade_id?: string;
  exchange?: string;
  /** Actual broker charges for this fill when the tradebook carried charge columns. */
  charges?: ChargeBreakdown;
}

/** Actual charges parsed from a tradebook row; Total is authoritative when present. */
export interface ChargeBreakdown extends CostBreakdown {
  total: number;
}

export interface TradebookImportSummary {
  import_id: string;
  imported_at: string;
  actor?: string;
  source?: string;
  file_name?: string;
  rows: number;
  /** Data rows that added a fill (after duplicate trade-id rows are dropped). */
  accepted: number;
  duplicates: number;
  first_ts: number;
  last_ts: number;
  symbols: string[];
  /** True when at least one parsed fill carried charge columns. */
  charges_included: boolean;
  /** Sum of parsed fill charges across the import. */
  total_charges: number;
}

export interface TradebookImport extends TradebookImportSummary {
  fills: Fill[];
}

export interface RoundTrip {
  symbol: string;
  side: "long" | "short";
  entry_ts: number;
  exit_ts: number;
  qty: number;
  entry_price: number;
  exit_price: number;
  gross_pnl: number;
  /** Fill charges allocated to this round trip (pro-rata by quantity when a fill is split). */
  charges: number;
  /** gross_pnl minus charges; equals gross_pnl when no charges were imported. */
  net_pnl: number;
  entry_fills: number;
  exit_fills: number;
}

export interface ReconcilePair {
  index: number;
  expected: Trade;
  actual: RoundTrip;
  /** actual minus expected */
  entry_diff: number;
  exit_diff: number;
  entry_diff_bps: number;
  exit_diff_bps: number;
  qty_diff: number;
  gross_diff: number;
  /** Actual round-trip allocated charges and net P&L (zero/gross when charges are unavailable). */
  actual_charges: number;
  actual_net_pnl: number;
  /** actual charges minus expected costs, and actual net P&L minus expected net P&L. */
  costs_diff: number;
  net_diff: number;
  /** seconds, actual minus expected */
  entry_ts_diff: number;
  exit_ts_diff: number;
}

export interface ReconcileReport {
  version: string;
  run_id: string;
  import_id: string;
  symbol: string;
  actual_fills: number;
  other_symbol_fills: number;
  other_symbols?: string[];
  expected_trades: number;
  actual_trades: number;
  matched: number;
  unmatched_expected: number;
  unmatched_actual: number;
  open_qty: number;
  pairs: ReconcilePair[];
  unmatched_expected_trades: Trade[];
  unmatched_actual_trips: RoundTrip[];
  total_expected_gross: number;
  total_actual_gross: number;
  total_gross_diff: number;
  matched_expected_gross: number;
  matched_actual_gross: number;
  matched_gross_diff: number;
  avg_entry_diff_bps: number;
  avg_exit_diff_bps: number;
  /** False when no fill of the reconciled symbol carried charges; net/cost figures are then unavailable, not zero-cost. */
  charges_included: boolean;
  fills_with_charges: number;
  actual_fill_charges: number;
  actual_charge_breakdown?: ChargeBreakdown;
  total_expected_costs: number;
  total_charges_diff: number;
  run_cost_breakdown?: CostBreakdown;
  total_expected_net: number;
  total_actual_charges: number;
  total_actual_net: number;
  total_net_diff: number;
  matched_expected_costs: number;
  matched_expected_net: number;
  matched_actual_charges: number;
  matched_actual_net: number;
  matched_costs_diff: number;
  matched_net_diff: number;
  warnings: string[];
  assumptions: string[];
}

// ---- Regime attribution and review ----

export interface AttributionStates {
  trend: string;
  volatility: string;
  participation: string;
  event: string;
}

export interface AttributionInterval {
  low: number;
  high: number;
  confidence: number;
  /** "wilson" for win rates, "normal" for mean net P&L. */
  method: string;
}

export interface AttributionBucket {
  state: string;
  trades: number;
  wins: number;
  losses: number;
  breakeven: number;
  win_rate: number;
  win_rate_ci?: AttributionInterval;
  gross_pnl: number;
  net_pnl: number;
  costs: number;
  avg_net_pnl: number;
  net_pnl_ci?: AttributionInterval;
  /** Bucket trades / attributed trades. */
  share: number;
  /** "insufficient" (<10 trades), "small" (10-29) or "adequate" (>=30). */
  sample_tier: string;
}

export interface AttributionDimension {
  name: string;
  buckets: AttributionBucket[];
}

export interface TradeAttribution {
  index: number;
  entry_ts: number;
  exit_ts: number;
  qty: number;
  gross_pnl: number;
  costs: number;
  net_pnl: number;
  win: boolean;
  attributed: boolean;
  /** Timeline point used (0 when unattributed). */
  regime_ts: number;
  trend: string;
  volatility: string;
  participation: string;
  event: string;
}

export interface AttributionThresholds {
  insufficient_below: number;
  small_below: number;
  confidence_level: number;
}

export interface AttributionReport {
  version: string;
  run_id: string;
  run_created_at?: string;
  symbol: string;
  strategy: string;
  inputs_fingerprint?: string;
  trades: number;
  attributed: number;
  wins: number;
  losses: number;
  breakeven: number;
  win_rate: number;
  win_rate_ci?: AttributionInterval;
  gross_pnl: number;
  net_pnl: number;
  costs: number;
  avg_net_pnl: number;
  net_pnl_ci?: AttributionInterval;
  bars: number;
  bars_first_ts: number;
  bars_last_ts: number;
  dataset?: DatasetMeta;
  regime_version: string;
  regime_as_of_ts: number;
  current_states: AttributionStates;
  dimensions: AttributionDimension[];
  trade_attribution: TradeAttribution[];
  thresholds: AttributionThresholds;
  warnings: string[];
  assumptions: string[];
  limitations: string[];
}

// ---- Evidence-linked execution reviews ----

/** Create payload: links a saved run with a stored tradebook import. */
export interface ReviewInput {
  run_id: string;
  import_id: string;
  title?: string;
  hypothesis?: string;
  lesson?: string;
  tags?: string[];
}

/** Editable notes of an existing review; frozen evidence is immutable. */
export interface ReviewNotesUpdate {
  title?: string;
  hypothesis?: string;
  lesson?: string;
  tags?: string[];
}

export interface ReviewRunMeta {
  created_at: string;
  strategy: string;
  inputs_fingerprint?: string;
}

export interface ReviewImportMeta {
  imported_at: string;
  source?: string;
  file_name?: string;
  rows: number;
  accepted: number;
  duplicates: number;
  charges_included: boolean;
  total_charges: number;
}

/** Frozen server-computed reconciliation snapshot taken when the review was created. */
export interface ReviewEvidence {
  symbol: string;
  run: ReviewRunMeta;
  import: ReviewImportMeta;
  reconcile: ReconcileReport;
  /** SHA-256 hex of the canonical reconciliation report; verified on every read. */
  reconcile_digest: string;
}

export interface Review {
  id: string;
  created_at: string;
  updated_at: string;
  revision: number;
  actor?: string;
  run_id: string;
  import_id: string;
  symbol: string;
  title: string;
  hypothesis?: string;
  lesson?: string;
  tags?: string[];
  evidence: ReviewEvidence;
}

/** List-view projection of a review (no evidence snapshot). */
export interface ReviewSummary {
  id: string;
  created_at: string;
  updated_at: string;
  revision: number;
  actor?: string;
  run_id: string;
  import_id: string;
  symbol: string;
  title: string;
  tags?: string[];
  reconcile_version: string;
  matched: number;
  unmatched_expected: number;
  unmatched_actual: number;
  total_gross_diff: number;
  charges_included: boolean;
  total_net_diff: number;
  has_lesson: boolean;
}

// ---- Watchlists ----

export interface Watchlist {
  id: string;
  created_at: string;
  updated_at: string;
  revision: number;
  actor?: string;
  name: string;
  description?: string;
  symbols: string[];
}

export interface WatchlistInput {
  name?: string;
  description?: string;
  symbols?: string[];
}

export interface WatchlistListResponse {
  watchlists: Watchlist[];
  count: number;
}

// ---- Multi-tenant accounts ----

export type TenantRole = "owner" | "admin" | "member" | "viewer";

export interface AccountUser {
  id: string;
  email: string;
  name: string;
  created_at: string;
}

export interface AccountTenant {
  id: string;
  name: string;
  created_at: string;
}

export interface AccountMembership {
  tenant_id: string;
  tenant_name: string;
  role: string;
  joined_at: string;
}

export interface AccountPayload {
  user: AccountUser;
  tenant: AccountTenant;
  role: string;
  memberships: AccountMembership[];
}

export interface AccountMember {
  user_id: string;
  email: string;
  name: string;
  role: string;
  joined_at: string;
}

export interface MemberListResponse {
  members: AccountMember[];
  count: number;
  tenant_id: string;
}

// ---- Assistant (chat + speech-to-text) ----

export interface AssistantConversation {
  id: string;
  title: string;
  created_at: string;
  updated_at: string;
  message_count: number;
}

export interface AssistantFeedback {
  id: string;
  message_id: string;
  conversation_id: string;
  rating: "up" | "down";
  reason: string;
  created_at: string;
  updated_at: string;
}

export interface AssistantMessage {
  id: string;
  conversation_id: string;
  role: string;
  content: string;
  model?: string;
  source?: string;
  prompt_version?: string;
  latency_ms?: number;
  feedback?: AssistantFeedback;
  created_at: string;
}

export interface AssistantMemory {
  id: string;
  content: string;
  created_at: string;
  updated_at: string;
}

export interface ConversationDetail extends AssistantConversation {
  messages: AssistantMessage[];
}

export interface SendResult {
  conversation: AssistantConversation;
  user_message: AssistantMessage;
  assistant_message: AssistantMessage;
  source: string;
}

export interface Transcript {
  text: string;
  language?: string;
  language_probability?: number;
  duration?: number;
  model?: string;
}
