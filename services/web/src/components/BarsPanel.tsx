import { useState, type ChangeEvent, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { fmtDateTime, fmtTs } from "../format";
import type { ImportResult, SymbolInfo } from "../types";

interface Props {
  symbols: SymbolInfo[];
  symbolsError: string | null;
  onImported: () => void;
}

const SAMPLE_CSV = `time,open,high,low,close,volume
2026-12-28 09:15,100,101,99,100.5,1000
2026-12-28 09:20,100.5,102,100,101.5,1200
2026-12-28 09:25,101.5,103,101,102.5,900`;

export function BarsPanel({ symbols, symbolsError, onImported }: Props) {
  const [symbol, setSymbol] = useState("");
  const [csv, setCsv] = useState("");
  const [fileName, setFileName] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<ImportResult | null>(null);

  async function handleFile(e: ChangeEvent<HTMLInputElement>) {
    const f = e.target.files?.[0];
    if (!f) return;
    setFileName(f.name);
    setError(null);
    try {
      setCsv(await f.text());
      if (!symbol) {
        setSymbol(f.name.replace(/\.[^.]+$/, "").toUpperCase().replace(/\s+/g, "-"));
      }
    } catch (err) {
      setError(errorMessage(err));
    }
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setResult(null);
    if (!symbol.trim()) {
      setError("Enter a symbol name (e.g. NIFTY-FUT).");
      return;
    }
    if (!csv.trim()) {
      setError("Choose a CSV file or paste CSV rows first.");
      return;
    }
    setBusy(true);
    try {
      const res = await api.importBars(symbol.trim(), csv);
      setResult(res);
      setCsv("");
      setFileName(null);
      onImported();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="two-col">
      <section className="panel">
        <h2 className="panel-title">Import CSV bars</h2>
        <form className="form" onSubmit={handleSubmit}>
          <label className="field">
            <span>Symbol</span>
            <input
              type="text"
              value={symbol}
              placeholder="e.g. NIFTY-FUT"
              onChange={(e) => setSymbol(e.target.value)}
              spellCheck={false}
            />
          </label>

          <label className="field">
            <span>CSV file</span>
            <input
              type="file"
              accept=".csv,.txt,text/csv"
              onChange={(e) => void handleFile(e)}
            />
          </label>

          <label className="field">
            <span>
              or paste CSV {fileName ? <em className="muted">(loaded {fileName})</em> : null}
            </span>
            <textarea
              className="mono"
              rows={8}
              value={csv}
              placeholder={SAMPLE_CSV}
              spellCheck={false}
              onChange={(e) => setCsv(e.target.value)}
            />
          </label>

          {error ? <div className="alert error">{error}</div> : null}
          {result ? (
            <div className="alert ok">
              Imported {result.rows} rows for <strong>{result.symbol}</strong> —{" "}
              {result.inserted} inserted, {result.updated} updated, {result.total} bars
              stored ({fmtTs(result.first_ts)} → {fmtTs(result.last_ts)} IST).
            </div>
          ) : null}

          <button className="btn primary block" type="submit" disabled={busy}>
            {busy ? "Importing…" : "Import bars"}
          </button>
          <p className="hint">
            Header optional; columns <code>ts|time|date, open, high, low, close[, volume]</code>{" "}
            in any order. Timestamps: epoch seconds/ms/µs or IST datetimes like{" "}
            <code>2026-12-28 09:15</code>. Rows are merged into an existing symbol by
            timestamp — re-importing a corrected file replaces matching bars. Invalid rows
            reject the whole file (atomic).
          </p>
        </form>
      </section>

      <section className="panel">
        <h2 className="panel-title">Stored symbols</h2>
        {symbolsError ? <div className="alert error">{symbolsError}</div> : null}
        {symbols.length === 0 ? (
          <div className="empty-inline">
            No symbols stored yet. Import a CSV to get started.
          </div>
        ) : (
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Symbol</th>
                  <th className="num">Bars</th>
                  <th>First bar (IST)</th>
                  <th>Last bar (IST)</th>
                </tr>
              </thead>
              <tbody>
                {symbols.map((s) => (
                  <tr key={s.symbol}>
                    <td className="strong">{s.symbol}</td>
                    <td className="num">{s.count}</td>
                    <td>{fmtTs(s.first_ts)}</td>
                    <td>{fmtTs(s.last_ts)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            <div className="table-foot muted">
              Last refreshed {fmtDateTime(new Date().toISOString())}
            </div>
          </div>
        )}
      </section>
    </div>
  );
}
