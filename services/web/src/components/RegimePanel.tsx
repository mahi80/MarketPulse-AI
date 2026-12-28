import { useEffect, useMemo, useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { fmtPct, fmtTs } from "../format";
import type {
  RegimeDimensionName,
  RegimeResponse,
  RegimeTimelinePoint,
  SymbolInfo,
} from "../types";

interface Props {
  symbols: SymbolInfo[];
  enabled: boolean;
  onGoToData: () => void;
}

const DIM_ORDER: RegimeDimensionName[] = ["trend", "volatility", "participation", "event"];

const DIM_LABELS: Record<RegimeDimensionName, string> = {
  trend: "Trend",
  volatility: "Volatility",
  participation: "Participation",
  event: "Event proximity",
};

function stateTone(dim: RegimeDimensionName, state: string): string {
  if (state === "uncertain") return "warn";
  switch (dim) {
    case "trend":
      return state === "trend-up" ? "up" : state === "trend-down" ? "down" : "accent";
    case "volatility":
      return state === "spike" ? "down" : state === "elevated" ? "warn" : "accent";
    case "participation":
      return state === "heavy" ? "up" : "accent";
    case "event":
      return state === "event-day"
        ? "warn"
        : state === "pre-event" || state === "post-event"
          ? "accent"
          : "muted";
  }
}

interface Change {
  ts: number;
  state: string;
}

function buildTransitions(
  timeline: RegimeTimelinePoint[],
): Record<RegimeDimensionName, Change[]> {
  const out: Record<RegimeDimensionName, Change[]> = {
    trend: [],
    volatility: [],
    participation: [],
    event: [],
  };
  for (const pt of timeline) {
    for (const dim of DIM_ORDER) {
      const seq = out[dim];
      if (seq.length === 0 || seq[seq.length - 1].state !== pt[dim]) {
        seq.push({ ts: pt.ts, state: pt[dim] });
      }
    }
  }
  return out;
}

interface Outcome {
  resp: RegimeResponse;
  dwell: number;
}

export function RegimePanel({ symbols, enabled, onGoToData }: Props) {
  const [symbol, setSymbol] = useState("");
  const [minDwell, setMinDwell] = useState(3);
  const [threshold, setThreshold] = useState(0.55);
  const [exchange, setExchange] = useState<"nse" | "bse">("nse");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [outcome, setOutcome] = useState<Outcome | null>(null);

  useEffect(() => {
    if (symbols.length === 0) return;
    if (!symbol || !symbols.some((s) => s.symbol === symbol)) {
      setSymbol(symbols[0].symbol);
    }
  }, [symbols, symbol]);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setBusy(true);
    try {
      const resp = await api.regime(symbol, {
        min_dwell_bars: minDwell,
        confidence_threshold: threshold,
        exchange,
      });
      setOutcome({ resp, dwell: minDwell });
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  const transitions = useMemo(
    () => (outcome ? buildTransitions(outcome.resp.report.timeline) : null),
    [outcome],
  );

  if (symbols.length === 0) {
    return (
      <section className="panel">
        <h2 className="panel-title">Regime engine</h2>
        <div className="empty-state">
          <p>
            No bars are stored yet. Import a CSV of OHLCV bars first — the regime engine
            classifies trend, volatility, participation and expiry proximity from them.
          </p>
          <button className="btn primary" type="button" onClick={onGoToData}>
            Import bars
          </button>
        </div>
      </section>
    );
  }

  const rep = outcome?.resp.report;
  const sel = outcome?.resp.playbook;
  const bounds = sel?.playbook.bounds;

  return (
    <div className="two-col">
      <section className="panel">
        <h2 className="panel-title">Evaluate regime</h2>
        <form className="form" onSubmit={handleSubmit}>
          <label className="field">
            <span>Symbol</span>
            <select value={symbol} onChange={(e) => setSymbol(e.target.value)}>
              {symbols.map((s) => (
                <option key={s.symbol} value={s.symbol}>
                  {s.symbol} ({s.count} bars)
                </option>
              ))}
            </select>
          </label>

          <div className="field-row">
            <label className="field">
              <span>Min dwell (bars)</span>
              <input
                type="number"
                min={1}
                max={1000}
                step={1}
                value={minDwell}
                onChange={(e) => setMinDwell(Number(e.target.value))}
              />
            </label>
            <label className="field">
              <span>Exchange calendar</span>
              <select
                value={exchange}
                onChange={(e) => setExchange(e.target.value as "nse" | "bse")}
              >
                <option value="nse">NSE (Tue expiry)</option>
                <option value="bse">BSE (Thu expiry)</option>
              </select>
            </label>
          </div>

          <label className="field">
            <span>Confidence threshold</span>
            <input
              type="number"
              min={0}
              max={1}
              step={0.05}
              value={threshold}
              onChange={(e) => setThreshold(Number(e.target.value))}
            />
          </label>

          {!enabled ? (
            <div className="alert error">
              Regime engine is offline — start the Go API with <code>ENGINE_BIN</code> set.
            </div>
          ) : null}
          {error ? <div className="alert error">{error}</div> : null}

          <button className="btn primary block" type="submit" disabled={busy}>
            {busy ? "Classifying…" : "Evaluate regime"}
          </button>
          <p className="hint">
            Deterministic, versioned classifier (<code>regime-v1</code>) over trend,
            volatility, participation and expiry proximity. Missing or low-confidence
            readings resolve to <code>uncertain</code>, which forces the defensive default.
            Research analytics only — playbooks are paper proposals, no orders are placed.
          </p>
        </form>
      </section>

      <div className="stack">
        {!outcome || !rep || !sel || !bounds ? (
          <section className="panel">
            <div className="empty-state">
              <p className="empty-title">Regime vector appears here</p>
              <p>
                Evaluate a stored symbol to see its dimension states with confidence and
                evidence, the matching playbook under bounded controls, and how the
                stabilized states changed over the session.
              </p>
            </div>
          </section>
        ) : (
          <>
            <section className="panel">
              <div className="panel-head">
                <h2 className="panel-title">Playbook selection</h2>
                <div className="badge-row">
                  <span className={`badge ${sel.mode === "alert-only" ? "warn" : "accent"}`}>
                    {sel.mode}
                  </span>
                  {sel.fallback ? <span className="badge warn">defensive default</span> : null}
                  <span className="pill">
                    {sel.playbook.id}@{sel.playbook.version}
                  </span>
                </div>
              </div>
              <div className="pb-name">{sel.playbook.name}</div>
              <p className="pb-summary">{sel.playbook.summary}</p>
              <div className="pb-grid">
                <div>
                  <div className="pb-label">Strategy</div>
                  <div className="pb-value mono">{sel.playbook.strategy}</div>
                </div>
                <div>
                  <div className="pb-label">Registry</div>
                  <div className="pb-value mono">{sel.registry_version}</div>
                </div>
                <div>
                  <div className="pb-label">Max qty</div>
                  <div className="pb-value mono">{bounds.max_qty > 0 ? bounds.max_qty : "—"}</div>
                </div>
                <div>
                  <div className="pb-label">Size multiplier</div>
                  <div className="pb-value mono">
                    {bounds.size_multiplier > 0 ? `${bounds.size_multiplier}×` : "—"}
                  </div>
                </div>
                <div>
                  <div className="pb-label">Stop multiple</div>
                  <div className="pb-value mono">
                    {bounds.stop_multiple > 0 ? `${bounds.stop_multiple}×` : "—"}
                  </div>
                </div>
                <div>
                  <div className="pb-label">Entry cutoff (IST)</div>
                  <div className="pb-value mono">{bounds.entry_cutoff_ist || "—"}</div>
                </div>
                <div>
                  <div className="pb-label">Max hold</div>
                  <div className="pb-value mono">
                    {bounds.max_holding_minutes > 0 ? `${bounds.max_holding_minutes} min` : "—"}
                  </div>
                </div>
                <div>
                  <div className="pb-label">Match confidence</div>
                  <div className="pb-value mono">
                    {sel.fallback ? "—" : fmtPct(sel.matched_confidence * 100, 0)}
                  </div>
                </div>
              </div>
              <div className="pb-block">
                <div className="pb-label">Rationale</div>
                <div className="mono rationale">{sel.rationale}</div>
              </div>
              {sel.playbook.controls.length > 0 ? (
                <div className="pb-block">
                  <div className="pb-label">Controls</div>
                  <div className="chips">
                    {sel.playbook.controls.map((c) => (
                      <span key={c} className="chip">
                        {c}
                      </span>
                    ))}
                  </div>
                </div>
              ) : null}
            </section>

            <section className="panel">
              <div className="panel-head">
                <h2 className="panel-title">Regime vector</h2>
                <span className="panel-sub slim">
                  {outcome.resp.symbol || "inline bars"} · as of {fmtTs(rep.as_of_ts)} IST ·{" "}
                  {rep.bars} bars · {rep.version}
                </span>
              </div>
              <div className="dim-grid">
                {rep.snapshot.dimensions.map((d) => {
                  const pct = Math.max(0, Math.min(100, Math.round(d.confidence * 100)));
                  return (
                    <div className="dim-card" key={d.name}>
                      <div className="dim-head">
                        <span className="dim-name">{DIM_LABELS[d.name] ?? d.name}</span>
                        <span className={`badge ${stateTone(d.name, d.state)}`}>{d.state}</span>
                      </div>
                      <div className="conf-row">
                        <div className="conf-bar">
                          <div className="conf-fill" style={{ width: `${pct}%` }} />
                        </div>
                        <span className="conf-val">{pct}%</span>
                      </div>
                      <ul className="evidence">
                        {(d.evidence ?? []).map((e, i) => (
                          <li key={i}>{e}</li>
                        ))}
                      </ul>
                    </div>
                  );
                })}
              </div>
            </section>

            {transitions ? (
              <section className="panel">
                <div className="panel-head">
                  <h2 className="panel-title">State timeline</h2>
                  <span className="panel-sub slim">
                    stabilized · min dwell {outcome.dwell} bar{outcome.dwell === 1 ? "" : "s"}
                  </span>
                </div>
                <div className="timeline">
                  {DIM_ORDER.map((dim) => (
                    <div className="timeline-row" key={dim}>
                      <div className="timeline-dim">{DIM_LABELS[dim]}</div>
                      <div className="chips">
                        {transitions[dim].map((c, i) => (
                          <span key={i} className="chip">
                            <span className={`chip-state ${stateTone(dim, c.state)}`}>
                              {c.state}
                            </span>
                            <span className="chip-ts">{fmtTs(c.ts)}</span>
                          </span>
                        ))}
                      </div>
                    </div>
                  ))}
                </div>
              </section>
            ) : null}
          </>
        )}
      </div>
    </div>
  );
}
