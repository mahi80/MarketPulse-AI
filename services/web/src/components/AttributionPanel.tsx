import { useCallback, useEffect, useState, type FormEvent, type ReactNode } from "react";
import { api, errorMessage } from "../api";
import { fmtDateTime, fmtNum, fmtSigned, fmtTs } from "../format";
import type {
  AttributionInterval,
  AttributionReport,
  AttributionThresholds,
  RunSummary,
} from "../types";

const DIM_ORDER = ["trend", "volatility", "participation", "event"] as const;

const DIM_LABELS: Record<string, string> = {
  trend: "Trend",
  volatility: "Volatility",
  participation: "Participation",
  event: "Event proximity",
};

function stateTone(dim: string, state: string): string {
  if (state === "unknown" || state === "uncertain") return "warn";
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
    default:
      return "accent";
  }
}

function tierBadge(tier: string): { cls: string; label: string; hint: string } {
  switch (tier) {
    case "adequate":
      return { cls: "up", label: "adequate", hint: "30 or more trades" };
    case "small":
      return { cls: "accent", label: "small", hint: "10 to 29 trades" };
    default:
      return { cls: "warn", label: "insufficient", hint: "fewer than 10 trades" };
  }
}

function overallBadge(attributed: number, th: AttributionThresholds) {
  if (attributed <= 0) return { cls: "warn", label: "no attributed trades" };
  if (attributed < th.insufficient_below) {
    return { cls: "warn", label: `insufficient sample (${attributed} attributed)` };
  }
  if (attributed < th.small_below) {
    return { cls: "accent", label: `small sample (${attributed} attributed)` };
  }
  return { cls: "up", label: `adequate sample (${attributed} attributed)` };
}

const pct = (v: number) => `${(v * 100).toFixed(1)}%`;

function ciPct(ci?: AttributionInterval): string {
  return ci ? `${pct(ci.low)}–${pct(ci.high)}` : "—";
}

function ciNet(ci?: AttributionInterval): string {
  return ci ? `${fmtSigned(ci.low, 1)} to ${fmtSigned(ci.high, 1)}` : "—";
}

function Stat({
  label,
  value,
  sub,
  tone,
}: {
  label: string;
  value: string;
  sub?: string;
  tone?: "up" | "down";
}) {
  return (
    <div className="stat">
      <div className="stat-label">{label}</div>
      <div className={["stat-value", tone].filter(Boolean).join(" ")}>{value}</div>
      {sub ? <div className="stat-sub">{sub}</div> : null}
    </div>
  );
}

function Metric({ k, children }: { k: string; children: ReactNode }) {
  return (
    <div className="journal-metric">
      <span className="journal-k">{k}</span>
      <span className="journal-v">{children}</span>
    </div>
  );
}

function StateCell({ dim, state }: { dim: string; state: string }) {
  if (state === "unknown") return <span className="muted">unknown</span>;
  return <span className={`chip-state ${stateTone(dim, state)}`}>{state}</span>;
}

export function AttributionReportView({ report }: { report: AttributionReport }) {
  const badge = overallBadge(report.attributed, report.thresholds);
  const th = report.thresholds;
  const tiers = `<${th.insufficient_below} insufficient · ${th.insufficient_below}–${th.small_below - 1} small · ≥${th.small_below} adequate`;

  return (
    <section className="panel">
      <div className="panel-head">
        <div>
          <h2 className="panel-title">Regime attribution</h2>
          <p className="panel-sub inline">
            {report.symbol} · run <code>{report.run_id}</code> · {report.strategy} ·{" "}
            {report.regime_version} · {report.version}
          </p>
        </div>
        <span className={`badge ${badge.cls}`}>{badge.label}</span>
      </div>

      <div className="stat-grid">
        <Stat
          label="Trades"
          value={`${report.trades}`}
          sub={`${report.attributed} attributed`}
        />
        <Stat
          label="Win rate"
          value={pct(report.win_rate)}
          sub={
            report.win_rate_ci
              ? `${pct(report.win_rate_ci.low)}–${pct(report.win_rate_ci.high)} · ${Math.round(
                  report.win_rate_ci.confidence * 100,
                )}% Wilson`
              : "no interval"
          }
        />
        <Stat
          label="Wins / losses"
          value={`${report.wins} / ${report.losses}`}
          sub={`${report.breakeven} break-even`}
        />
        <Stat
          label="Net P&L"
          value={fmtSigned(report.net_pnl)}
          sub={
            report.net_pnl_ci
              ? `avg ${fmtSigned(report.avg_net_pnl)} · CI ${ciNet(report.net_pnl_ci)}`
              : `avg ${fmtSigned(report.avg_net_pnl)}`
          }
          tone={report.net_pnl >= 0 ? "up" : "down"}
        />
        <Stat label="Costs" value={fmtNum(report.costs)} sub="modelled backtest costs" />
        <Stat label="Regime as of" value={fmtTs(report.regime_as_of_ts)} sub="IST" />
      </div>

      <div className="quality-section">
        <h3 className="quality-h">Current regime vector</h3>
        <div className="chips">
          {DIM_ORDER.map((dim) => (
            <span key={dim} className="chip">
              <span className="muted">{DIM_LABELS[dim]}</span>
              <span className={`chip-state ${stateTone(dim, report.current_states[dim])}`}>
                {report.current_states[dim]}
              </span>
            </span>
          ))}
        </div>
      </div>

      {report.warnings.length > 0 ? (
        <div className="alert warn report-warnings">
          {report.warnings.map((w, i) => (
            <div key={i}>{w}</div>
          ))}
        </div>
      ) : null}

      {report.dimensions.map((d) => (
        <div className="quality-section" key={d.name}>
          <h3 className="quality-h">
            {`${DIM_LABELS[d.name] ?? d.name} (${d.buckets.length} state${
              d.buckets.length === 1 ? "" : "s"
            })`}
          </h3>
          {d.buckets.length === 0 ? (
            <div className="empty-inline">No attributed trades for this dimension.</div>
          ) : (
            <div className="table-wrap">
              <table className="data-table">
                <thead>
                  <tr>
                    <th>State</th>
                    <th className="num">Trades</th>
                    <th className="num" title="bucket trades / attributed trades">
                      Share
                    </th>
                    <th className="num">Win rate</th>
                    <th className="num" title="95% Wilson score interval for the win rate">
                      Win rate 95% CI
                    </th>
                    <th className="num">Avg net</th>
                    <th className="num">Net P&L</th>
                    <th
                      className="num"
                      title="Mean net P&L ± 1.96 standard errors (needs at least 2 trades)"
                    >
                      Net 95% CI
                    </th>
                    <th>Sample</th>
                  </tr>
                </thead>
                <tbody>
                  {d.buckets.map((b) => {
                    const tier = tierBadge(b.sample_tier);
                    return (
                      <tr key={b.state}>
                        <td>
                          <span className={`badge ${stateTone(d.name, b.state)}`}>
                            {b.state}
                          </span>
                        </td>
                        <td className="num">{b.trades}</td>
                        <td className="num">{pct(b.share)}</td>
                        <td className="num">{pct(b.win_rate)}</td>
                        <td className="num">{ciPct(b.win_rate_ci)}</td>
                        <td className={`num ${b.avg_net_pnl >= 0 ? "pos" : "neg"}`}>
                          {fmtSigned(b.avg_net_pnl)}
                        </td>
                        <td className={`num ${b.net_pnl >= 0 ? "pos" : "neg"}`}>
                          {fmtSigned(b.net_pnl)}
                        </td>
                        <td className="num">{ciNet(b.net_pnl_ci)}</td>
                        <td>
                          <span className={`badge ${tier.cls}`} title={tier.hint}>
                            {tier.label}
                          </span>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
              <div className="table-foot muted">
                {`Share is of ${report.attributed} attributed trade${
                  report.attributed === 1 ? "" : "s"
                } · counts are per dimension (each trade appears once per axis) · tiers: ${tiers}`}
              </div>
            </div>
          )}
        </div>
      ))}

      <div className="quality-section">
        <h3 className="quality-h">
          {`Trade attribution (${report.trade_attribution.length})`}
        </h3>
        {report.trade_attribution.length === 0 ? (
          <div className="empty-inline">This run has no trades to attribute.</div>
        ) : (
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>#</th>
                  <th>Entry (IST)</th>
                  <th>Regime point (IST)</th>
                  <th>Trend</th>
                  <th>Volatility</th>
                  <th>Participation</th>
                  <th>Event</th>
                  <th className="num">Net P&L</th>
                  <th>Outcome</th>
                </tr>
              </thead>
              <tbody>
                {report.trade_attribution.map((r) => (
                  <tr key={r.index} className={r.attributed ? "" : "muted"}>
                    <td className="muted">{r.index + 1}</td>
                    <td>{fmtTs(r.entry_ts)}</td>
                    <td
                      title={
                        r.attributed
                          ? "latest stabilized regime point strictly before entry"
                          : "no regime point strictly before this entry"
                      }
                    >
                      {r.attributed ? fmtTs(r.regime_ts) : "—"}
                    </td>
                    <td>
                      <StateCell dim="trend" state={r.trend} />
                    </td>
                    <td>
                      <StateCell dim="volatility" state={r.volatility} />
                    </td>
                    <td>
                      <StateCell dim="participation" state={r.participation} />
                    </td>
                    <td>
                      <StateCell dim="event" state={r.event} />
                    </td>
                    <td className={`num ${r.net_pnl >= 0 ? "pos" : "neg"}`}>
                      {fmtSigned(r.net_pnl)}
                    </td>
                    <td>
                      {r.win ? (
                        <span className="badge up">win</span>
                      ) : r.net_pnl < 0 ? (
                        <span className="badge down">loss</span>
                      ) : (
                        <span className="badge muted">break-even</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            <div className="table-foot muted">
              Each trade uses the last stabilized regime point strictly before its entry (no
              look-ahead) · unattributed trades are excluded from buckets · break-even (net
              P&amp;L = 0) is not a win
            </div>
          </div>
        )}
      </div>

      <div className="quality-section">
        <h3 className="quality-h">Evidence &amp; thresholds</h3>
        <div className="report-kv">
          <Metric k="Sample tiers">{tiers}</Metric>
          <Metric k="Confidence level">
            {`${Math.round(th.confidence_level * 100)}% (Wilson win rate, normal mean net)`}
          </Metric>
          <Metric k="Attributed">
            {`${report.attributed} of ${report.trades} trades`}
          </Metric>
          <Metric k="Bars">
            {`${report.bars} · ${fmtTs(report.bars_first_ts)} → ${fmtTs(
              report.bars_last_ts,
            )} IST`}
          </Metric>
          <Metric k="Regime">
            {`${report.regime_version} · as of ${fmtTs(report.regime_as_of_ts)} IST`}
          </Metric>
          {report.dataset ? (
            <Metric k="Dataset">
              {`${report.dataset.symbol} · ${report.dataset.source}${
                report.dataset.dataset ? ` · ${report.dataset.dataset}` : ""
              } · licence ${report.dataset.licence} · ${report.dataset.entitlement}`}
            </Metric>
          ) : null}
          {report.inputs_fingerprint ? (
            <Metric k="Inputs fingerprint">
              <span className="mono" title={report.inputs_fingerprint}>
                {report.inputs_fingerprint}
              </span>
            </Metric>
          ) : null}
        </div>
      </div>

      {report.assumptions.length > 0 ? (
        <div className="quality-section">
          <h3 className="quality-h">Assumptions</h3>
          <ul className="quality-assumptions">
            {report.assumptions.map((a, i) => (
              <li key={i}>{a}</li>
            ))}
          </ul>
        </div>
      ) : null}

      {report.limitations.length > 0 ? (
        <div className="quality-section">
          <h3 className="quality-h">Limitations</h3>
          <ul className="quality-assumptions">
            {report.limitations.map((l, i) => (
              <li key={i}>{l}</li>
            ))}
          </ul>
        </div>
      ) : null}
    </section>
  );
}

export function AttributionPanel() {
  const [runs, setRuns] = useState<RunSummary[]>([]);
  const [runsLoading, setRunsLoading] = useState(true);
  const [runsError, setRunsError] = useState<string | null>(null);

  const [runId, setRunId] = useState("");
  const [running, setRunning] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [report, setReport] = useState<AttributionReport | null>(null);

  const loadRuns = useCallback(async () => {
    setRunsLoading(true);
    try {
      setRuns(await api.listRuns());
      setRunsError(null);
    } catch (err) {
      setRunsError(errorMessage(err));
    } finally {
      setRunsLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadRuns();
  }, [loadRuns]);

  // Default the run picker to the newest saved run with a symbol.
  useEffect(() => {
    setRunId((cur) => cur || runs.find((r) => r.symbol)?.id || "");
  }, [runs]);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    if (!runId) {
      setError("Select a saved run with a symbol.");
      return;
    }
    setRunning(true);
    try {
      setReport(await api.attribution(runId));
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setRunning(false);
    }
  }

  const runnableRuns = runs.filter((r) => r.symbol);

  return (
    <div className="stack">
      <section className="panel">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">Regime attribution and review</h2>
            <p className="panel-sub inline">
              Attribute a saved run's trades to the market-regime states knowable before
              each entry, with sample sizes and confidence intervals.
            </p>
          </div>
        </div>
        <form className="form stack" onSubmit={handleSubmit}>
          <label className="field">
            <span>Saved run</span>
            <select value={runId} onChange={(e) => setRunId(e.target.value)}>
              <option value="">Select a saved run…</option>
              {runnableRuns.map((r) => (
                <option key={r.id} value={r.id}>
                  {r.symbol} · {r.strategy} · {r.trades} trade{r.trades === 1 ? "" : "s"} ·{" "}
                  {fmtDateTime(r.created_at)} · {r.id}
                </option>
              ))}
            </select>
          </label>
          {runsError ? <div className="alert error">{runsError}</div> : null}
          {!runsLoading && runnableRuns.length === 0 ? (
            <p className="hint">
              No saved runs with a symbol yet — run a backtest on a stored symbol first.
            </p>
          ) : null}
          {error ? <div className="alert error">{error}</div> : null}
          <div className="row-actions">
            <button className="btn primary" type="submit" disabled={running}>
              {running ? "Attributing…" : "Attribute run"}
            </button>
            <button className="btn ghost" type="button" onClick={() => void loadRuns()}>
              Refresh runs
            </button>
          </div>
          <p className="hint">
            The regime classifier re-runs over the run's stored bar series. Each trade is
            attributed to the latest stabilized regime point strictly before its entry
            timestamp (no look-ahead). Buckets show trade counts, win rate and mean net
            P&amp;L with 95% intervals and an explicit sample-size tier. Explanatory only:
            observational context, never a forecast, advice or an order.
          </p>
        </form>
      </section>

      {report ? <AttributionReportView report={report} /> : null}
    </div>
  );
}
