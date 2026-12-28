import { useEffect, useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { fmtDateTime } from "../format";
import type { Run, Segment, StrategySpec, StrategyType, SymbolInfo } from "../types";

interface Props {
  symbols: SymbolInfo[];
  onResult: (run: Run) => void;
  onGoToData: () => void;
}

export function BacktestForm({ symbols, onResult, onGoToData }: Props) {
  const [symbol, setSymbol] = useState("");
  const [strategyType, setStrategyType] = useState<StrategyType>("ema_cross");
  const [fast, setFast] = useState(9);
  const [slow, setSlow] = useState(21);
  const [qty, setQty] = useState(75);
  const [initialEquity, setInitialEquity] = useState(200000);
  const [slippageBps, setSlippageBps] = useState(1);
  const [segment, setSegment] = useState<Segment>("futures");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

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
    setBusy(true);
    try {
      const strategy: StrategySpec =
        strategyType === "ema_cross"
          ? { type: "ema_cross", fast, slow, qty }
          : { type: "buy_and_hold", qty };
      const res = await api.backtest({
        symbol,
        strategy,
        config: { initial_equity: initialEquity, slippage_bps: slippageBps, segment },
      });
      const run = await api.getRun(res.run_id);
      onResult(run);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  if (symbols.length === 0) {
    return (
      <section className="panel">
        <h2 className="panel-title">Run a backtest</h2>
        <div className="empty-state">
          <p>No bars are stored yet. Import a CSV of OHLCV bars first — then you can
            backtest a symbol with real Indian F&amp;O costs, next-open execution and slippage.</p>
          <button className="btn primary" type="button" onClick={onGoToData}>
            Import bars
          </button>
        </div>
      </section>
    );
  }

  return (
    <section className="panel">
      <h2 className="panel-title">Run a backtest</h2>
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

        <label className="field">
          <span>Strategy</span>
          <select
            value={strategyType}
            onChange={(e) => setStrategyType(e.target.value as StrategyType)}
          >
            <option value="ema_cross">EMA crossover (long only)</option>
            <option value="buy_and_hold">Buy &amp; hold</option>
          </select>
        </label>

        {strategyType === "ema_cross" ? (
          <div className="field-row">
            <label className="field">
              <span>Fast EMA</span>
              <input
                type="number"
                min={1}
                step={1}
                value={fast}
                onChange={(e) => setFast(Number(e.target.value))}
              />
            </label>
            <label className="field">
              <span>Slow EMA</span>
              <input
                type="number"
                min={2}
                step={1}
                value={slow}
                onChange={(e) => setSlow(Number(e.target.value))}
              />
            </label>
          </div>
        ) : null}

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

        {error ? <div className="alert error">{error}</div> : null}

        <button className="btn primary block" type="submit" disabled={busy}>
          {busy ? "Running…" : "Run backtest"}
        </button>
        <p className="hint">
          Decisions on bar close execute at the next bar's open. Every leg is charged the
          Indian F&amp;O cost model (brokerage, STT, exchange txn, stamp duty, SEBI, GST) plus
          adverse slippage. Paper-only — no orders are placed.
        </p>
      </form>
    </section>
  );
}

export function runSubtitle(run: Run): string {
  const strat =
    run.strategy.type === "ema_cross"
      ? `EMA ${run.strategy.fast}/${run.strategy.slow}`
      : "buy & hold";
  return `${run.symbol ?? "inline bars"} · ${strat} · qty ${run.strategy.qty} · ${run.bars} bars · ${
    run.config.segment ?? "options"
  } · run ${run.id} · ${fmtDateTime(run.created_at)}`;
}
