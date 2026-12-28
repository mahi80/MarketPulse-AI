import {
  useCallback,
  useEffect,
  useState,
  type ChangeEvent,
  type FormEvent,
  type ReactNode,
} from "react";
import { api, errorMessage } from "../api";
import { fmtDateTime, fmtNum, fmtSigned, fmtTs, inr } from "../format";
import type {
  ChargeBreakdown,
  ReconcilePair,
  ReconcileReport,
  RunSummary,
  TradebookImport,
  TradebookImportSummary,
} from "../types";

/** Fills shown in the import viewer; larger tradebooks still reconcile in full. */
const MAX_FILL_ROWS = 200;

function chargeTitle(c: ChargeBreakdown): string {
  return [
    `brokerage ${fmtNum(c.brokerage)}`,
    `STT/CTT ${fmtNum(c.stt)}`,
    `exchange ${fmtNum(c.exchange_txn)}`,
    `stamp ${fmtNum(c.stamp_duty)}`,
    `SEBI ${fmtNum(c.sebi_fee)}`,
    `GST ${fmtNum(c.gst)}`,
    `total ${fmtNum(c.total)}`,
  ].join(" · ");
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

export function TradebookImportView({ imp }: { imp: TradebookImport }) {
  const shown = imp.fills.slice(0, MAX_FILL_ROWS);
  return (
    <section className="panel">
      <div className="panel-head">
        <div>
          <h2 className="panel-title">Tradebook import</h2>
          <p className="panel-sub inline">
            <code>{imp.import_id}</code> · {fmtDateTime(imp.imported_at)} IST
            {imp.source ? ` · ${imp.source}` : ""}
            {imp.file_name ? ` · ${imp.file_name}` : ""}
            {imp.actor ? ` · by ${imp.actor}` : ""}
          </p>
        </div>
        <span className="badge up">
          {imp.accepted} fill{imp.accepted === 1 ? "" : "s"}
        </span>
      </div>

      <div className="stat-grid">
        <Stat label="Rows" value={`${imp.rows}`} />
        <Stat label="Accepted" value={`${imp.accepted}`} />
        <Stat label="Duplicates" value={`${imp.duplicates}`} sub="same trade_id dropped" />
        <Stat
          label="Symbols"
          value={`${imp.symbols.length}`}
          sub={imp.symbols.join(", ") || "none"}
        />
        <Stat label="First fill" value={fmtTs(imp.first_ts)} sub="IST" />
        <Stat label="Last fill" value={fmtTs(imp.last_ts)} sub="IST" />
        {imp.charges_included ? (
          <Stat
            label="Charges"
            value={inr(imp.total_charges)}
            sub={`${imp.fills.filter((f) => f.charges).length} of ${imp.fills.length} fills carry charges`}
          />
        ) : null}
      </div>

      {imp.symbols.length > 0 ? (
        <div className="chips">
          {imp.symbols.map((s) => (
            <span key={s} className="chip mono">
              {s}
            </span>
          ))}
        </div>
      ) : null}

      <div className="quality-section">
        <h3 className="quality-h">Normalized fills ({imp.fills.length})</h3>
        {imp.fills.length === 0 ? (
          <div className="empty-inline">This import has no fills.</div>
        ) : (
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>#</th>
                  <th>Time (IST)</th>
                  <th>Symbol</th>
                  <th>Side</th>
                  <th className="num">Qty</th>
                  <th className="num">Price</th>
                  {imp.charges_included ? <th className="num">Charges</th> : null}
                  <th>Order id</th>
                  <th>Trade id</th>
                  <th>Exchange</th>
                </tr>
              </thead>
              <tbody>
                {shown.map((f, i) => (
                  <tr key={i}>
                    <td className="muted">{i + 1}</td>
                    <td>{fmtTs(f.ts)}</td>
                    <td className="strong">{f.symbol}</td>
                    <td>
                      <span className={`badge ${f.side === "buy" ? "up" : "down"}`}>
                        {f.side}
                      </span>
                    </td>
                    <td className="num">{fmtNum(f.qty, 0)}</td>
                    <td className="num">{fmtNum(f.price)}</td>
                    {imp.charges_included ? (
                      <td
                        className="num"
                        title={f.charges ? chargeTitle(f.charges) : "no charges on this fill"}
                      >
                        {f.charges ? fmtNum(f.charges.total) : "—"}
                      </td>
                    ) : null}
                    <td className="mono">{f.order_id || "—"}</td>
                    <td className="mono">{f.trade_id || "—"}</td>
                    <td>{f.exchange || "—"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            <div className="table-foot muted">
              {imp.fills.length} fill{imp.fills.length === 1 ? "" : "s"} in file order
              {imp.fills.length > shown.length
                ? ` · showing first ${shown.length}`
                : ""}{" "}
              · timestamps in IST
              {imp.charges_included ? ` · charges total ${fmtNum(imp.total_charges)}` : ""}
            </div>
          </div>
        )}
      </div>
    </section>
  );
}

function PairRow({ p, chargesIncluded }: { p: ReconcilePair; chargesIncluded: boolean }) {
  return (
    <tr>
      <td className="muted">{p.index + 1}</td>
      <td>
        <span className={`badge ${p.actual.side === "long" ? "up" : "down"}`}>
          {p.actual.side}
        </span>
      </td>
      <td className="num" title={`${fmtTs(p.expected.entry_ts)} IST`}>
        {fmtNum(p.expected.entry_price)}
      </td>
      <td
        className="num"
        title={`${fmtTs(p.actual.entry_ts)} IST · diff ${fmtSigned(p.entry_diff)} · ${p.actual.entry_fills} entry fill(s)`}
      >
        {fmtNum(p.actual.entry_price)}
      </td>
      <td className="num">{fmtSigned(p.entry_diff_bps, 1)}</td>
      <td className="num" title={`${fmtTs(p.expected.exit_ts)} IST`}>
        {fmtNum(p.expected.exit_price)}
      </td>
      <td
        className="num"
        title={`${fmtTs(p.actual.exit_ts)} IST · diff ${fmtSigned(p.exit_diff)} · ${p.actual.exit_fills} exit fill(s)`}
      >
        {fmtNum(p.actual.exit_price)}
      </td>
      <td className="num">{fmtSigned(p.exit_diff_bps, 1)}</td>
      <td className="num">{fmtSigned(p.qty_diff, 0)}</td>
      <td className={`num ${p.gross_diff >= 0 ? "pos" : "neg"}`}>
        {fmtSigned(p.gross_diff)}
      </td>
      {chargesIncluded ? (
        <>
          <td
            className={`num ${p.costs_diff <= 0 ? "pos" : "neg"}`}
            title={`actual charges ${fmtNum(p.actual_charges)} − expected costs ${fmtNum(p.expected.costs)}`}
          >
            {fmtSigned(p.costs_diff)}
          </td>
          <td
            className={`num ${p.net_diff >= 0 ? "pos" : "neg"}`}
            title={`actual net ${fmtSigned(p.actual_net_pnl)} − expected net ${fmtSigned(p.expected.net_pnl)}`}
          >
            {fmtSigned(p.net_diff)}
          </td>
        </>
      ) : null}
      <td className="num muted">
        {fmtSigned(p.entry_ts_diff, 0)} / {fmtSigned(p.exit_ts_diff, 0)}
      </td>
    </tr>
  );
}

export function ReconcileReportView({ report }: { report: ReconcileReport }) {
  const clean =
    report.matched > 0 &&
    report.unmatched_expected === 0 &&
    report.unmatched_actual === 0 &&
    report.open_qty === 0;
  const badge =
    report.matched === 0
      ? { cls: "warn", label: "no matched trades" }
      : clean
        ? { cls: "up", label: "fully matched" }
        : { cls: "warn", label: "partial match" };
  const unmatched = report.unmatched_expected + report.unmatched_actual;
  const ab = report.charges_included ? report.actual_charge_breakdown : undefined;
  const rb = report.charges_included ? report.run_cost_breakdown : undefined;
  const chargeRows =
    ab && rb
      ? [
          { label: "Brokerage", expected: rb.brokerage, actual: ab.brokerage },
          { label: "STT / CTT", expected: rb.stt, actual: ab.stt },
          { label: "Exchange txn", expected: rb.exchange_txn, actual: ab.exchange_txn },
          { label: "Stamp duty", expected: rb.stamp_duty, actual: ab.stamp_duty },
          { label: "SEBI fee", expected: rb.sebi_fee, actual: ab.sebi_fee },
          { label: "GST", expected: rb.gst, actual: ab.gst },
        ]
      : null;

  return (
    <section className="panel">
      <div className="panel-head">
        <div>
          <h2 className="panel-title">Fill reconciliation</h2>
          <p className="panel-sub inline">
            {report.symbol} · run <code>{report.run_id}</code> · import{" "}
            <code>{report.import_id}</code> · {report.version}
          </p>
        </div>
        <span className={`badge ${badge.cls}`}>{badge.label}</span>
      </div>

      <div className="stat-grid">
        <Stat
          label="Matched"
          value={`${report.matched}`}
          sub={`${report.expected_trades} expected · ${report.actual_trades} actual`}
        />
        <Stat
          label="Unmatched"
          value={`${unmatched}`}
          sub={`${report.unmatched_expected} expected · ${report.unmatched_actual} actual`}
        />
        <Stat
          label="Avg entry diff"
          value={`${fmtSigned(report.avg_entry_diff_bps, 1)} bps`}
          sub="qty-weighted, matched pairs"
        />
        <Stat
          label="Avg exit diff"
          value={`${fmtSigned(report.avg_exit_diff_bps, 1)} bps`}
          sub="qty-weighted, matched pairs"
        />
        <Stat
          label="Gross diff (matched)"
          value={fmtSigned(report.matched_gross_diff)}
          sub={`${fmtSigned(report.matched_actual_gross)} vs ${fmtSigned(report.matched_expected_gross)}`}
          tone={report.matched_gross_diff >= 0 ? "up" : "down"}
        />
        <Stat
          label="Total gross diff"
          value={fmtSigned(report.total_gross_diff)}
          sub={`${fmtSigned(report.total_actual_gross)} vs ${fmtSigned(report.total_expected_gross)}`}
          tone={report.total_gross_diff >= 0 ? "up" : "down"}
        />
        {report.charges_included ? (
          <>
            <Stat
              label="Net diff (matched)"
              value={fmtSigned(report.matched_net_diff)}
              sub={`${fmtSigned(report.matched_actual_net)} vs ${fmtSigned(report.matched_expected_net)}`}
              tone={report.matched_net_diff >= 0 ? "up" : "down"}
            />
            <Stat
              label="Total charges diff"
              value={fmtSigned(report.total_charges_diff)}
              sub={`${fmtNum(report.total_actual_charges)} actual vs ${fmtNum(report.total_expected_costs)} modelled`}
            />
          </>
        ) : null}
        <Stat
          label="Open qty"
          value={fmtNum(report.open_qty, 2)}
          sub={report.open_qty > 0 ? "left open — ignored" : "flat"}
        />
      </div>

      {report.warnings.length > 0 ? (
        <div className="alert warn report-warnings">
          {report.warnings.map((w, i) => (
            <div key={i}>{w}</div>
          ))}
        </div>
      ) : null}

      <div className="quality-section">
        <h3 className="quality-h">Matched pairs ({report.pairs.length})</h3>
        {report.pairs.length === 0 ? (
          <div className="empty-inline">
            No trades were paired — check the fill symbol, timestamps and trade order.
          </div>
        ) : (
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>#</th>
                  <th>Side</th>
                  <th className="num">Exp entry</th>
                  <th className="num">Actual entry</th>
                  <th
                    className="num"
                    title="(actual entry − expected entry) / expected entry × 10,000"
                  >
                    Entry Δ bps
                  </th>
                  <th className="num">Exp exit</th>
                  <th className="num">Actual exit</th>
                  <th
                    className="num"
                    title="(actual exit − expected exit) / expected exit × 10,000"
                  >
                    Exit Δ bps
                  </th>
                  <th className="num">Qty Δ</th>
                  <th className="num" title="actual gross P&L − expected gross P&L">
                    Gross Δ
                  </th>
                  {report.charges_included ? (
                    <>
                      <th
                        className="num"
                        title="actual allocated fill charges − expected modelled costs"
                      >
                        Costs Δ
                      </th>
                      <th
                        className="num"
                        title="actual net P&L (gross − charges) − expected net P&L"
                      >
                        Net Δ
                      </th>
                    </>
                  ) : null}
                  <th className="num" title="actual minus expected, seconds">
                    Entry / exit Δ (s)
                  </th>
                </tr>
              </thead>
              <tbody>
                {report.pairs.map((p) => (
                  <PairRow key={p.index} p={p} chargesIncluded={report.charges_included} />
                ))}
              </tbody>
            </table>
            <div className="table-foot muted">
              {`Differences are actual − expected. Expected gross ${fmtSigned(report.matched_expected_gross)} · Actual gross ${fmtSigned(report.matched_actual_gross)} · Δ ${fmtSigned(report.matched_gross_diff)} (matched pairs only)`}
              {report.charges_included
                ? ` · Net: expected ${fmtSigned(report.matched_expected_net)} · actual ${fmtSigned(report.matched_actual_net)} · Δ ${fmtSigned(report.matched_net_diff)}`
                : ""}
            </div>
          </div>
        )}
      </div>

      {report.unmatched_expected_trades.length > 0 ? (
        <div className="quality-section">
          <h3 className="quality-h">
            Unmatched expected trades ({report.unmatched_expected_trades.length})
          </h3>
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>#</th>
                  <th>Entry (IST)</th>
                  <th className="num">Entry px</th>
                  <th>Exit (IST)</th>
                  <th className="num">Exit px</th>
                  <th className="num">Qty</th>
                  <th className="num">Gross</th>
                </tr>
              </thead>
              <tbody>
                {report.unmatched_expected_trades.map((t, i) => (
                  <tr key={i}>
                    <td className="muted">{i + 1}</td>
                    <td>{fmtTs(t.entry_ts)}</td>
                    <td className="num">{fmtNum(t.entry_price)}</td>
                    <td>{fmtTs(t.exit_ts)}</td>
                    <td className="num">{fmtNum(t.exit_price)}</td>
                    <td className="num">{fmtNum(t.qty, 0)}</td>
                    <td className={`num ${t.gross_pnl >= 0 ? "pos" : "neg"}`}>
                      {fmtSigned(t.gross_pnl)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : null}

      {report.unmatched_actual_trips.length > 0 ? (
        <div className="quality-section">
          <h3 className="quality-h">
            Unmatched actual round trips ({report.unmatched_actual_trips.length})
          </h3>
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>#</th>
                  <th>Side</th>
                  <th>Entry (IST)</th>
                  <th className="num">Entry px</th>
                  <th>Exit (IST)</th>
                  <th className="num">Exit px</th>
                  <th className="num">Qty</th>
                  <th className="num">Gross</th>
                  {report.charges_included ? (
                    <>
                      <th className="num">Charges</th>
                      <th className="num">Net</th>
                    </>
                  ) : null}
                  <th className="num">Fills (in/out)</th>
                </tr>
              </thead>
              <tbody>
                {report.unmatched_actual_trips.map((t, i) => (
                  <tr key={i}>
                    <td className="muted">{i + 1}</td>
                    <td>
                      <span className={`badge ${t.side === "long" ? "up" : "down"}`}>
                        {t.side}
                      </span>
                    </td>
                    <td>{fmtTs(t.entry_ts)}</td>
                    <td className="num">{fmtNum(t.entry_price)}</td>
                    <td>{fmtTs(t.exit_ts)}</td>
                    <td className="num">{fmtNum(t.exit_price)}</td>
                    <td className="num">{fmtNum(t.qty, 0)}</td>
                    <td className={`num ${t.gross_pnl >= 0 ? "pos" : "neg"}`}>
                      {fmtSigned(t.gross_pnl)}
                    </td>
                    {report.charges_included ? (
                      <>
                        <td className="num">{fmtNum(t.charges)}</td>
                        <td className={`num ${t.net_pnl >= 0 ? "pos" : "neg"}`}>
                          {fmtSigned(t.net_pnl)}
                        </td>
                      </>
                    ) : null}
                    <td className="num muted">
                      {t.entry_fills} / {t.exit_fills}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : null}

      <div className="quality-section">
        <h3 className="quality-h">Totals</h3>
        <div className="report-kv">
          <Metric k="Expected gross">{fmtSigned(report.total_expected_gross)}</Metric>
          <Metric k="Actual gross">{fmtSigned(report.total_actual_gross)}</Metric>
          <Metric k="Total gross diff">{fmtSigned(report.total_gross_diff)}</Metric>
          <Metric k="Matched gross diff">{fmtSigned(report.matched_gross_diff)}</Metric>
          <Metric k="Avg entry diff">{fmtSigned(report.avg_entry_diff_bps, 1)} bps</Metric>
          <Metric k="Avg exit diff">{fmtSigned(report.avg_exit_diff_bps, 1)} bps</Metric>
          <Metric k="Fills used">
            {report.actual_fills}
            {report.other_symbol_fills > 0
              ? ` (+${report.other_symbol_fills} other symbol${report.other_symbol_fills === 1 ? "" : "s"})`
              : ""}
          </Metric>
          <Metric k="Open qty">{fmtNum(report.open_qty, 2)}</Metric>
          {report.charges_included ? (
            <>
              <Metric k="Expected costs">{fmtNum(report.total_expected_costs)}</Metric>
              <Metric k="Actual charges">{fmtNum(report.total_actual_charges)}</Metric>
              <Metric k="Total charges diff">{fmtSigned(report.total_charges_diff)}</Metric>
              <Metric k="Expected net">{fmtSigned(report.total_expected_net)}</Metric>
              <Metric k="Actual net">{fmtSigned(report.total_actual_net)}</Metric>
              <Metric k="Total net diff">{fmtSigned(report.total_net_diff)}</Metric>
              <Metric k="Matched net diff">{fmtSigned(report.matched_net_diff)}</Metric>
            </>
          ) : null}
        </div>
        {!report.charges_included ? (
          <p className="hint">
            {`No charge columns on ${report.symbol} fills in this import: actual charges are treated as zero and net P&L comparison is unavailable.`}
          </p>
        ) : null}
      </div>

      {report.charges_included && ab && rb && chargeRows ? (
        <div className="quality-section">
          <h3 className="quality-h">Charges &amp; net P&amp;L</h3>
          <div className="report-kv">
            <Metric k="Fills with charges">
              {`${report.fills_with_charges} of ${report.actual_fills}`}
            </Metric>
            <Metric k="Actual fill charges">{fmtNum(report.actual_fill_charges)}</Metric>
            <Metric k="Expected costs">{fmtNum(report.total_expected_costs)}</Metric>
            <Metric k="Total charges diff">{fmtSigned(report.total_charges_diff)}</Metric>
            <Metric k="Expected net">{fmtSigned(report.total_expected_net)}</Metric>
            <Metric k="Actual net">{fmtSigned(report.total_actual_net)}</Metric>
            <Metric k="Total net diff">{fmtSigned(report.total_net_diff)}</Metric>
            <Metric k="Matched costs diff">{fmtSigned(report.matched_costs_diff)}</Metric>
            <Metric k="Matched net diff">{fmtSigned(report.matched_net_diff)}</Metric>
          </div>
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Charge component</th>
                  <th className="num">Modelled (run)</th>
                  <th className="num">Actual (fills)</th>
                  <th className="num">Δ</th>
                </tr>
              </thead>
              <tbody>
                {chargeRows.map((row) => {
                  const diff = row.actual - row.expected;
                  return (
                    <tr key={row.label}>
                      <td>{row.label}</td>
                      <td className="num">{fmtNum(row.expected)}</td>
                      <td className="num">{fmtNum(row.actual)}</td>
                      <td className={`num ${diff <= 0 ? "pos" : "neg"}`}>
                        {fmtSigned(diff)}
                      </td>
                    </tr>
                  );
                })}
                <tr>
                  <td className="strong">Total</td>
                  <td className="num">{fmtNum(report.total_expected_costs)}</td>
                  <td className="num">{fmtNum(ab.total)}</td>
                  <td
                    className={`num ${report.total_charges_diff <= 0 ? "pos" : "neg"}`}
                  >
                    {fmtSigned(report.total_charges_diff)}
                  </td>
                </tr>
              </tbody>
            </table>
            <div className="table-foot muted">
              {`Actual charges sum every fill of ${report.symbol} in this import; modelled costs come from the run report over all run trades. Component deltas are actual − modelled and are only comparable when the fill and trade sets match.`}
            </div>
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

export function ReconcilePanel() {
  const [imports, setImports] = useState<TradebookImportSummary[]>([]);
  const [listLoading, setListLoading] = useState(true);
  const [listError, setListError] = useState<string | null>(null);

  const [runs, setRuns] = useState<RunSummary[]>([]);
  const [runsLoading, setRunsLoading] = useState(true);
  const [runsError, setRunsError] = useState<string | null>(null);

  const [source, setSource] = useState("");
  const [fileName, setFileName] = useState<string | null>(null);
  const [csvText, setCsvText] = useState("");
  const [uploading, setUploading] = useState(false);
  const [uploadError, setUploadError] = useState<string | null>(null);

  const [selectedImportId, setSelectedImportId] = useState("");
  const [opened, setOpened] = useState<TradebookImport | null>(null);
  const [openLoading, setOpenLoading] = useState<string | null>(null);
  const [openError, setOpenError] = useState<string | null>(null);

  const [runId, setRunId] = useState("");
  const [reconciling, setReconciling] = useState(false);
  const [recError, setRecError] = useState<string | null>(null);
  const [report, setReport] = useState<ReconcileReport | null>(null);

  const loadImports = useCallback(async () => {
    setListLoading(true);
    try {
      setImports(await api.listTradebooks());
      setListError(null);
    } catch (err) {
      setListError(errorMessage(err));
    } finally {
      setListLoading(false);
    }
  }, []);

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
    void loadImports();
    void loadRuns();
  }, [loadImports, loadRuns]);

  // Default the run picker to the newest saved run with a symbol.
  useEffect(() => {
    setRunId((cur) => cur || runs.find((r) => r.symbol)?.id || "");
  }, [runs]);

  async function handleFile(e: ChangeEvent<HTMLInputElement>) {
    const f = e.target.files?.[0];
    e.target.value = "";
    if (!f) return;
    setUploadError(null);
    setFileName(f.name);
    try {
      setCsvText(await f.text());
    } catch (err) {
      setCsvText("");
      setUploadError(errorMessage(err));
    }
  }

  async function handleUpload(e: FormEvent) {
    e.preventDefault();
    setUploadError(null);
    if (!csvText.trim()) {
      setUploadError("Choose a tradebook CSV file first.");
      return;
    }
    setUploading(true);
    try {
      const imp = await api.importTradebook(csvText, source, fileName ?? undefined);
      setOpened(imp);
      setSelectedImportId(imp.import_id);
      setCsvText("");
      setFileName(null);
      setReport(null);
      await loadImports();
    } catch (err) {
      setUploadError(errorMessage(err));
    } finally {
      setUploading(false);
    }
  }

  async function useImport(id: string) {
    setSelectedImportId(id);
    setOpenError(null);
    setOpenLoading(id);
    try {
      setOpened(await api.getTradebook(id));
    } catch (err) {
      setOpenError(errorMessage(err));
    } finally {
      setOpenLoading(null);
    }
  }

  async function handleReconcile(e: FormEvent) {
    e.preventDefault();
    setRecError(null);
    if (!runId) {
      setRecError("Select a saved run with a symbol.");
      return;
    }
    if (!selectedImportId) {
      setRecError("Import or select a tradebook first.");
      return;
    }
    setReconciling(true);
    try {
      setReport(await api.reconcile(runId, selectedImportId));
    } catch (err) {
      setRecError(errorMessage(err));
    } finally {
      setReconciling(false);
    }
  }

  const runnableRuns = runs.filter((r) => r.symbol);

  return (
    <div className="two-col">
      <div className="stack">
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2 className="panel-title">Broker tradebook CSV</h2>
              <p className="panel-sub inline">
                Upload a broker tradebook export (Zerodha-style column names and common
                Indian broker aliases). Validation is all-or-nothing; repeated identical
                trade ids are dropped and conflicting ones reject the file.
              </p>
            </div>
          </div>
          <form className="form stack" onSubmit={handleUpload}>
            <label className="field">
              <span>
                Tradebook CSV
                {fileName ? <em className="muted"> (loaded {fileName})</em> : null}
              </span>
              <input
                type="file"
                accept=".csv,text/csv"
                onChange={(e) => void handleFile(e)}
              />
            </label>
            <label className="field">
              <span>Source (optional)</span>
              <input
                type="text"
                value={source}
                placeholder="e.g. zerodha"
                onChange={(e) => setSource(e.target.value)}
                spellCheck={false}
              />
            </label>
            {uploadError ? <div className="alert error">{uploadError}</div> : null}
            <div className="row-actions">
              <button className="btn primary" type="submit" disabled={uploading}>
                {uploading ? "Importing…" : "Import tradebook"}
              </button>
            </div>
            <p className="hint">
              Required columns: symbol, side (buy/sell), quantity, price, timestamp.
              Optional: trade_id, order_id, exchange, and charge columns (brokerage, STT/CTT,
              exchange charges, stamp duty, SEBI fee, GST, total charges) under common Indian
              broker header names. When a total charges column is present it wins; otherwise
              the total is the sum of the components. Timestamps accept epoch, RFC3339 and
              naive IST forms. Imports are stored as immutable JSON under{" "}
              <code>DATA_DIR/tradebooks/</code>.
            </p>
          </form>
        </section>

        <section className="panel">
          <div className="panel-head">
            <div>
              <h2 className="panel-title">Stored tradebooks</h2>
              <p className="panel-sub inline">
                Pick an import to view its fills and reconcile it against a saved run.
              </p>
            </div>
            <button className="btn ghost" type="button" onClick={() => void loadImports()}>
              Refresh
            </button>
          </div>
          {listError ? <div className="alert error">{listError}</div> : null}
          {listLoading && imports.length === 0 ? (
            <div className="empty-inline">Loading imports…</div>
          ) : imports.length === 0 ? (
            <div className="empty-inline">
              No tradebooks yet. Import a broker CSV to get started.
            </div>
          ) : (
            <div className="table-wrap">
              <table className="data-table">
                <thead>
                  <tr>
                    <th>Import</th>
                    <th>Imported (IST)</th>
                    <th>Source / file</th>
                    <th>Symbols</th>
                    <th className="num">Rows</th>
                    <th className="num">Fills</th>
                    <th className="num">Dup</th>
                    <th />
                  </tr>
                </thead>
                <tbody>
                  {imports.map((r) => (
                    <tr
                      key={r.import_id}
                      className={selectedImportId === r.import_id ? "row-selected" : ""}
                    >
                      <td className="mono">{r.import_id}</td>
                      <td>{fmtDateTime(r.imported_at)}</td>
                      <td>
                        {r.source || "unspecified"}
                        {r.file_name ? <span className="muted"> · {r.file_name}</span> : null}
                      </td>
                      <td className="mono">{r.symbols.join(", ")}</td>
                      <td className="num">{r.rows}</td>
                      <td className="num">{r.accepted}</td>
                      <td className="num muted">{r.duplicates}</td>
                      <td>
                        <div className="row-actions">
                          <button
                            className="btn ghost small"
                            type="button"
                            onClick={() => void useImport(r.import_id)}
                            disabled={openLoading === r.import_id}
                          >
                            {openLoading === r.import_id
                              ? "…"
                              : selectedImportId === r.import_id
                                ? "Selected"
                                : "Use"}
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {openError ? <div className="alert error">{openError}</div> : null}
        </section>

        {opened ? <TradebookImportView imp={opened} /> : null}
      </div>

      <div className="stack">
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2 className="panel-title">Reconcile fills vs backtest</h2>
              <p className="panel-sub inline">
                Pair actual broker round trips with the expected trades of a saved run
                for the same symbol.
              </p>
            </div>
          </div>
          <form className="form stack" onSubmit={handleReconcile}>
            <label className="field">
              <span>Saved run</span>
              <select value={runId} onChange={(e) => setRunId(e.target.value)}>
                <option value="">Select a saved run…</option>
                {runnableRuns.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.symbol} · {r.strategy} · {r.trades} trade
                    {r.trades === 1 ? "" : "s"} · {fmtDateTime(r.created_at)} · {r.id}
                  </option>
                ))}
              </select>
            </label>
            {runsError ? <div className="alert error">{runsError}</div> : null}
            {!runsLoading && runnableRuns.length === 0 ? (
              <p className="hint">No saved runs with a symbol yet — run a backtest first.</p>
            ) : null}

            <label className="field">
              <span>Tradebook import</span>
              <select
                value={selectedImportId}
                onChange={(e) => setSelectedImportId(e.target.value)}
              >
                <option value="">Select an import…</option>
                {imports.map((r) => (
                  <option key={r.import_id} value={r.import_id}>
                    {r.import_id} · {r.symbols.join(", ")} · {r.accepted} fill
                    {r.accepted === 1 ? "" : "s"}
                  </option>
                ))}
              </select>
            </label>
            {!listLoading && imports.length === 0 ? (
              <p className="hint">Import a tradebook CSV first.</p>
            ) : null}

            {recError ? <div className="alert error">{recError}</div> : null}

            <div className="row-actions">
              <button className="btn primary" type="submit" disabled={reconciling}>
                {reconciling ? "Reconciling…" : "Reconcile"}
              </button>
            </div>
            <p className="hint">
              Fills for the run's symbol are netted flat-to-flat in timestamp order
              (quantity-weighted entry/exit, flip and open-position handling) and paired
              positionally with the run's trades. Diffs are actual − expected; bps = diff
              / expected price × 10,000. When the import carries charge columns, fill
              charges are allocated pro-rata to each round trip and actual costs and net
              P&amp;L are compared with the run's modelled costs; otherwise the report
              states that the net comparison is unavailable.
            </p>
          </form>
        </section>

        {report ? <ReconcileReportView report={report} /> : null}
      </div>
    </div>
  );
}
