import { useCallback, useEffect, useState } from "react";
import { api, errorMessage } from "./api";
import { ApiKeyControl } from "./components/ApiKeyControl";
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
import type { Meta, Run, SymbolInfo } from "./types";

type Tab =
  | "backtest"
  | "walkforward"
  | "regime"
  | "indicators"
  | "payoff"
  | "journal"
  | "watchlists"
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
