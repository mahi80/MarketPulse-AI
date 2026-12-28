import { useCallback, useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { fmtDateTime, fmtNum, fmtSignedPct } from "../format";
import type {
  QualityCheckStatus,
  QualityReport,
  QualityStatus,
  QualitySummary,
} from "../types";

interface Props {
  version: number;
}

function fmtInterval(seconds: number): string {
  if (seconds <= 0) return "—";
  if (seconds < 60) return `${seconds}s`;
  if (seconds < 3600) {
    const m = seconds / 60;
    return `${Number.isInteger(m) ? m : m.toFixed(1)} min`;
  }
  if (seconds < 86400) {
    const h = seconds / 3600;
    return `${Number.isInteger(h) ? h : h.toFixed(1)} h`;
  }
  const d = seconds / 86400;
  return `${Number.isInteger(d) ? d : d.toFixed(1)} d`;
}

function statusTone(s: QualityStatus): string {
  if (s === "ok") return "up";
  if (s === "warn") return "warn";
  return "down";
}

function checkTone(s: QualityCheckStatus): string {
  if (s === "pass") return "up";
  if (s === "warn") return "warn";
  return "muted";
}

function statusLabel(s: QualityStatus): string {
  if (s === "ok") return "clean";
  if (s === "warn") return "warnings";
  return "error";
}

export function QualityPanel({ version }: Props) {
  const [rows, setRows] = useState<QualitySummary[]>([]);
  const [evaluatedAt, setEvaluatedAt] = useState<string>("");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [selected, setSelected] = useState<QualityReport | null>(null);
  const [selError, setSelError] = useState<string | null>(null);
  const [selLoading, setSelLoading] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.qualityList();
      setRows(res.symbols ?? []);
      setEvaluatedAt(res.evaluated_at ?? "");
      setError(null);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load, version]);

  async function inspect(symbol: string) {
    setSelError(null);
    setSelLoading(symbol);
    try {
      setSelected(await api.qualityGet(symbol));
    } catch (err) {
      setSelError(errorMessage(err));
    } finally {
      setSelLoading(null);
    }
  }

  return (
    <div className="stack">
      <section className="panel">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">Bar data health</h2>
            <p className="panel-sub inline">
              Deterministic checks over each stored series — gaps, missing sessions,
              flat/zero-volume bars, price jumps and staleness. Nothing is modified.
            </p>
          </div>
          <button className="btn ghost" type="button" onClick={() => void load()}>
            Refresh
          </button>
        </div>
        {error ? <div className="alert error">{error}</div> : null}
        {loading && rows.length === 0 ? (
          <div className="empty-inline">Profiling stored bars…</div>
        ) : rows.length === 0 ? (
          <div className="empty-inline">
            No symbols stored yet. Import CSV bars in the Data tab first.
          </div>
        ) : (
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Symbol</th>
                  <th className="num">Bars</th>
                  <th className="num">Cadence</th>
                  <th className="num">Intraday gaps</th>
                  <th className="num">Missing sessions</th>
                  <th className="num">Flat</th>
                  <th className="num">Outliers</th>
                  <th>Stale</th>
                  <th>Status</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {rows.map((r) => (
                  <tr key={r.symbol} className={selected?.symbol === r.symbol ? "row-selected" : ""}>
                    <td className="strong">{r.symbol}</td>
                    <td className="num">{r.bars}</td>
                    <td className="num">{fmtInterval(r.interval_seconds)}</td>
                    <td className={`num ${r.intraday_gaps > 0 ? "warn-text" : "muted"}`}>
                      {r.intraday_gaps > 0 ? `${r.intraday_gaps} (${r.missing_slots} slots)` : "0"}
                    </td>
                    <td className={`num ${r.missing_sessions_count > 0 ? "warn-text" : "muted"}`}>
                      {r.missing_sessions_count}
                    </td>
                    <td className={`num ${r.flat_bars > 0 ? "warn-text" : "muted"}`}>{r.flat_bars}</td>
                    <td className={`num ${r.outliers > 0 ? "warn-text" : "muted"}`}>{r.outliers}</td>
                    <td className="muted">
                      {r.stale ? `${fmtNum(r.stale_hours, 1)} h` : "no"}
                    </td>
                    <td>
                      <span className={`badge ${statusTone(r.status)}`}>
                        {r.error ? `error: ${r.error}` : statusLabel(r.status)}
                      </span>
                    </td>
                    <td>
                      <div className="row-actions">
                        <button
                          className="btn ghost small"
                          type="button"
                          onClick={() => void inspect(r.symbol)}
                          disabled={selLoading === r.symbol}
                        >
                          {selLoading === r.symbol ? "…" : "Inspect"}
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {evaluatedAt ? (
              <div className="table-foot muted">
                Evaluated {fmtDateTime(evaluatedAt)} IST · staleness threshold 24h
              </div>
            ) : null}
          </div>
        )}
        {selError ? <div className="alert error">{selError}</div> : null}
      </section>

      {selected ? <QualityDetail report={selected} /> : null}
    </div>
  );
}

function QualityDetail({ report }: { report: QualityReport }) {
  const warns = report.checks.filter((c) => c.status === "warn").length;
  return (
    <section className="panel">
      <div className="panel-head">
        <div>
          <h2 className="panel-title">Quality report — {report.symbol}</h2>
          <p className="panel-sub inline">
            {report.bars} bars · {fmtInterval(report.interval_seconds)} cadence · evaluated{" "}
            {fmtDateTime(report.evaluated_at)} IST
          </p>
        </div>
        <span className={`badge ${statusTone(report.status)}`}>
          {statusLabel(report.status)}
          {warns > 0 ? ` · ${warns} warning${warns === 1 ? "" : "s"}` : ""}
        </span>
      </div>

      <div className="stat-grid">
        <div className="stat">
          <div className="stat-label">Bars</div>
          <div className="stat-value">{report.bars}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Cadence</div>
          <div className="stat-value">{fmtInterval(report.interval_seconds)}</div>
        </div>
        <div className="stat">
          <div className="stat-label">First bar (IST)</div>
          <div className="stat-value quality-time">{report.first_time_ist}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Last bar (IST)</div>
          <div className="stat-value quality-time">{report.last_time_ist}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Age of last bar</div>
          <div className={`stat-value ${report.stale ? "warn-text" : ""}`}>
            {fmtNum(report.stale_hours, 1)} h
          </div>
          <div className="stat-sub">{report.stale ? "stale (> 24h)" : "fresh"}</div>
        </div>
      </div>

      <div className="checks-list">
        {report.checks.map((c) => (
          <div key={c.id} className="check-row">
            <span className={`badge ${checkTone(c.status)}`}>{c.status}</span>
            <span className="check-id">{c.id}</span>
            <span className="check-summary">{c.summary}</span>
          </div>
        ))}
      </div>

      {report.intraday_gaps.length > 0 ? (
        <div className="quality-section">
          <h3 className="quality-h">Intraday gaps ({report.intraday_gaps.length})</h3>
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>After bar (IST)</th>
                  <th>Before bar (IST)</th>
                  <th className="num">Missing slots</th>
                </tr>
              </thead>
              <tbody>
                {report.intraday_gaps.slice(0, 50).map((g) => (
                  <tr key={`${g.after_ts}-${g.before_ts}`}>
                    <td>{g.after_time_ist}</td>
                    <td>{g.before_time_ist}</td>
                    <td className="num">{g.missing_slots}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            {report.intraday_gaps.length > 50 ? (
              <div className="table-foot muted">
                Showing first 50 of {report.intraday_gaps.length} gaps.
              </div>
            ) : null}
          </div>
        </div>
      ) : null}

      {report.missing_sessions_count > 0 ? (
        <div className="quality-section">
          <h3 className="quality-h">
            Missing weekday sessions ({report.missing_sessions_count})
          </h3>
          <div className="chips">
            {report.missing_sessions.map((m) => (
              <span key={m.date} className="chip mono">
                {m.date}
              </span>
            ))}
          </div>
          {report.missing_sessions_count > report.missing_sessions.length ? (
            <p className="hint">
              Listing first {report.missing_sessions.length} of {report.missing_sessions_count}.
            </p>
          ) : null}
          <p className="hint">
            Add exchange holidays (YYYY-MM-DD, one per line) to{" "}
            <code>DATA_DIR/holidays.txt</code> to exclude them.
          </p>
        </div>
      ) : null}

      {report.outliers.length > 0 ? (
        <div className="quality-section">
          <h3 className="quality-h">Price outliers ({report.outliers.length})</h3>
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Time (IST)</th>
                  <th className="num">Prev close</th>
                  <th className="num">Close</th>
                  <th className="num">Move</th>
                </tr>
              </thead>
              <tbody>
                {report.outliers.map((o) => (
                  <tr key={o.ts}>
                    <td>{o.time_ist}</td>
                    <td className="num">{fmtNum(o.prev_close)}</td>
                    <td className="num">{fmtNum(o.close)}</td>
                    <td className={`num ${o.return_pct >= 0 ? "pos" : "neg"}`}>
                      {fmtSignedPct(o.return_pct)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : null}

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
    </section>
  );
}
