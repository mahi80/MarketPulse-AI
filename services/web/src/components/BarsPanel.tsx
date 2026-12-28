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
  const [prov, setProv] = useState({
    source: "",
    dataset: "",
    licence: "",
    entitlement: "",
    as_of: "",
  });

  function setProvField(key: keyof typeof prov, value: string) {
    setProv((p) => ({ ...p, [key]: value }));
  }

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
      const res = await api.importBars(symbol.trim(), csv, prov);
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

          <div className="field-row">
            <label className="field">
              <span>Source (optional)</span>
              <input
                type="text"
                value={prov.source}
                placeholder="e.g. nse-bhavcopy-eod"
                onChange={(e) => setProvField("source", e.target.value)}
                spellCheck={false}
              />
            </label>
            <label className="field">
              <span>Dataset (optional)</span>
              <input
                type="text"
                value={prov.dataset}
                placeholder="e.g. EOD / 5m / 1m"
                onChange={(e) => setProvField("dataset", e.target.value)}
                spellCheck={false}
              />
            </label>
          </div>
          <div className="field-row">
            <label className="field">
              <span>Licence (optional)</span>
              <input
                type="text"
                value={prov.licence}
                placeholder="e.g. personal-research-only"
                onChange={(e) => setProvField("licence", e.target.value)}
                spellCheck={false}
              />
            </label>
            <label className="field">
              <span>Entitlement (optional)</span>
              <input
                type="text"
                value={prov.entitlement}
                placeholder="e.g. delayed-eod"
                onChange={(e) => setProvField("entitlement", e.target.value)}
                spellCheck={false}
              />
            </label>
          </div>
          <label className="field">
            <span>As-of — source cut-off (optional)</span>
            <input
              type="text"
              value={prov.as_of}
              placeholder="2026-12-27 or 2026-12-27 15:30 (IST)"
              onChange={(e) => setProvField("as_of", e.target.value)}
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
              {result.meta ? (
                <>
                  {" "}
                  Source <strong>{result.meta.source}</strong>
                  {result.meta.dataset ? ` (${result.meta.dataset})` : ""} · licence{" "}
                  {result.meta.licence} · entitlement {result.meta.entitlement}
                  {result.meta.fingerprint ? (
                    <>
                      {" "}
                      · sha256{" "}
                      <code title={result.meta.fingerprint}>
                        {result.meta.fingerprint.slice(0, 12)}…
                      </code>
                    </>
                  ) : null}
                </>
              ) : null}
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
            reject the whole file (atomic). Provenance is stored beside the series
            (<code>bars/&lt;symbol&gt;.meta.json</code>) with a server-computed SHA-256
            fingerprint of the canonical CSV and an <code>imported_at</code> stamp; omitted
            fields keep the previously stored value, and never-declared values read{" "}
            <code>unspecified</code>.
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
                  <th>Source</th>
                  <th>Licence / entitlement</th>
                  <th>As-of</th>
                  <th>Imported (IST)</th>
                </tr>
              </thead>
              <tbody>
                {symbols.map((s) => {
                  const m = s.meta;
                  return (
                    <tr key={s.symbol} title={m?.fingerprint ? `sha256 ${m.fingerprint}` : undefined}>
                      <td className="strong">{s.symbol}</td>
                      <td className="num">{s.count}</td>
                      <td>{fmtTs(s.first_ts)}</td>
                      <td>{fmtTs(s.last_ts)}</td>
                      <td>
                        {m ? m.source : "—"}
                        {m?.dataset ? <span className="muted"> · {m.dataset}</span> : null}
                      </td>
                      <td>
                        {m ? m.licence : "—"}
                        {m ? <span className="muted"> · {m.entitlement}</span> : null}
                      </td>
                      <td>{m?.as_of ? fmtDateTime(m.as_of) : "—"}</td>
                      <td>{m?.imported_at ? fmtDateTime(m.imported_at) : "—"}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
            <div className="table-foot muted">
              Last refreshed {fmtDateTime(new Date().toISOString())}
              {symbols.some((s) => s.meta?.fingerprint)
                ? " · hover a row for the canonical CSV SHA-256 fingerprint"
                : ""}
            </div>
          </div>
        )}
      </section>
    </div>
  );
}
