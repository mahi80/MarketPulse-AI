import type {
  AccountMember,
  AccountPayload,
  AssistantConversation,
  AssistantFeedback,
  AssistantMemory,
  AttributionReport,
  BacktestConfig,
  CalendarDay,
  CalendarSessionsResponse,
  ImportMeta,
  ImportResult,
  IngestReceipt,
  IngestReceiptSummary,
  ConversationDetail,
  IngestReport,
  IndicatorSpec,
  IndicatorsResponse,
  Instrument,
  InstrumentInput,
  InstrumentListResponse,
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
  ReconcileReport,
  Report,
  Review,
  ReviewInput,
  ReviewNotesUpdate,
  ReviewSummary,
  Run,
  RunSummary,
  SendResult,
  StrategySpec,
  SymbolInfo,
  TradebookImport,
  TradebookImportSummary,
  Transcript,
  WalkForwardResponse,
  WalkForwardSpec,
  Watchlist,
  WatchlistInput,
  WatchlistListResponse,
} from "./types";
import { authHeaders, readApiKey } from "./lib/apiKey";

async function request<T>(
  path: string,
  init?: RequestInit,
  opts?: { sessionOnly?: boolean },
): Promise<T> {
  let res: Response;
  try {
    // sessionOnly requests rely on the HttpOnly account cookie so a stale
    // localStorage API key cannot shadow a signed-in account session.
    const headers = authHeaders(init?.headers, opts?.sessionOnly ? "" : undefined);
    res = await fetch(path, { ...init, headers });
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

  importBars: (symbol: string, csv: string, meta?: ImportMeta) => {
    const qs = new URLSearchParams({ symbol });
    const pairs: [keyof ImportMeta, string | undefined][] = [
      ["source", meta?.source],
      ["dataset", meta?.dataset],
      ["licence", meta?.licence],
      ["entitlement", meta?.entitlement],
      ["as_of", meta?.as_of],
    ];
    for (const [k, v] of pairs) {
      if (v && v.trim()) qs.set(k, v.trim());
    }
    return request<ImportResult>(`/api/v1/bars/import?${qs.toString()}`, {
      method: "POST",
      headers: { "Content-Type": "text/csv" },
      body: csv,
    });
  },

  backtest: (body: BacktestBody) =>
    request<{ run_id: string; report: Report; inputs_fingerprint?: string }>(
      "/api/v1/backtests",
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      },
    ),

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

  indicators: (symbol: string, indicators: IndicatorSpec[]) =>
    request<IndicatorsResponse>("/api/v1/indicators", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ symbol, indicators }),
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

  listInstruments: (params?: { q?: string; exchange?: string; type?: string; underlying?: string }) => {
    const sp = new URLSearchParams();
    if (params?.q) sp.set("q", params.q);
    if (params?.exchange) sp.set("exchange", params.exchange);
    if (params?.type) sp.set("type", params.type);
    if (params?.underlying) sp.set("underlying", params.underlying);
    const qs = sp.toString();
    return request<InstrumentListResponse>(`/api/v1/instruments${qs ? `?${qs}` : ""}`);
  },

  getInstrument: (symbol: string) =>
    request<{ instrument: Instrument }>(`/api/v1/instruments/${encodeURIComponent(symbol)}`).then(
      (r) => r.instrument,
    ),

  saveInstrument: (input: InstrumentInput) =>
    request<{ instrument: Instrument; created: boolean }>("/api/v1/instruments", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(input),
    }),

  deleteInstrument: (symbol: string) =>
    request<{ deleted: string }>(`/api/v1/instruments/${encodeURIComponent(symbol)}`, {
      method: "DELETE",
    }),

  calendarDay: (date?: string, exchange?: string, category?: string) => {
    const sp = new URLSearchParams();
    if (date) sp.set("date", date);
    if (exchange) sp.set("exchange", exchange);
    if (category) sp.set("category", category);
    const qs = sp.toString();
    return request<CalendarDay>(`/api/v1/calendar/day${qs ? `?${qs}` : ""}`);
  },

  calendarSessions: (params?: { from?: string; to?: string; exchange?: string; category?: string }) => {
    const sp = new URLSearchParams();
    if (params?.from) sp.set("from", params.from);
    if (params?.to) sp.set("to", params.to);
    if (params?.exchange) sp.set("exchange", params.exchange);
    if (params?.category) sp.set("category", params.category);
    const qs = sp.toString();
    return request<CalendarSessionsResponse>(`/api/v1/calendar/sessions${qs ? `?${qs}` : ""}`);
  },

  /** Validate (dry run) or apply a licensed dataset delivery (multipart manifest + files). */
  runIngestion: (manifestJson: string, files: File[], dryRun: boolean) => {
    const form = new FormData();
    form.append("manifest", manifestJson);
    for (const f of files) form.append("files", f, f.name);
    return request<IngestReport>(`/api/v1/ingestions${dryRun ? "?dry_run=true" : ""}`, {
      method: "POST",
      body: form,
    });
  },

  listIngestions: () =>
    request<{ ingestions: IngestReceiptSummary[] }>("/api/v1/ingestions").then(
      (r) => r.ingestions ?? [],
    ),

  getIngestion: (id: string) =>
    request<IngestReceipt>(`/api/v1/ingestions/${encodeURIComponent(id)}`),

  /** Import a broker tradebook CSV (raw text/csv body) with optional provenance labels. */
  importTradebook: (csv: string, source?: string, fileName?: string) => {
    const sp = new URLSearchParams();
    if (source && source.trim()) sp.set("source", source.trim());
    if (fileName && fileName.trim()) sp.set("file_name", fileName.trim());
    const qs = sp.toString();
    return request<TradebookImport>(`/api/v1/tradebooks${qs ? `?${qs}` : ""}`, {
      method: "POST",
      headers: { "Content-Type": "text/csv" },
      body: csv,
    });
  },

  listTradebooks: () =>
    request<{ imports: TradebookImportSummary[] }>("/api/v1/tradebooks").then(
      (r) => r.imports ?? [],
    ),

  getTradebook: (id: string) =>
    request<TradebookImport>(`/api/v1/tradebooks/${encodeURIComponent(id)}`),

  reconcile: (runId: string, importId: string) =>
    request<ReconcileReport>("/api/v1/reconcile", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ run_id: runId, import_id: importId }),
    }),

  /** Attribute a saved symbol-based run's trades to the regime before each entry. */
  attribution: (runId: string) =>
    request<AttributionReport>(`/api/v1/backtests/${encodeURIComponent(runId)}/attribution`),

  /** Evidence-linked execution reviews: frozen run/import reconciliation + editable notes. */
  listReviews: () =>
    request<{ reviews: ReviewSummary[] }>("/api/v1/reviews").then((r) => r.reviews ?? []),

  getReview: (id: string) =>
    request<{ review: Review }>(`/api/v1/reviews/${encodeURIComponent(id)}`).then(
      (r) => r.review,
    ),

  createReview: (input: ReviewInput) =>
    request<{ review: Review }>("/api/v1/reviews", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(input),
    }).then((r) => r.review),

  updateReview: (id: string, notes: ReviewNotesUpdate) =>
    request<{ review: Review }>(`/api/v1/reviews/${encodeURIComponent(id)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(notes),
    }).then((r) => r.review),

  deleteReview: (id: string) =>
    request<{ deleted: string }>(`/api/v1/reviews/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),

  /** Named research symbol lists and their stored-data availability. */
  listWatchlists: () =>
    request<WatchlistListResponse>("/api/v1/watchlists").then((r) => r.watchlists ?? []),

  getWatchlist: (id: string) =>
    request<{ watchlist: Watchlist }>(`/api/v1/watchlists/${encodeURIComponent(id)}`).then(
      (r) => r.watchlist,
    ),

  createWatchlist: (input: WatchlistInput) =>
    request<{ watchlist: Watchlist }>("/api/v1/watchlists", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(input),
    }).then((r) => r.watchlist),

  updateWatchlist: (id: string, input: WatchlistInput) =>
    request<{ watchlist: Watchlist }>(`/api/v1/watchlists/${encodeURIComponent(id)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(input),
    }).then((r) => r.watchlist),

  deleteWatchlist: (id: string) =>
    request<{ deleted: string }>(`/api/v1/watchlists/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),

  // ---- Multi-tenant accounts (session cookie) ----

  accountRegister: (input: {
    email: string;
    name: string;
    password: string;
    tenant_name?: string;
  }) =>
    request<AccountPayload>(
      "/api/v1/account/register",
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(input),
      },
      { sessionOnly: true },
    ),

  accountLogin: (input: { email: string; password: string }) =>
    request<AccountPayload>(
      "/api/v1/account/login",
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(input),
      },
      { sessionOnly: true },
    ),

  accountLogout: () =>
    request<{ logged_out: boolean }>(
      "/api/v1/account/logout",
      { method: "POST" },
      { sessionOnly: true },
    ),

  accountMe: () => request<AccountPayload>("/api/v1/account/me", undefined, { sessionOnly: true }),

  createTenant: (name: string) =>
    request<AccountPayload>(
      "/api/v1/account/tenants",
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name }),
      },
      { sessionOnly: true },
    ),

  switchTenant: (tenantId: string) =>
    request<AccountPayload>(
      "/api/v1/account/switch-tenant",
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ tenant_id: tenantId }),
      },
      { sessionOnly: true },
    ),

  listMembers: () =>
    request<{ members: AccountMember[]; count: number; tenant_id: string }>(
      "/api/v1/account/members",
      undefined,
      { sessionOnly: true },
    ).then((r) => r.members ?? []),

  addMember: (email: string, role: string) =>
    request<{ member: AccountMember }>(
      "/api/v1/account/members",
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ email, role }),
      },
      { sessionOnly: true },
    ).then((r) => r.member),

  updateMemberRole: (userId: string, role: string) =>
    request<{ member: AccountMember }>(
      `/api/v1/account/members/${encodeURIComponent(userId)}`,
      {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ role }),
      },
      { sessionOnly: true },
    ).then((r) => r.member),

  removeMember: (userId: string) =>
    request<{ removed: string }>(
      `/api/v1/account/members/${encodeURIComponent(userId)}`,
      { method: "DELETE" },
      { sessionOnly: true },
    ),

  // ---- Assistant chat + speech-to-text (session cookie) ----

  listConversations: () =>
    request<{ conversations: AssistantConversation[]; count: number }>(
      "/api/v1/assistant/conversations",
      undefined,
      { sessionOnly: true },
    ).then((r) => r.conversations ?? []),

  createConversation: (title?: string) =>
    request<{ conversation: AssistantConversation }>(
      "/api/v1/assistant/conversations",
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ title: title ?? "" }),
      },
      { sessionOnly: true },
    ).then((r) => r.conversation),

  getConversation: (id: string) =>
    request<ConversationDetail>(
      `/api/v1/assistant/conversations/${encodeURIComponent(id)}`,
      undefined,
      { sessionOnly: true },
    ),

  deleteConversation: (id: string) =>
    request<{ deleted: string }>(
      `/api/v1/assistant/conversations/${encodeURIComponent(id)}`,
      { method: "DELETE" },
      { sessionOnly: true },
    ),

  sendMessage: (conversationId: string, content: string) =>
    request<SendResult>(
      "/api/v1/assistant/messages",
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ conversation_id: conversationId, content }),
      },
      { sessionOnly: true },
    ),

  /** Upload recorded audio to the STT sidecar through the API (multipart field "audio"). */
  transcribeAudio: (file: File) => {
    const form = new FormData();
    form.append("audio", file, file.name);
    return request<Transcript>(
      "/api/v1/assistant/transcribe",
      {
        method: "POST",
        body: form,
      },
      { sessionOnly: true },
    );
  },

  submitFeedback: (messageId: string, rating: "up" | "down", reason = "") =>
    request<{ feedback: AssistantFeedback }>(
      `/api/v1/assistant/messages/${encodeURIComponent(messageId)}/feedback`,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ rating, reason }),
      },
      { sessionOnly: true },
    ).then((r) => r.feedback),

  listMemory: () =>
    request<{ items: AssistantMemory[]; count: number; limit?: number }>(
      "/api/v1/assistant/memory",
      undefined,
      { sessionOnly: true },
    ).then((r) => r.items ?? []),

  addMemory: (content: string) =>
    request<{ item: AssistantMemory }>(
      "/api/v1/assistant/memory",
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ content }),
      },
      { sessionOnly: true },
    ).then((r) => r.item),

  updateMemory: (id: string, content: string) =>
    request<{ item: AssistantMemory }>(
      `/api/v1/assistant/memory/${encodeURIComponent(id)}`,
      {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ content }),
      },
      { sessionOnly: true },
    ).then((r) => r.item),

  deleteMemory: (id: string) =>
    request<{ deleted: string }>(
      `/api/v1/assistant/memory/${encodeURIComponent(id)}`,
      { method: "DELETE" },
      { sessionOnly: true },
    ),
};

export function errorMessage(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

export type RunExportFormat = "json" | "csv" | "equity";

/** Direct download URL for a persisted run (served with Content-Disposition: attachment). */
export function runExportUrl(id: string, format: RunExportFormat): string {
  return `/api/v1/backtests/${encodeURIComponent(id)}/export?format=${format}`;
}

function exportFilename(res: Response, id: string, format: RunExportFormat): string {
  const cd = res.headers.get("Content-Disposition") ?? "";
  const match = /filename="?([^";]+)"?/i.exec(cd);
  if (match && match[1]) return match[1];
  if (format === "json") return `run-${id}.json`;
  if (format === "equity") return `run-${id}-equity.csv`;
  return `run-${id}-trades.csv`;
}

/**
 * Download a run export with the stored API key attached. Direct anchor
 * downloads cannot send Authorization headers, so authenticated deployments
 * fetch the blob and trigger a temporary download link instead.
 */
export async function downloadRunExport(
  id: string,
  format: RunExportFormat,
  token?: string,
): Promise<void> {
  const url = runExportUrl(id, format);
  let res: Response;
  try {
    res = await fetch(url, {
      headers: authHeaders(undefined, token === undefined ? readApiKey() : token),
    });
  } catch {
    throw new Error("API unreachable — is the Go API running?");
  }
  if (!res.ok) {
    let msg = `HTTP ${res.status}`;
    try {
      const data = JSON.parse(await res.text()) as { error?: unknown };
      if (data && data.error != null) msg = String(data.error);
    } catch {
      // keep HTTP status fallback
    }
    throw new Error(msg);
  }
  const blob = await res.blob();
  const objectUrl = URL.createObjectURL(blob);
  const anchor = document.createElement("a");
  anchor.href = objectUrl;
  anchor.download = exportFilename(res, id, format);
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  URL.revokeObjectURL(objectUrl);
}
