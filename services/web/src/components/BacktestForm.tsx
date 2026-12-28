import { useEffect, useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { fmtDateTime } from "../format";
import type { BacktestConfig, Run, Segment, StrategySpec, StrategyType, SymbolInfo } from "../types";

const COST_SCHEDULES: { id: string; label: string }[] = [
  { id: "auto", label: "Auto (effective-dated NSE schedule)" },
  { id: "nse-fno-2023-04", label: "nse-fno-2023-04" },
  { id: "nse-fno-2024-10", label: "nse-fno-2024-10" },
  { id: "nse-fno-2026-03", label: "nse-fno-2026-03" },
  { id: "nse-fno-2026-04", label: "nse-fno-2026-04" },
];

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
  const [costSchedule, setCostSchedule] = useState("auto");
  const [participation, setParticipation] = useState("5");
  const [contractMode, setContractMode] = useState(false);
  const [expiry, setExpiry] = useState("");
  const [lots, setLots] = useState(1);
  const [lotSize, setLotSize] = useState(75);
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
      // Contract mode sizes entries from lots × lot_size, so strategy.qty is omitted.
      const strategy: StrategySpec =
        strategyType === "ema_cross"
          ? contractMode
            ? { type: "ema_cross", fast, slow }
            : { type: "ema_cross", fast, slow, qty }
          : contractMode
            ? { type: "buy_and_hold" }
            : { type: "buy_and_hold", qty };
      const config: BacktestConfig = {
        initial_equity: initialEquity,
        slippage_bps: slippageBps,
        segment,
        cost_schedule: costSchedule,
      };
      if (participation.trim() !== "") {
        config.max_participation_pct = Number(participation);
      }
      if (contractMode) {
        config.contract = { expiry, lots, lot_size: lotSize };
      }
      const res = await api.backtest({ symbol, strategy, config });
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
          {contractMode ? null : (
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
          )}
          <label className="field">
            <span>Segment costs</span>
            <select value={segment} onChange={(e) => setSegment(e.target.value as Segment)}>
              <option value="futures">Futures</option>
              <option value="options">Options</option>
            </select>
          </label>
        </div>

        <label className="field">
          <span>Cost schedule</span>
          <select value={costSchedule} onChange={(e) => setCostSchedule(e.target.value)}>
            {COST_SCHEDULES.map((s) => (
              <option key={s.id} value={s.id}>
                {s.label}
              </option>
            ))}
          </select>
        </label>

        <div className="field-row">
          <label className="field">
            <span>Max participation (% of bar volume)</span>
            <input
              type="number"
              min={0.01}
              max={100}
              step={0.5}
              placeholder="unlimited"
              value={participation}
              onChange={(e) => setParticipation(e.target.value)}
            />
          </label>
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
        </div>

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

        <label className="check-toggle">
          <input
            type="checkbox"
            checked={contractMode}
            onChange={(e) => setContractMode(e.target.checked)}
          />
          <span>Contract mode (lot-sized F&amp;O contract with expiry settlement)</span>
        </label>

        {contractMode ? (
          <>
            <div className="field-row">
              <label className="field">
                <span>Expiry (IST session close)</span>
                <input
                  type="date"
                  required
                  value={expiry}
                  onChange={(e) => setExpiry(e.target.value)}
                />
              </label>
              <label className="field">
                <span>Lots</span>
                <input
                  type="number"
                  min={1}
                  step={1}
                  value={lots}
                  onChange={(e) => setLots(Number(e.target.value))}
                />
              </label>
              <label className="field">
                <span>Lot size</span>
                <input
                  type="number"
                  min={1}
                  step={1}
                  value={lotSize}
                  onChange={(e) => setLotSize(Number(e.target.value))}
                />
              </label>
            </div>
            <p className="hint">
              Open positions are settled at the expiry session close. Lot-size revisions
              keyed by date are available through the API (<code>config.contract.lot_changes</code>).
            </p>
          </>
        ) : null}

        {error ? <div className="alert error">{error}</div> : null}

        <button className="btn primary block" type="submit" disabled={busy}>
          {busy ? "Running…" : "Run backtest"}
        </button>
        <p className="hint">
          Decisions on bar close execute at the next bar's open. Every fill is charged the
          effective-dated Indian F&amp;O cost model (brokerage, STT, exchange txn, stamp duty,
          SEBI, GST) plus adverse slippage, and is capped at the participation limit — larger
          orders fill across later bars. Paper-only — no orders are placed.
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
  const contract = run.report.contract ?? null;
  const size = contract
    ? `lots ${contract.lots} × ${contract.lot_size}`
    : run.config.contract
      ? `lots ${run.config.contract.lots ?? 1} × ${run.config.contract.lot_size ?? 0}`
      : `qty ${run.strategy.qty ?? 0}`;
  const version = run.report.version ? ` · ${run.report.version}` : "";
  return `${run.symbol ?? "inline bars"} · ${strat} · ${size} · ${run.bars} bars · ${
    run.config.segment ?? "options"
  }${version} · run ${run.id} · ${fmtDateTime(run.created_at)}`;
}
