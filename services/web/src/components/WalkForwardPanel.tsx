import { useEffect, useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { fmtNum, fmtPct, fmtSignedPct, fmtTs, inr } from "../format";
import type { Segment, SliceMetrics, SymbolInfo, WalkForwardResponse } from "../types";
import { EquityChart } from "./EquityChart";

interface Props {
  symbols: SymbolInfo[];
  enabled: boolean;
  onGoToData: () => void;
}

function parseGrid(text: string): number[] | null {
  const parts = text
    .split(/[\s,]+/)
    .filter(Boolean)
    .map(Number);
  if (parts.length === 0 || parts.length > 50) return null;
  if (parts.some((n) => !Number.isInteger(n) || n < 1)) return null;
  return parts;
}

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

function toneOf(v: number): "up" | "down" {
  return v >= 0 ? "up" : "down";
}

function winSub(m: SliceMetrics): string {
  return m.win_rate == null
    ? "no trades"
    : `${Math.round(m.win_rate * 100)}% win · PF ${m.profit_factor == null ? "—" : fmtNum(m.profit_factor)}`;
}

export function WalkForwardPanel({ symbols, enabled, onGoToData }: Props) {
  const [symbol, setSymbol] = useState("");
  const [trainBars, setTrainBars] = useState(20);
  const [testBars, setTestBars] = useState(10);
  const [fastGridText, setFastGridText] = useState("3,5,8,13");
  const [slowGridText, setSlowGridText] = useState("13,21,34");
  const [qty, setQty] = useState(75);
  const [initialEquity, setInitialEquity] = useState(200000);
  const [slippageBps, setSlippageBps] = useState(1);
  const [segment, setSegment] = useState<Segment>("futures");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [outcome, setOutcome] = useState<WalkForwardResponse | null>(null);

  // Keep the symbol select valid as the stored symbol list changes.
  useEffect(() => {
    if (symbols.length === 0) return;
    if (!symbol || !symbols.some((s) => s.symbol === symbol)) {
      setSymbol(symbols[0].symbol);
    }
  }, [symbols, symbol]);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    const fast = parseGrid(fastGridText);
    const slow = parseGrid(slowGridText);
    if (!fast || !slow) {
      setError("Grids must be comma-separated positive integers (e.g. 3,5,8,13).");
      return;
    }
    setBusy(true);
    try {
      const resp = await api.walkForward(
        symbol,
        { train_bars: trainBars, test_bars: testBars, fast_grid: fast, slow_grid: slow },
        { qty, initial_equity: initialEquity, slippage_bps: slippageBps, segment },
      );
      setOutcome(resp);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  if (symbols.length === 0) {
    return (
      <section className="panel">
        <h2 className="panel-title">Walk-forward validation</h2>
        <div className="empty-state">
          <p>
            No bars are stored yet. Import a CSV of OHLCV bars first — walk-forward
            validation picks EMA parameters on each training window and scores them once on
            the untouched bars that follow.
          </p>
          <button className="btn primary" type="button" onClick={onGoToData}>
            Import bars
          </button>
        </div>
      </section>
    );
  }

  const rep = outcome?.report;
  const bm = rep?.benchmark;

  return (
    <div className="two-col">
      <section className="panel">
        <h2 className="panel-title">Run walk-forward</h2>
        <form className="form" onSubmit={handleSubmit}>
          <label className="field">
            <span>Symbol</span>
            <select value={symbol} onChange={(e) => setSymbol(e.target.value)}>
              {symbols.map((s) => (
                <option key={s.symbol} value={s.symbol}>
                  {s.symbol} ({s.count} bars)
                </option>
              ))}
            </select>
          </label>

          <div className="field-row">
            <label className="field">
              <span>Train bars</span>
              <input
                type="number"
                min={2}
                step={1}
                value={trainBars}
                onChange={(e) => setTrainBars(Number(e.target.value))}
              />
            </label>
            <label className="field">
              <span>Test bars</span>
              <input
                type="number"
                min={2}
                step={1}
                value={testBars}
                onChange={(e) => setTestBars(Number(e.target.value))}
              />
            </label>
          </div>

          <div className="field-row">
            <label className="field">
              <span>Fast EMA grid</span>
              <input
                type="text"
                value={fastGridText}
                onChange={(e) => setFastGridText(e.target.value)}
              />
            </label>
            <label className="field">
              <span>Slow EMA grid</span>
              <input
                type="text"
                value={slowGridText}
                onChange={(e) => setSlowGridText(e.target.value)}
              />
            </label>
          </div>

          <div className="field-row">
            <label className="field">
              <span>Quantity (lots × size)</span>
              <input
                type="number"
                min={1}
                step={1}
                value={qty}
                onChange={(e) => setQty(Number(e.target.value))}
              />
            </label>
            <label className="field">
              <span>Segment costs</span>
              <select value={segment} onChange={(e) => setSegment(e.target.value as Segment)}>
                <option value="futures">Futures</option>
                <option value="options">Options</option>
              </select>
            </label>
          </div>

          <div className="field-row">
            <label className="field">
              <span>Initial equity (₹)</span>
              <input
                type="number"
                min={1}
                step={1000}
                value={initialEquity}
                onChange={(e) => setInitialEquity(Number(e.target.value))}
              />
            </label>
            <label className="field">
              <span>Slippage (bps)</span>
              <input
                type="number"
                min={0}
                step={0.5}
                value={slippageBps}
                onChange={(e) => setSlippageBps(Number(e.target.value))}
              />
            </label>
          </div>

          {!enabled ? (
            <div className="alert error">
              Walk-forward engine is offline — start the Go API with <code>ENGINE_BIN</code>{" "}
              set.
            </div>
          ) : null}
          {error ? <div className="alert error">{error}</div> : null}

          <button className="btn primary block" type="submit" disabled={busy}>
            {busy ? "Validating…" : "Run walk-forward"}
          </button>
          <p className="hint">
            Rolling origin: each window tests every <code>fast &lt; slow ≤ train bars</code>{" "}
            EMA pair on the training slice, keeps the highest post-cost training equity, and
            evaluates it once on the following untouched test slice. Test windows compound
            from the previous test close. Anti-overfitting gate for playbook and strategy
            proposals — paper-only, no orders.
          </p>
        </form>
      </section>

      <div className="stack">
        {!outcome || !rep || !bm ? (
          <section className="panel">
            <div className="empty-state">
              <p className="empty-title">Out-of-sample report appears here</p>
              <p>
                Run walk-forward on a stored symbol to see the stitched out-of-sample equity
                curve, win rate and profit factor against a full-series buy &amp; hold
                reference, plus the parameters each window selected.
              </p>
            </div>
          </section>
        ) : (
          <>
            <section className="panel">
              <div className="panel-head">
                <h2 className="panel-title">Out-of-sample result</h2>
                <span className="panel-sub slim">
                  {outcome.symbol || "inline bars"} · {rep.version} · {rep.windows.length}{" "}
                  window{rep.windows.length === 1 ? "" : "s"} · {rep.oos_bars}/{rep.total_bars}{" "}
                  bars OOS · {rep.candidates_per_window} candidate
                  {rep.candidates_per_window === 1 ? "" : "s"}/window
                </span>
              </div>
              <div className="stat-grid">
                <Stat
                  label="OOS final equity"
                  value={inr(rep.oos.final_equity)}
                  tone={toneOf(rep.oos.total_return_pct)}
                />
                <Stat
                  label="OOS return"
                  value={fmtSignedPct(rep.oos.total_return_pct)}
                  tone={toneOf(rep.oos.total_return_pct)}
                  sub={`vs benchmark ${fmtSignedPct(rep.oos.total_return_pct - bm.total_return_pct)}`}
                />
                <Stat label="OOS max drawdown" value={fmtPct(rep.oos.max_drawdown_pct)} />
                <Stat
                  label="OOS trades"
                  value={`${rep.oos.trades}`}
                  sub={winSub(rep.oos)}
                />
                <Stat label="OOS costs" value={inr(rep.oos.total_costs)} />
              </div>
              <div className="pb-block">
                <div className="pb-label">
                  Benchmark — full-series buy &amp; hold (reference, not out-of-sample)
                </div>
                <div className="mono rationale">
                  Return {fmtSignedPct(bm.total_return_pct)} · max DD{" "}
                  {fmtPct(bm.max_drawdown_pct)} · final {inr(bm.final_equity)} · trades{" "}
                  {bm.trades}
                </div>
              </div>
              <EquityChart curve={rep.oos_equity_curve} />
            </section>

            <section className="panel">
              <h2 className="panel-title">Windows</h2>
              <div className="table-wrap">
                <table className="data-table">
                  <thead>
                    <tr>
                      <th>#</th>
                      <th>Train (IST)</th>
                      <th>Test (IST)</th>
                      <th className="num">EMA</th>
                      <th className="num">Train ret</th>
                      <th className="num">Train tr</th>
                      <th className="num">Test ret</th>
                      <th className="num">Test tr</th>
                      <th className="num">Test max DD</th>
                      <th className="num">Test costs</th>
                    </tr>
                  </thead>
                  <tbody>
                    {rep.windows.map((w) => (
                      <tr key={w.index}>
                        <td className="muted">{w.index + 1}</td>
                        <td>
                          {fmtTs(w.train_start_ts)} → {fmtTs(w.train_end_ts)}
                        </td>
                        <td>
                          {fmtTs(w.test_start_ts)} → {fmtTs(w.test_end_ts)}
                        </td>
                        <td className="num">
                          {w.fast}/{w.slow}
                        </td>
                        <td
                          className={`num ${
                            w.train.total_return_pct >= 0 ? "pos" : "neg"
                          }`}
                        >
                          {fmtSignedPct(w.train.total_return_pct)}
                        </td>
                        <td className="num">{w.train.trades}</td>
                        <td
                          className={`num ${w.test.total_return_pct >= 0 ? "pos" : "neg"}`}
                        >
                          {fmtSignedPct(w.test.total_return_pct)}
                        </td>
                        <td className="num">{w.test.trades}</td>
                        <td className="num">{fmtPct(w.test.max_drawdown_pct)}</td>
                        <td className="num muted">{fmtNum(w.test.total_costs)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
                <div className="table-foot muted">
                  Each window selects the (fast, slow) EMA pair with the highest post-cost
                  training equity, then scores it once on the untouched test bars. Test
                  windows compound from the previous test close; the benchmark covers the
                  full series including training periods.
                </div>
              </div>
            </section>
          </>
        )}
      </div>
    </div>
  );
}
