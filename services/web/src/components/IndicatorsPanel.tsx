import { useEffect, useMemo, useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { fmtNum } from "../format";
import type {
  IndicatorSeries,
  IndicatorsResponse,
  IndicatorSpec,
  IndicatorType,
  SymbolInfo,
} from "../types";

interface Props {
  symbols: SymbolInfo[];
  enabled: boolean;
  onGoToData: () => void;
}

type IndKey = IndicatorType;

interface IndConfig {
  enabled: boolean;
  period: number;
  stddev: number;
  fast: number;
  slow: number;
  signal: number;
}

const ORDER: IndKey[] = ["sma", "ema", "rsi", "atr", "bollinger", "macd", "vwap"];

const LABELS: Record<IndKey, string> = {
  sma: "SMA",
  ema: "EMA",
  rsi: "RSI",
  atr: "ATR",
  bollinger: "Bollinger",
  macd: "MACD",
  vwap: "VWAP",
};

const DEFAULTS: Record<IndKey, IndConfig> = {
  sma: { enabled: true, period: 20, stddev: 2, fast: 12, slow: 26, signal: 9 },
  ema: { enabled: true, period: 50, stddev: 2, fast: 12, slow: 26, signal: 9 },
  rsi: { enabled: true, period: 14, stddev: 2, fast: 12, slow: 26, signal: 9 },
  atr: { enabled: false, period: 14, stddev: 2, fast: 12, slow: 26, signal: 9 },
  bollinger: { enabled: false, period: 20, stddev: 2, fast: 12, slow: 26, signal: 9 },
  macd: { enabled: false, period: 20, stddev: 2, fast: 12, slow: 26, signal: 9 },
  vwap: { enabled: true, period: 20, stddev: 2, fast: 12, slow: 26, signal: 9 },
};

function specFor(key: IndKey, cfg: IndConfig): IndicatorSpec {
  switch (key) {
    case "sma":
    case "ema":
    case "rsi":
    case "atr":
      return { type: key, period: cfg.period };
    case "bollinger":
      return { type: "bollinger", period: cfg.period, stddev: cfg.stddev };
    case "macd":
      return { type: "macd", fast: cfg.fast, slow: cfg.slow, signal: cfg.signal };
    case "vwap":
      return { type: "vwap" };
  }
}

function validateConfig(key: IndKey, cfg: IndConfig): string | null {
  const inRange = (v: number) => Number.isInteger(v) && v >= 1 && v <= 500;
  if (key === "vwap") return null;
  if (key === "macd") {
    if (!inRange(cfg.fast) || !inRange(cfg.slow) || !inRange(cfg.signal)) {
      return "MACD fast/slow/signal must be integers within 1..=500";
    }
    if (cfg.slow <= cfg.fast) return "MACD slow must be greater than fast";
    return null;
  }
  if (!inRange(cfg.period)) return `${LABELS[key]} period must be an integer within 1..=500`;
  if (key === "bollinger" && !(Number.isFinite(cfg.stddev) && cfg.stddev > 0 && cfg.stddev <= 10)) {
    return "Bollinger stddev must be within (0, 10]";
  }
  return null;
}

function seriesTitle(s: IndicatorSeries): string {
  const p = s.params;
  switch (s.type) {
    case "sma":
    case "ema":
    case "rsi":
    case "atr":
      return `${s.type.toUpperCase()}(${p.period})`;
    case "bollinger":
      return `Bollinger(${p.period}, ${p.stddev}σ)`;
    case "macd":
      return `MACD(${p.fast}, ${p.slow}, ${p.signal})`;
    case "vwap":
      return "VWAP";
  }
}

function fmtVal(v: number | null): string {
  return v === null ? "—" : fmtNum(v, 2);
}

const CHART_W = 600;
const CHART_H = 110;
const PAD_T = 10;
const PAD_B = 10;
const PAD_X = 4;

/** Small multi-line SVG sparkline aligned with bar index; nulls break the line. */
function SeriesChart({ series }: { series: IndicatorSeries }) {
  const geom = useMemo(() => {
    let min = Infinity;
    let max = -Infinity;
    let n = 0;
    for (const line of series.lines) {
      n = Math.max(n, line.values.length);
      for (const v of line.values) {
        if (v === null) continue;
        if (v < min) min = v;
        if (v > max) max = v;
      }
    }
    if (n < 2 || min === Infinity) return null;
    if (min === max) {
      min -= 1;
      max += 1;
    }
    const x = (i: number) => PAD_X + (i / (n - 1)) * (CHART_W - 2 * PAD_X);
    const y = (v: number) => PAD_T + (1 - (v - min) / (max - min)) * (CHART_H - PAD_T - PAD_B);
    const paths = series.lines.map((line) => {
      let d = "";
      let pen = false;
      line.values.forEach((v, i) => {
        if (v === null) {
          pen = false;
          return;
        }
        d += `${pen ? "L" : "M"}${x(i).toFixed(1)},${y(v).toFixed(1)} `;
        pen = true;
      });
      return d.trim();
    });
    return { paths, yMax: y(max), yMin: y(min), max, min };
  }, [series]);

  if (!geom) {
    return <div className="chart-empty">Not enough defined points to draw a chart.</div>;
  }

  return (
    <svg
      className="ind-chart"
      viewBox={`0 0 ${CHART_W} ${CHART_H}`}
      role="img"
      aria-label={`${series.type} series`}
    >
      <line x1={PAD_X} x2={CHART_W - PAD_X} y1={geom.yMax} y2={geom.yMax} className="chart-grid" />
      <line x1={PAD_X} x2={CHART_W - PAD_X} y1={geom.yMin} y2={geom.yMin} className="chart-grid" />
      {geom.paths.map((d, i) => (
        <path key={i} d={d} className={`ind-line-${i}`} />
      ))}
      <text x={PAD_X} y={PAD_T - 1} className="chart-label">
        {fmtNum(geom.max, 2)}
      </text>
      <text x={PAD_X} y={CHART_H - 1} className="chart-label">
        {fmtNum(geom.min, 2)}
      </text>
    </svg>
  );
}

interface Outcome {
  resp: IndicatorsResponse;
}

export function IndicatorsPanel({ symbols, enabled, onGoToData }: Props) {
  const [symbol, setSymbol] = useState("");
  const [sel, setSel] = useState<Record<IndKey, IndConfig>>(DEFAULTS);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [outcome, setOutcome] = useState<Outcome | null>(null);

  useEffect(() => {
    if (symbols.length === 0) return;
    if (!symbol || !symbols.some((s) => s.symbol === symbol)) {
      setSymbol(symbols[0].symbol);
    }
  }, [symbols, symbol]);

  function update(key: IndKey, patch: Partial<IndConfig>) {
    setSel((prev) => ({ ...prev, [key]: { ...prev[key], ...patch } }));
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    const specs: IndicatorSpec[] = [];
    for (const key of ORDER) {
      const cfg = sel[key];
      if (!cfg.enabled) continue;
      const problem = validateConfig(key, cfg);
      if (problem) {
        setError(problem);
        return;
      }
      specs.push(specFor(key, cfg));
    }
    if (specs.length === 0) {
      setError("Select at least one indicator.");
      return;
    }
    setBusy(true);
    try {
      const resp = await api.indicators(symbol, specs);
      setOutcome({ resp });
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  if (symbols.length === 0) {
    return (
      <section className="panel">
        <h2 className="panel-title">Indicators</h2>
        <div className="empty-state">
          <p>
            No bars are stored yet. Import a CSV of OHLCV bars first — indicators are
            computed in the Rust engine and aligned 1:1 with those bars.
          </p>
          <button className="btn primary" type="button" onClick={onGoToData}>
            Import bars
          </button>
        </div>
      </section>
    );
  }

  const rep = outcome?.resp.report;

  return (
    <div className="two-col">
      <section className="panel">
        <h2 className="panel-title">Indicator workbench</h2>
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

          <div className="ind-list">
            {ORDER.map((key) => {
              const cfg = sel[key];
              return (
                <div key={key} className={`ind-item ${cfg.enabled ? "on" : ""}`}>
                  <label className="ind-check">
                    <input
                      type="checkbox"
                      checked={cfg.enabled}
                      onChange={(e) => update(key, { enabled: e.target.checked })}
                    />
                    <span>{LABELS[key]}</span>
                  </label>
                  <div className="ind-params">
                    {key === "vwap" ? (
                      <span className="ind-fixed">cumulative from first bar</span>
                    ) : key === "macd" ? (
                      <>
                        <label>
                          fast
                          <input
                            type="number"
                            min={1}
                            max={500}
                            step={1}
                            value={cfg.fast}
                            onChange={(e) => update(key, { fast: Number(e.target.value) })}
                          />
                        </label>
                        <label>
                          slow
                          <input
                            type="number"
                            min={1}
                            max={500}
                            step={1}
                            value={cfg.slow}
                            onChange={(e) => update(key, { slow: Number(e.target.value) })}
                          />
                        </label>
                        <label>
                          signal
                          <input
                            type="number"
                            min={1}
                            max={500}
                            step={1}
                            value={cfg.signal}
                            onChange={(e) => update(key, { signal: Number(e.target.value) })}
                          />
                        </label>
                      </>
                    ) : (
                      <>
                        <label>
                          period
                          <input
                            type="number"
                            min={1}
                            max={500}
                            step={1}
                            value={cfg.period}
                            onChange={(e) => update(key, { period: Number(e.target.value) })}
                          />
                        </label>
                        {key === "bollinger" ? (
                          <label>
                            stddev
                            <input
                              type="number"
                              min={0.1}
                              max={10}
                              step={0.1}
                              value={cfg.stddev}
                              onChange={(e) => update(key, { stddev: Number(e.target.value) })}
                            />
                          </label>
                        ) : null}
                      </>
                    )}
                  </div>
                </div>
              );
            })}
          </div>

          {!enabled ? (
            <div className="alert error">
              Indicators engine is offline — start the Go API with <code>ENGINE_BIN</code> set.
            </div>
          ) : null}
          {error ? <div className="alert error">{error}</div> : null}

          <button className="btn primary block" type="submit" disabled={busy || !enabled}>
            {busy ? "Computing…" : "Compute indicators"}
          </button>
          <p className="hint">
            Deterministic definitions (<code>indicators-v1</code>), golden-tested against an
            independent reference. EMA, RSI and ATR use Wilder-style smoothing as documented
            in the engine; VWAP accumulates over all bars in the request, so scope stored
            data to a single session. Analytics only — no orders are placed.
          </p>
        </form>
      </section>

      <div className="stack">
        {!outcome || !rep ? (
          <section className="panel">
            <div className="empty-state">
              <p className="empty-title">Indicator series appear here</p>
              <p>
                Pick a stored symbol and the indicators you want. Each series comes back
                aligned with the bars, with its latest value and a small hand-rolled SVG
                chart you can eyeball against the price action.
              </p>
            </div>
          </section>
        ) : (
          <>
            <section className="panel">
              <div className="panel-head">
                <h2 className="panel-title">Results · {outcome.resp.symbol || "inline"}</h2>
                <div className="badge-row">
                  <span className="pill">{rep.version}</span>
                  <span className="pill">{rep.bars} bars</span>
                  <span className="pill">{rep.series.length} series</span>
                </div>
              </div>
              <p className="panel-sub">
                Leading positions where an indicator is not yet defined are shown as —.
              </p>
            </section>
            {rep.series.map((s, i) => (
              <section className="panel" key={`${s.type}-${i}`}>
                <div className="ind-head">
                  <span className="ind-title">{seriesTitle(s)}</span>
                  {s.lines.length === 1 ? (
                    <span className="ind-latest">{fmtVal(s.lines[0].latest)}</span>
                  ) : null}
                </div>
                <SeriesChart series={s} />
                <div className="ind-legend">
                  {s.lines.map((l, li) => (
                    <span key={l.name} className={`ind-legend-${li}`}>
                      <i className="ind-swatch" />
                      {l.name} · <span className="mono">{fmtVal(l.latest)}</span>
                    </span>
                  ))}
                </div>
              </section>
            ))}
          </>
        )}
      </div>
    </div>
  );
}
