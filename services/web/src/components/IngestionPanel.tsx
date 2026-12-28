import { useCallback, useEffect, useState, type ChangeEvent } from "react";
import { api, errorMessage } from "../api";
import { fmtDateTime, fmtTs } from "../format";
import type { IngestReceipt, IngestReceiptSummary, IngestReport } from "../types";

interface Props {
  /** Bumped by the app after a successful apply so receipts reload. */
  version: number;
  /** Called after an applied delivery so stored symbols refresh elsewhere. */
  onImported: () => void;
}

function marketLabel(r: { exchange: string; commodity_class?: string }): string {
  if (r.exchange === "MCX" && r.commodity_class) {
    return r.commodity_class === "agri" ? "MCX agri" : "MCX non-agri";
  }
  return r.exchange;
}

function describeManifest(raw: string): string | null {
  try {
    const m = JSON.parse(raw) as Record<string, unknown>;
    const parts: string[] = [];
    if (typeof m.source === "string" && m.source) parts.push(m.source);
    if (typeof m.exchange === "string" && m.exchange) parts.push(m.exchange.toUpperCase());
    if (typeof m.format === "string" && m.format) parts.push(m.format);
    if (Array.isArray(m.files)) {
      parts.push(`${m.files.length} file${m.files.length === 1 ? "" : "s"}`);
    }
    return parts.length > 0 ? parts.join(" · ") : null;
  } catch {
    return null;
  }
}

export function IngestReportView({
  report,
  receiptId,
  ingestedAt,
  actor,
}: {
  report: IngestReport;
  receiptId?: string;
  ingestedAt?: string;
  actor?: string;
}) {
  const id = report.receipt_id ?? receiptId;
  return (
    <section className="panel">
      <div className="panel-head">
        <div>
          <h2 className="panel-title">
            {report.dry_run ? "Dry run — nothing written" : "Delivery applied"}
          </h2>
          <p className="panel-sub inline">
            {report.source}
            {report.dataset ? ` · ${report.dataset}` : ""} · {marketLabel(report)} ·{" "}
            {report.format} · {report.files} file{report.files === 1 ? "" : "s"} · as-of{" "}
            {fmtDateTime(report.as_of)}
            {report.session_close_ist ? ` · EOD stamped ${report.session_close_ist} IST` : ""}
          </p>
        </div>
        <span className={`badge ${report.dry_run ? "muted" : "up"}`}>
          {report.dry_run ? "dry run" : "applied"}
        </span>
      </div>

      <div className="stat-grid">
        <div className="stat">
          <div className="stat-label">Rows read</div>
          <div className="stat-value">{report.rows_read}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Accepted</div>
          <div className="stat-value">{report.rows_accepted}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Filtered</div>
          <div className="stat-value">{report.rows_filtered}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Skipped</div>
          <div className="stat-value">{report.rows_skipped}</div>
          <div className="stat-sub">no trade prices</div>
        </div>
        <div className="stat">
          <div className="stat-label">Duplicates</div>
          <div className="stat-value">{report.rows_duplicate}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Inserted</div>
          <div className="stat-value">{report.inserted}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Updated</div>
          <div className="stat-value">{report.updated}</div>
        </div>
        <div className="stat">
          <div className="stat-label">Unchanged</div>
          <div className="stat-value">{report.unchanged}</div>
        </div>
      </div>

      <p className="hint">
        Licence <strong>{report.licence}</strong> · entitlement {report.entitlement}
        {report.commodity_class ? ` · class ${report.commodity_class}` : ""}
        {id ? (
          <>
            {" "}
            · receipt <code>{id}</code>
          </>
        ) : null}
        {ingestedAt ? ` · ingested ${fmtDateTime(ingestedAt)} IST` : ""}
        {actor ? ` by ${actor}` : ""}
      </p>

      {report.warnings.length > 0 ? (
        <div className="alert warn">
          {report.warnings.map((w, i) => (
            <div key={i}>{w}</div>
          ))}
        </div>
      ) : null}

      <div className="quality-section">
        <h3 className="quality-h">Symbols ({report.symbols.length})</h3>
        {report.symbols.length === 0 ? (
          <div className="empty-inline">No symbols in this delivery.</div>
        ) : (
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Symbol</th>
                  <th className="num">Rows</th>
                  <th className="num">Inserted</th>
                  <th className="num">Updated</th>
                  <th className="num">Unchanged</th>
                  <th className="num">Total bars</th>
                  <th>First bar (IST)</th>
                  <th>Last bar (IST)</th>
                  <th>Fingerprint</th>
                </tr>
              </thead>
              <tbody>
                {report.symbols.map((s) => (
                  <tr key={s.symbol} title={s.meta?.fingerprint ? `sha256 ${s.meta.fingerprint}` : undefined}>
                    <td className="strong">{s.symbol}</td>
                    <td className="num">{s.rows}</td>
                    <td className={`num ${s.inserted > 0 ? "pos" : "muted"}`}>{s.inserted}</td>
                    <td className={`num ${s.updated > 0 ? "warn-text" : "muted"}`}>{s.updated}</td>
                    <td className="num muted">{s.unchanged}</td>
                    <td className="num">{s.total}</td>
                    <td>{fmtTs(s.first_ts)}</td>
                    <td>{fmtTs(s.last_ts)}</td>
                    <td className="mono">
                      {s.meta?.fingerprint ? `${s.meta.fingerprint.slice(0, 12)}…` : "—"}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {report.dry_run ? (
        <p className="hint">
          Dry run reports what would change; nothing is stored and no receipt is written
          until the delivery is applied.
        </p>
      ) : null}
    </section>
  );
}

export function IngestionPanel({ version, onImported }: Props) {
  const [manifestName, setManifestName] = useState<string | null>(null);
  const [manifestText, setManifestText] = useState("");
  const [files, setFiles] = useState<File[]>([]);
  const [running, setRunning] = useState<"dry" | "apply" | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<IngestReport | null>(null);

  const [receipts, setReceipts] = useState<IngestReceiptSummary[]>([]);
  const [listLoading, setListLoading] = useState(true);
  const [listError, setListError] = useState<string | null>(null);
  const [selected, setSelected] = useState<IngestReceipt | null>(null);
  const [selLoading, setSelLoading] = useState<string | null>(null);
  const [selError, setSelError] = useState<string | null>(null);

  const loadReceipts = useCallback(async () => {
    setListLoading(true);
    try {
      setReceipts(await api.listIngestions());
      setListError(null);
    } catch (err) {
      setListError(errorMessage(err));
    } finally {
      setListLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadReceipts();
  }, [loadReceipts, version]);

  async function handleManifest(e: ChangeEvent<HTMLInputElement>) {
    const f = e.target.files?.[0];
    e.target.value = "";
    if (!f) return;
    setError(null);
    setManifestName(f.name);
    try {
      const text = await f.text();
      try {
        JSON.parse(text);
      } catch {
        setManifestText("");
        setError(`Manifest ${f.name} is not valid JSON.`);
        return;
      }
      setManifestText(text);
    } catch (err) {
      setManifestText("");
      setError(errorMessage(err));
    }
  }

  function handleFiles(e: ChangeEvent<HTMLInputElement>) {
    const picked = Array.from(e.target.files ?? []);
    e.target.value = "";
    if (picked.length > 0) {
      setFiles(picked);
      setError(null);
    }
  }

  async function run(dryRun: boolean) {
    setError(null);
    if (!manifestText.trim()) {
      setError("Choose a delivery manifest JSON file first.");
      return;
    }
    if (files.length === 0) {
      setError("Choose at least one dataset file.");
      return;
    }
    setRunning(dryRun ? "dry" : "apply");
    try {
      const rep = await api.runIngestion(manifestText, files, dryRun);
      setResult(rep);
      if (!dryRun) {
        setSelected(null);
        onImported();
      }
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setRunning(null);
    }
  }

  async function openReceipt(id: string) {
    setSelError(null);
    setSelLoading(id);
    try {
      setSelected(await api.getIngestion(id));
    } catch (err) {
      setSelError(errorMessage(err));
    } finally {
      setSelLoading(null);
    }
  }

  const manifestInfo = manifestText ? describeManifest(manifestText) : null;

  return (
    <div className="two-col">
      <div className="stack">
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2 className="panel-title">Licensed dataset delivery</h2>
              <p className="panel-sub inline">
                Upload a delivery manifest with its vendor files. Validation is
                all-or-nothing: an invalid row rejects the whole delivery before
                anything is stored. Dry run checks the delivery without writing.
              </p>
            </div>
          </div>

          <div className="form stack">
            <label className="field">
              <span>
                Delivery manifest (JSON)
                {manifestName ? <em className="muted"> (loaded {manifestName})</em> : null}
              </span>
              <input
                type="file"
                accept=".json,application/json"
                onChange={(e) => void handleManifest(e)}
              />
            </label>
            {manifestInfo ? <p className="hint">Manifest: {manifestInfo}</p> : null}

            <label className="field">
              <span>
                Dataset files
                {files.length > 0 ? (
                  <em className="muted"> ({files.length} selected)</em>
                ) : null}
              </span>
              <input type="file" multiple onChange={handleFiles} />
            </label>
            {files.length > 0 ? (
              <div className="chips">
                {files.map((f) => (
                  <span key={f.name} className="chip mono" title={`${f.size} bytes`}>
                    {f.name}
                  </span>
                ))}
              </div>
            ) : null}

            {error ? <div className="alert error">{error}</div> : null}

            <div className="row-actions">
              <button
                className="btn ghost"
                type="button"
                disabled={running !== null}
                onClick={() => void run(true)}
              >
                {running === "dry" ? "Checking…" : "Dry run"}
              </button>
              <button
                className="btn primary"
                type="button"
                disabled={running !== null}
                onClick={() => void run(false)}
              >
                {running === "apply" ? "Applying…" : "Apply delivery"}
              </button>
            </div>

            <p className="hint">
              The manifest requires <code>source</code>, <code>licence</code>,{" "}
              <code>entitlement</code> and <code>as_of</code>, plus an exchange (NSE, BSE
              or MCX) and a format: <code>nse-udiff-eod</code> (NSE/BSE bhavcopy),{" "}
              <code>column-map</code> (vendor EOD CSV with named columns, MCX) or{" "}
              <code>bar-csv</code> (bar-store CSV, one file per symbol). Upload every file
              named in <code>files[].path</code> using its basename. Each applied delivery
              is recorded as an immutable receipt under <code>DATA_DIR/ingestions/</code>.
            </p>
          </div>
        </section>

        {result ? <IngestReportView report={result} /> : null}
      </div>

      <div className="stack">
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2 className="panel-title">Ingestion receipts</h2>
              <p className="panel-sub inline">
                Every applied delivery leaves an immutable, content-addressed receipt.
              </p>
            </div>
            <button className="btn ghost" type="button" onClick={() => void loadReceipts()}>
              Refresh
            </button>
          </div>
          {listError ? <div className="alert error">{listError}</div> : null}
          {listLoading && receipts.length === 0 ? (
            <div className="empty-inline">Loading receipts…</div>
          ) : receipts.length === 0 ? (
            <div className="empty-inline">
              No deliveries yet. Upload a manifest and files to apply one.
            </div>
          ) : (
            <div className="table-wrap">
              <table className="data-table">
                <thead>
                  <tr>
                    <th>Receipt</th>
                    <th>Ingested (IST)</th>
                    <th>Source</th>
                    <th>Market</th>
                    <th>Format</th>
                    <th className="num">Symbols</th>
                    <th className="num">Rows</th>
                    <th className="num">Ins</th>
                    <th className="num">Upd</th>
                    <th className="num">Unch</th>
                    <th />
                  </tr>
                </thead>
                <tbody>
                  {receipts.map((r) => (
                    <tr
                      key={r.receipt_id}
                      className={selected?.receipt_id === r.receipt_id ? "row-selected" : ""}
                    >
                      <td className="mono">{r.receipt_id}</td>
                      <td>{fmtDateTime(r.ingested_at)}</td>
                      <td>
                        {r.source}
                        {r.dataset ? <span className="muted"> · {r.dataset}</span> : null}
                      </td>
                      <td>{marketLabel(r)}</td>
                      <td>{r.format}</td>
                      <td className="num">{r.symbols}</td>
                      <td className="num">{r.rows_accepted}</td>
                      <td className="num">{r.inserted}</td>
                      <td className="num">{r.updated}</td>
                      <td className="num">{r.unchanged}</td>
                      <td>
                        <div className="row-actions">
                          <button
                            className="btn ghost small"
                            type="button"
                            onClick={() => void openReceipt(r.receipt_id)}
                            disabled={selLoading === r.receipt_id}
                          >
                            {selLoading === r.receipt_id ? "…" : "Open"}
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
              <div className="table-foot muted">
                {receipts.length} receipt{receipts.length === 1 ? "" : "s"} · hover a symbol
                row for its SHA-256 fingerprint
              </div>
            </div>
          )}
          {selError ? <div className="alert error">{selError}</div> : null}
        </section>

        {selected ? (
          <IngestReportView
            report={selected.report}
            receiptId={selected.receipt_id}
            ingestedAt={selected.ingested_at}
            actor={selected.actor}
          />
        ) : null}
      </div>
    </div>
  );
}
