import { fmtNum, fmtSignedPct, inr } from "../format";
import type { Report } from "../types";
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

interface Props {
  report: Report;
  subtitle?: string;
}

export function RunDetail({ report, subtitle }: Props) {
  const retTone = report.total_return_pct >= 0 ? "up" : "down";
  const wins = report.trades.filter((t) => t.net_pnl > 0).length;
  const losses = report.trades.length - wins;
  const netTotal = report.trades.reduce((s, t) => s + t.net_pnl, 0);

  return (
    <section className="panel">
      {subtitle ? <div className="panel-sub">{subtitle}</div> : null}
      <div className="stat-grid">
        <Stat label="Final equity" value={inr(report.final_equity)} tone={retTone} />
        <Stat
          label="Total return"
          value={fmtSignedPct(report.total_return_pct)}
          tone={retTone}
          sub={`Net P&L ${netTotal >= 0 ? "+" : ""}${fmtNum(netTotal)}`}
        />
        <Stat label="Max drawdown" value={`${report.max_drawdown_pct.toFixed(2)}%`} />
        <Stat label="Total costs" value={inr(report.total_costs)} />
        <Stat
          label="Trades"
          value={`${report.trades.length}`}
          sub={report.trades.length > 0 ? `${wins}W / ${losses}L` : "none"}
        />
      </div>
      <EquityChart curve={report.equity_curve} />
      <TradesTable trades={report.trades} />
    </section>
  );
}
