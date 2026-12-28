import { fmtNum, fmtSigned, fmtTs, inr } from "../format";
import type { Trade } from "../types";

export function TradesTable({ trades }: { trades: Trade[] }) {
  if (trades.length === 0) {
    return (
      <div className="empty-inline">
        No trades were generated — try different parameters or import more bars.
      </div>
    );
  }
  return (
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
            <th className="num" title="Executed fills (entry + exit) — partial fills split into several">
              Fills
            </th>
            <th className="num">Gross</th>
            <th className="num">Costs</th>
            <th className="num">Net</th>
          </tr>
        </thead>
        <tbody>
          {trades.map((t, i) => (
            <tr key={i}>
              <td className="muted">{i + 1}</td>
              <td>{fmtTs(t.entry_ts)}</td>
              <td className="num">{fmtNum(t.entry_price)}</td>
              <td>{fmtTs(t.exit_ts)}</td>
              <td className="num">{fmtNum(t.exit_price)}</td>
              <td className="num">{fmtNum(t.qty, 0)}</td>
              <td className="num muted">{t.fills || "—"}</td>
              <td className={`num ${t.gross_pnl >= 0 ? "pos" : "neg"}`}>
                {fmtSigned(t.gross_pnl)}
              </td>
              <td className="num muted">{fmtNum(t.costs)}</td>
              <td className={`num strong ${t.net_pnl >= 0 ? "pos" : "neg"}`}>
                {fmtSigned(t.net_pnl)}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <div className="table-foot muted">
        Total costs {inr(trades.reduce((s, t) => s + t.costs, 0))} · Net{" "}
        {fmtSigned(trades.reduce((s, t) => s + t.net_pnl, 0))}
      </div>
    </div>
  );
}
