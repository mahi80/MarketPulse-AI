import { useCallback, useEffect, useState } from "react";
import { api, errorMessage } from "./api";
import { AccountPanel } from "./components/AccountPanel";
import { ApiKeyControl } from "./components/ApiKeyControl";
import { AssistantPanel } from "./components/AssistantPanel";
import { AttributionPanel } from "./components/AttributionPanel";
import { BarsPanel } from "./components/BarsPanel";
import { BacktestForm } from "./components/BacktestForm";
import { IndicatorsPanel } from "./components/IndicatorsPanel";
import { IngestionPanel } from "./components/IngestionPanel";
import { InstrumentsPanel } from "./components/InstrumentsPanel";
import { JournalPanel } from "./components/JournalPanel";
import { PayoffPanel } from "./components/PayoffPanel";
import { QualityPanel } from "./components/QualityPanel";
import { ReconcilePanel } from "./components/ReconcilePanel";
import { RegimePanel } from "./components/RegimePanel";
import { ReviewPanel } from "./components/ReviewPanel";
import { RunDetail } from "./components/RunDetail";
import { RunsPanel } from "./components/RunsPanel";
import { WalkForwardPanel } from "./components/WalkForwardPanel";
import { WatchlistsPanel } from "./components/WatchlistsPanel";
import { runSubtitle } from "./lib/runModel";
import type { AccountPayload, Meta, Run, SymbolInfo } from "./types";

type Tab =
  | "backtest"
  | "walkforward"
  | "regime"
  | "indicators"
  | "payoff"
  | "journal"
  | "watchlists"
  | "assistant"
  | "account"
  | "data"
  | "ingestion"
  | "reconcile"
  | "reviews"
  | "attribution"
  | "quality"
  | "instruments"
  | "runs";

const TABS: { id: Tab; label: string }[] = [
  { id: "backtest", label: "Backtest" },
  { id: "walkforward", label: "Walk-forward" },
  { id: "regime", label: "Regime" },
  { id: "indicators", label: "Indicators" },
  { id: "payoff", label: "Payoff" },
  { id: "journal", label: "Journal" },
  { id: "watchlists", label: "Watchlists" },
  { id: "assistant", label: "Assistant" },
  { id: "account", label: "Account" },
  { id: "data", label: "Data" },
  { id: "ingestion", label: "Ingestion" },
  { id: "reconcile", label: "Reconcile" },
  { id: "reviews", label: "Reviews" },
  { id: "attribution", label: "Attribution" },
  { id: "quality", label: "Quality" },
  { id: "instruments", label: "Instruments" },
  { id: "runs", label: "Runs" },
];

export default function App() {
  const [tab, setTab] = useState<Tab>("backtest");
  const [meta, setMeta] = useState<Meta | null>(null);
  const [metaError, setMetaError] = useState<string | null>(null);
  const [symbols, setSymbols] = useState<SymbolInfo[]>([]);
  const [symbolsError, setSymbolsError] = useState<string | null>(null);
  const [activeRun, setActiveRun] = useState<Run | null>(null);
  const [account, setAccount] = useState<AccountPayload | null>(null);
  const [accountChecked, setAccountChecked] = useState(false);
  const [runsVersion, setRunsVersion] = useState(0);
  const [dataVersion, setDataVersion] = useState(0);

  const refreshSymbols = useCallback(async () => {
    try {
      setSymbols(await api.listSymbols());
      setSymbolsError(null);
    } catch (err) {
      setSymbolsError(errorMessage(err));
    }
  }, []);

  useEffect(() => {
    void api
      .meta()
      .then((m) => {
        setMeta(m);
        setMetaError(null);
      })
      .catch((err) => {
        setMeta(null);
        setMetaError(errorMessage(err));
      });
    void refreshSymbols();
  }, [refreshSymbols]);

  // Load the active account session once meta reports accounts are enabled.
  useEffect(() => {
    if (!meta) return;
    if (meta.accounts_enabled !== true) {
      setAccount(null);
      setAccountChecked(true);
      return;
    }
    let cancelled = false;
    void api
      .accountMe()
      .then((ac) => {
        if (!cancelled) setAccount(ac);
      })
      .catch(() => {
        if (!cancelled) setAccount(null);
      })
      .finally(() => {
        if (!cancelled) setAccountChecked(true);
      });
    return () => {
      cancelled = true;
    };
  }, [meta]);

  const handleImported = useCallback(() => {
    void refreshSymbols();
    setDataVersion((v) => v + 1);
  }, [refreshSymbols]);

  const handleResult = useCallback((run: Run) => {
    setActiveRun(run);
    setRunsVersion((v) => v + 1);
  }, []);

  return (
    <div className="app">
      <header className="topbar">
        <div className="brand">
          <span className="brand-mark">◈</span>
          MarketPulse
          <span className="brand-sub">Backtest Workbench</span>
        </div>
        <div className="topbar-meta">
          {meta ? (
            <>
              <span className="pill">{meta.execution}</span>
              <span className="pill">v{meta.version}</span>
              <span className="pill">{meta.env}</span>
              <span className={`pill ${meta.backtest_enabled ? "ok" : "warn"}`}>
                {meta.backtest_enabled ? "engine online" : "engine offline"}
              </span>
              <span className={`pill ${meta.auth_enabled ? "ok" : "warn"}`}>
                {meta.auth_enabled ? "auth on" : "auth off"}
              </span>
              {meta.accounts_enabled ? (
                account ? (
                  <span className="pill ok">
                    {account.user.email} · {account.tenant.name} · {account.role}
                  </span>
                ) : (
                  <span className="pill">
                    {accountChecked ? "accounts on · signed out" : "accounts checking…"}
                  </span>
                )
              ) : null}
              {meta.assistant_enabled ? (
                <span className={`pill ${meta.llm_configured ? "ok" : "warn"}`}>
                  {meta.llm_configured
                    ? `assistant · ${meta.llm_model ?? "llm"}`
                    : "assistant · fallback"}
                  {meta.stt_enabled ? " · voice" : ""}
                </span>
              ) : null}
              {meta.actor ? (
                <span className="pill">
                  {meta.actor}
                  {meta.scope ? ` · ${meta.scope}` : ""}
                </span>
              ) : null}
            </>
          ) : (
            <span className="pill warn">{metaError ?? "API unreachable"}</span>
          )}
          <ApiKeyControl />
        </div>
      </header>

      <nav className="tabs" role="tablist">
        {TABS.map((t) => (
          <button
            key={t.id}
            role="tab"
            aria-selected={tab === t.id}
            className={`tab ${tab === t.id ? "active" : ""}`}
            onClick={() => setTab(t.id)}
            type="button"
          >
            {t.label}
          </button>
        ))}
      </nav>

      <main className="content">
        {tab === "backtest" ? (
          <div className="two-col">
            <BacktestForm
              symbols={symbols}
              onResult={handleResult}
              onGoToData={() => setTab("data")}
            />
            <div>
              {activeRun ? (
                <RunDetail
                  report={activeRun.report}
                  subtitle={runSubtitle(activeRun)}
                  runId={activeRun.id || undefined}
                  fingerprint={activeRun.inputs_fingerprint}
                />
              ) : (
                <section className="panel">
                  <div className="empty-state">
                    <p className="empty-title">Results appear here</p>
                    <p>
                      Pick a stored symbol and a strategy, then run. You get the equity
                      curve, trade list, max drawdown and the exact Indian F&amp;O costs
                      charged on every leg.
                    </p>
                  </div>
                </section>
              )}
            </div>
          </div>
        ) : null}

        {tab === "data" ? (
          <BarsPanel
            symbols={symbols}
            symbolsError={symbolsError}
            onImported={handleImported}
          />
        ) : null}

        {tab === "walkforward" ? (
          <WalkForwardPanel
            symbols={symbols}
            enabled={meta ? meta.walkforward_enabled !== false : true}
            onGoToData={() => setTab("data")}
          />
        ) : null}

        {tab === "regime" ? (
          <RegimePanel
            symbols={symbols}
            enabled={meta ? meta.regime_enabled !== false : true}
            onGoToData={() => setTab("data")}
          />
        ) : null}

        {tab === "indicators" ? (
          <IndicatorsPanel
            symbols={symbols}
            enabled={meta ? meta.indicators_enabled !== false : true}
            onGoToData={() => setTab("data")}
          />
        ) : null}

        {tab === "payoff" ? (
          <PayoffPanel enabled={meta ? meta.payoff_enabled !== false : true} />
        ) : null}

        {tab === "journal" ? <JournalPanel /> : null}

        {tab === "watchlists" ? <WatchlistsPanel symbols={symbols} /> : null}

        {tab === "assistant" ? (
          meta?.accounts_enabled && !accountChecked ? (
            <section className="panel">
              <div className="empty-state">
                <p className="empty-title">Checking your session…</p>
                <p>Looking for a signed-in workspace before loading assistant conversations.</p>
              </div>
            </section>
          ) : meta?.accounts_enabled && !account ? (
            <section className="panel">
              <div className="empty-state">
                <p className="empty-title">Sign in to use the assistant</p>
                <p>
                  Assistant conversations are private to your user inside the active workspace.
                  Open the Account tab to sign in or create an account.
                </p>
                <button
                  className="btn primary"
                  type="button"
                  onClick={() => setTab("account")}
                >
                  Go to Account
                </button>
              </div>
            </section>
          ) : (
            <AssistantPanel
              enabled={meta?.assistant_enabled === true}
              sttEnabled={meta?.stt_enabled === true}
              workspaceId={account?.tenant.id ?? ""}
              readOnly={account?.role === "viewer"}
            />
          )
        ) : null}

        {tab === "account" ? (
          meta ? (
            <AccountPanel
              enabled={meta.accounts_enabled === true}
              onAccountChange={setAccount}
            />
          ) : (
            <section className="panel">
              <div className="empty-state">
                <p className="empty-title">Checking API…</p>
                <p>{metaError ?? "Loading API metadata before opening accounts."}</p>
              </div>
            </section>
          )
        ) : null}

        {tab === "ingestion" ? (
          <IngestionPanel version={dataVersion} onImported={handleImported} />
        ) : null}

        {tab === "reconcile" ? <ReconcilePanel /> : null}

        {tab === "reviews" ? <ReviewPanel /> : null}

        {tab === "attribution" ? <AttributionPanel /> : null}

        {tab === "quality" ? <QualityPanel version={dataVersion} /> : null}

        {tab === "instruments" ? <InstrumentsPanel /> : null}

        {tab === "runs" ? <RunsPanel version={runsVersion} /> : null}
      </main>

      <footer className="footer">
        Paper-only MVP · Research tool, not investment advice · Timestamps in IST
      </footer>
    </div>
  );
}
