import { useCallback, useEffect, useState } from "react";
import { api, downloadRunExport, errorMessage, runExportUrl } from "../api";
import { fmtDateTime, fmtNum, fmtSignedPct } from "../format";
import type { Run, RunSummary } from "../types";
import { RunDetail } from "./RunDetail";

interface Props {
  version: number;
}

export function RunsPanel({ version }: Props) {
  const [runs, setRuns] = useState<RunSummary[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [selected, setSelected] = useState<Run | null>(null);
  const [selError, setSelError] = useState<string | null>(null);
  const [exportError, setExportError] = useState<string | null>(null);
  const [selLoading, setSelLoading] = useState<string | null>(null);

  async function download(id: string, format: "json" | "csv") {
    setExportError(null);
    try {
      await downloadRunExport(id, format);
    } catch (err) {
      setExportError(errorMessage(err));
    }
  }

  const load = useCallback(async () => {
    setLoading(true);
    try {
      setRuns(await api.listRuns());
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

  async function select(id: string) {
    setSelError(null);
    setSelLoading(id);
    try {
      const run = await api.getRun(id);
      setSelected(run);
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
          <h2 className="panel-title">Saved runs</h2>
          <button className="btn ghost" type="button" onClick={() => void load()}>
            Refresh
          </button>
        </div>
        {error ? <div className="alert error">{error}</div> : null}
        {exportError ? <div className="alert error">{exportError}</div> : null}
        {loading && runs.length === 0 ? (
          <div className="empty-inline">Loading runs…</div>
        ) : runs.length === 0 ? (
          <div className="empty-inline">No runs yet. Run a backtest to see it here.</div>
        ) : (
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>When (IST)</th>
                  <th>Symbol</th>
                  <th>Strategy</th>
                  <th className="num">Bars</th>
                  <th className="num">Trades</th>
                  <th className="num">Final equity</th>
                  <th className="num">Return</th>
                  <th className="num">Max DD</th>
                  <th className="num">Costs</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {runs.map((r) => (
                  <tr key={r.id} className={selected?.id === r.id ? "row-selected" : ""}>
                    <td>{fmtDateTime(r.created_at)}</td>
                    <td className="strong">{r.symbol ?? "—"}</td>
                    <td>{r.strategy}</td>
                    <td className="num">{r.bars}</td>
                    <td className="num">{r.trades}</td>
                    <td className="num">₹{fmtNum(r.final_equity)}</td>
                    <td className={`num ${r.total_return_pct >= 0 ? "pos" : "neg"}`}>
                      {fmtSignedPct(r.total_return_pct)}
                    </td>
                    <td className="num">{r.max_drawdown_pct.toFixed(2)}%</td>
                    <td className="num muted">₹{fmtNum(r.total_costs)}</td>
                    <td>
                      <div className="row-actions">
                        <button
                          className="btn ghost small"
                          type="button"
                          onClick={() => void select(r.id)}
                          disabled={selLoading === r.id}
                        >
                          {selLoading === r.id ? "…" : "View"}
                        </button>
                        <button
                          className="btn ghost small"
                          type="button"
                          data-export-url={runExportUrl(r.id, "json")}
                          title="Download full run as JSON"
                          onClick={() => void download(r.id, "json")}
                        >
                          JSON
                        </button>
                        <button
                          className="btn ghost small"
                          type="button"
                          data-export-url={runExportUrl(r.id, "csv")}
                          title="Download trade log as CSV"
                          onClick={() => void download(r.id, "csv")}
                        >
                          CSV
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {selError ? <div className="alert error">{selError}</div> : null}
      </section>

      {selected ? (
        <RunDetail
          report={selected.report}
          runId={selected.id}
          fingerprint={selected.inputs_fingerprint}
          subtitle={`${selected.symbol ?? "inline bars"} · ${selected.strategy.type} · ${selected.bars} bars · run ${selected.id} · ${fmtDateTime(selected.created_at)}`}
        />
      ) : null}
    </div>
  );
}
