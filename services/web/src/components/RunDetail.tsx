import { useState } from "react";
import type { ReactNode } from "react";
import { downloadRunExport, errorMessage, runExportUrl } from "../api";
import { fmtNum, fmtSignedPct, fmtTs, inr } from "../format";
import type { CostBreakdown, CostOverrides, Report } from "../types";
import { EquityChart } from "./EquityChart";
import { TradesTable } from "./TradesTable";

interface StatProps {
  label: string;
  value: string;
  sub?: string;
  tone?: "up" | "down" | "neutral";
}

function Stat({ label, value, sub, tone = "neutral" }: StatProps) {
  return (
    <div className="stat">
      <div className="stat-label">{label}</div>
      <div className={`stat-value ${tone}`}>{value}</div>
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

const MARKET_LABELS: Record<string, string> = {
  equity_fno: "Equity & F&O (NSE/BSE)",
  mcx_non_agri: "Commodity — MCX non-agri",
  mcx_agri: "Commodity — MCX agri",
};

const OVERRIDE_LABELS: [keyof CostOverrides, string][] = [
  ["brokerage_per_order", "brokerage/order"],
  ["stt_options_sell", "stt_options_sell"],
  ["stt_futures_sell", "stt_futures_sell"],
  ["exchange_txn_options", "exchange_txn_options"],
  ["exchange_txn_futures", "exchange_txn_futures"],
  ["stamp_duty_options_buy", "stamp_duty_options_buy"],
  ["stamp_duty_futures_buy", "stamp_duty_futures_buy"],
  ["sebi_fee", "sebi_fee"],
  ["gst", "gst"],
];

function activeOverrides(o: CostOverrides | undefined): { key: string; value: number }[] {
  if (!o) return [];
  const out: { key: string; value: number }[] = [];
  for (const [field, label] of OVERRIDE_LABELS) {
    const v = o[field];
    if (typeof v === "number") out.push({ key: label, value: v });
  }
  return out;
}

function BreakdownRows({ b }: { b: CostBreakdown }) {
  const rows: [string, number][] = [
    ["Brokerage", b.brokerage],
    ["STT / CTT", b.stt],
    ["Exchange txn", b.exchange_txn],
    ["Stamp duty", b.stamp_duty],
    ["SEBI fee", b.sebi_fee],
    ["GST", b.gst],
  ];
  return (
    <>
      {rows.map(([label, v]) => (
        <Metric key={label} k={label}>
          {inr(v)}
        </Metric>
      ))}
    </>
  );
}

interface Props {
  report: Report;
  subtitle?: string;
  /** Persisted run id; when set, download links for JSON / CSV exports are shown. */
  runId?: string;
  /** SHA-256 over the resolved request inputs, when the run was persisted with one. */
  fingerprint?: string;
}

export function RunDetail({ report, subtitle, runId, fingerprint }: Props) {
  const [exportError, setExportError] = useState<string | null>(null);
  const retTone = report.total_return_pct >= 0 ? "up" : "down";
  const wins = report.trades.filter((t) => t.net_pnl > 0).length;
  const losses = report.trades.length - wins;
  const netTotal = report.trades.reduce((s, t) => s + t.net_pnl, 0);
  const exec = report.execution;
  const contract = report.contract ?? null;
  const warnings = report.warnings ?? [];
  const assumptions = report.assumptions ?? [];
  const overrides = activeOverrides(exec?.cost_overrides);
  const fp = fingerprint ?? null;

  return (
    <section className="panel">
      <div className="panel-head">
        {subtitle ? <div className="panel-sub inline">{subtitle}</div> : <span />}
        {runId ? (
          <div className="export-row">
            <span className="journal-k">Download</span>
            <button
              className="btn ghost small"
              type="button"
              data-export-url={runExportUrl(runId, "json")}
              onClick={() => {
                setExportError(null);
                void downloadRunExport(runId!, "json").catch((err) =>
                  setExportError(errorMessage(err)),
                );
              }}
            >
              Run JSON
            </button>
            <button
              className="btn ghost small"
              type="button"
              data-export-url={runExportUrl(runId, "csv")}
              onClick={() => {
                setExportError(null);
                void downloadRunExport(runId!, "csv").catch((err) =>
                  setExportError(errorMessage(err)),
                );
              }}
            >
              Trades CSV
            </button>
            <button
              className="btn ghost small"
              type="button"
              data-export-url={runExportUrl(runId, "equity")}
              onClick={() => {
                setExportError(null);
                void downloadRunExport(runId!, "equity").catch((err) =>
                  setExportError(errorMessage(err)),
                );
              }}
            >
              Equity CSV
            </button>
          </div>
        ) : null}
      </div>
      {exportError ? <div className="alert error">{exportError}</div> : null}
      <div className="stat-grid">
        <Stat label="Final equity" value={inr(report.final_equity)} tone={retTone} />
        <Stat
          label="Total return"
          value={fmtSignedPct(report.total_return_pct)}
          tone={retTone}
          sub={`Net P&L ${netTotal >= 0 ? "+" : ""}${fmtNum(netTotal)}`}
        />
        <Stat label="Max drawdown" value={`${report.max_drawdown_pct.toFixed(2)}%`} />
        <Stat
          label="Total costs"
          value={inr(report.total_costs)}
          sub={
            typeof report.total_friction === "number"
              ? `Friction incl. slippage ${inr(report.total_friction)}`
              : "fees & taxes"
          }
        />
        <Stat
          label="Trades"
          value={`${report.trades.length}`}
          sub={report.trades.length > 0 ? `${wins}W / ${losses}L` : "none"}
        />
      </div>

      {warnings.length > 0 ? (
        <div className="alert warn report-warnings">
          <strong>Execution warnings</strong>
          <ul className="report-list">
            {warnings.map((w, i) => (
              <li key={i}>{w}</li>
            ))}
          </ul>
        </div>
      ) : null}

      <EquityChart curve={report.equity_curve} />
      <TradesTable trades={report.trades} />

      {report.cost_breakdown || exec ? (
        <div className="quality-section">
          <h3 className="quality-h">Costs &amp; execution</h3>
          <div className="report-kv">
            {report.cost_breakdown ? <BreakdownRows b={report.cost_breakdown} /> : null}
            {typeof report.slippage_cost === "number" ? (
              <Metric k="Slippage cost">{inr(report.slippage_cost)}</Metric>
            ) : null}
            {typeof report.total_friction === "number" ? (
              <Metric k="Total friction">{inr(report.total_friction)}</Metric>
            ) : null}
          </div>
          {exec ? (
            <div className="report-kv">
              <Metric k="Engine">
                {report.version ?? "backtest"}
                {report.engine_version ? ` · ${report.engine_version}` : ""}
              </Metric>
              <Metric k="Cost schedule">
                {exec.cost_schedule}
                {exec.cost_schedules_used?.length
                  ? ` · used ${exec.cost_schedules_used.join(", ")}`
                  : " · no fills"}
              </Metric>
              <Metric k="Participation cap">
                {exec.max_participation_pct != null
                  ? `${exec.max_participation_pct}% of bar volume`
                  : "unlimited"}
              </Metric>
              <Metric k="Slippage">{exec.slippage_bps} bps</Metric>
              <Metric k="Segment">{exec.segment}</Metric>
              {exec.market ? (
                <Metric k="Market">{MARKET_LABELS[exec.market] ?? exec.market}</Metric>
              ) : null}
              <Metric k="Fills">
                {exec.fills} across {report.trades.length} trade
                {report.trades.length === 1 ? "" : "s"}
              </Metric>
              <Metric k="Bars">
                {exec.bars} · {fmtTs(exec.first_ts)} → {fmtTs(exec.last_ts)} IST
              </Metric>
              <Metric k="Overrides">
                {overrides.length > 0 ? (
                  <span className="chips">
                    {overrides.map((o) => (
                      <span key={o.key} className="chip">
                        {o.key} = {o.value}
                      </span>
                    ))}
                  </span>
                ) : (
                  "none"
                )}
              </Metric>
            </div>
          ) : null}
        </div>
      ) : null}

      {contract ? (
        <div className="quality-section">
          <h3 className="quality-h">Contract</h3>
          <div className="report-kv">
            <Metric k="Expiry">{fmtTs(contract.expiry_ts)} IST</Metric>
            <Metric k="Size">
              {contract.lots} lot{contract.lots === 1 ? "" : "s"} × {fmtNum(contract.lot_size, 0)} ={" "}
              {fmtNum(contract.lots * contract.lot_size, 0)} units
            </Metric>
            <Metric k="Settlement">
              {contract.expired_in_position ? (
                <span className="badge warn">expired in position — settled at close</span>
              ) : (
                <span className="badge muted">flat at expiry</span>
              )}
            </Metric>
            {contract.lot_changes?.length ? (
              <Metric k="Lot revisions">
                <span className="chips">
                  {contract.lot_changes.map((lc, i) => (
                    <span key={i} className="chip">
                      <span className="chip-ts">{fmtTs(lc.from_ts)}</span>
                      <span className="chip-state">→ {fmtNum(lc.lot_size, 0)}</span>
                    </span>
                  ))}
                </span>
              </Metric>
            ) : null}
          </div>
        </div>
      ) : null}

      {fp ? (
        <div className="quality-section">
          <h3 className="quality-h">Inputs fingerprint</h3>
          <span className="fingerprint">{fp}</span>
        </div>
      ) : null}

      {assumptions.length > 0 ? (
        <div className="quality-section">
          <h3 className="quality-h">Assumptions</h3>
          <ul className="quality-assumptions">
            {assumptions.map((a, i) => (
              <li key={i}>{a}</li>
            ))}
          </ul>
        </div>
      ) : null}
    </section>
  );
}
