import type {
  BacktestConfig,
  ImportResult,
  JournalDraft,
  JournalEntry,
  JournalEntryResponse,
  Meta,
  PayoffResponse,
  PayoffSpec,
  QualityReport,
  QualitySummary,
  RegimeConfig,
  RegimeResponse,
  Report,
  Run,
  RunSummary,
  StrategySpec,
  SymbolInfo,
  WalkForwardResponse,
  WalkForwardSpec,
} from "./types";

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  let res: Response;
  try {
    res = await fetch(path, init);
  } catch {
    throw new Error("API unreachable — is the Go API running?");
  }
  const text = await res.text();
  let data: unknown;
  try {
    data = text ? JSON.parse(text) : undefined;
  } catch {
    data = undefined;
  }
  if (!res.ok) {
    const msg =
      data && typeof data === "object" && "error" in data
        ? String((data as { error: unknown }).error)
        : `HTTP ${res.status}`;
    throw new Error(msg);
  }
  return data as T;
}

export interface BacktestBody {
  symbol: string;
  strategy: StrategySpec;
  config: BacktestConfig;
}

export const api = {
  meta: () => request<Meta>("/api/v1/meta"),

  listSymbols: () =>
    request<{ symbols: SymbolInfo[] }>("/api/v1/bars").then((r) => r.symbols ?? []),

  importBars: (symbol: string, csv: string) =>
    request<ImportResult>(`/api/v1/bars/import?symbol=${encodeURIComponent(symbol)}`, {
      method: "POST",
      headers: { "Content-Type": "text/csv" },
      body: csv,
    }),

  backtest: (body: BacktestBody) =>
    request<{ run_id: string; report: Report }>("/api/v1/backtests", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    }),

  listRuns: () =>
    request<{ runs: RunSummary[] }>("/api/v1/backtests").then((r) => r.runs ?? []),

  getRun: (id: string) => request<Run>(`/api/v1/backtests/${encodeURIComponent(id)}`),

  regime: (symbol: string, config?: RegimeConfig) =>
    request<RegimeResponse>("/api/v1/regime", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ symbol, config }),
    }),

  walkForward: (symbol: string, walkforward: WalkForwardSpec, config: BacktestConfig) =>
    request<WalkForwardResponse>("/api/v1/walkforward", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ symbol, walkforward, config }),
    }),

  payoff: (spec: PayoffSpec) =>
    request<PayoffResponse>("/api/v1/payoff", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(spec),
    }),

  journalList: () =>
    request<{ entries: JournalEntry[] }>("/api/v1/journal").then((r) => r.entries ?? []),

  journalCreate: (draft: JournalDraft) =>
    request<JournalEntryResponse>("/api/v1/journal", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(draft),
    }).then((r) => r.entry),

  journalUpdate: (id: string, draft: JournalDraft) =>
    request<JournalEntryResponse>(`/api/v1/journal/${encodeURIComponent(id)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(draft),
    }).then((r) => r.entry),

  journalDelete: (id: string) =>
    request<{ deleted: string }>(`/api/v1/journal/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),

  qualityList: () =>
    request<{ symbols: QualitySummary[]; evaluated_at: string }>("/api/v1/quality/bars"),

  qualityGet: (symbol: string) =>
    request<QualityReport>(`/api/v1/quality/bars/${encodeURIComponent(symbol)}`),
};

export function errorMessage(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

export type RunExportFormat = "json" | "csv" | "equity";

/** Direct download URL for a persisted run (served with Content-Disposition: attachment). */
export function runExportUrl(id: string, format: RunExportFormat): string {
  return `/api/v1/backtests/${encodeURIComponent(id)}/export?format=${format}`;
}
