import { useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { fmtNum, fmtPct, fmtSigned } from "../format";
import type {
  LegGreeks,
  PayoffLeg,
  PayoffLegAction,
  PayoffOptionType,
  PayoffResponse,
  PayoffSpec,
} from "../types";
import { PayoffChart } from "./PayoffChart";

interface Props {
  enabled: boolean;
}

interface LegDraft {
  action: PayoffLegAction;
  type: PayoffOptionType;
  strike: string;
  premium: string;
  qty: string;
  iv: string;
}

type PresetId = "long_call" | "bull_call_spread" | "short_straddle" | "iron_condor" | "long_put";

const PRESETS: { id: PresetId; label: string }[] = [
  { id: "long_call", label: "Long call" },
  { id: "bull_call_spread", label: "Bull call spread" },
  { id: "short_straddle", label: "Short straddle" },
  { id: "iron_condor", label: "Iron condor" },
  { id: "long_put", label: "Long put" },
];

function draft(
  action: PayoffLegAction,
  type: PayoffOptionType,
  strike: number,
  premium: number,
  qty: number,
  iv: string,
): LegDraft {
  return { action, type, strike: String(strike), premium: String(premium), qty: String(qty), iv };
}

// Preset legs around the given spot with illustrative premiums (≈ 1–1.2 % of spot
// for ATM options) — placeholders for exploration, not market quotes.
export function presetLegs(id: PresetId, spot: number): LegDraft[] {
  const tick = spot >= 5000 ? 50 : spot >= 500 ? 10 : spot >= 50 ? 1 : 0.5;
  const atm = Math.max(tick, Math.round(spot / tick) * tick);
  const r2 = (v: number) => Math.round(v * 100) / 100;
  const qty = 75;
  const iv = "0.15";
  switch (id) {
    case "long_call":
      return [draft("buy", "call", atm, r2(spot * 0.012), qty, iv)];
    case "bull_call_spread":
      return [
        draft("buy", "call", atm, r2(spot * 0.012), qty, iv),
        draft("sell", "call", atm + 2 * tick, r2(spot * 0.006), qty, iv),
      ];
    case "short_straddle":
      return [
        draft("sell", "call", atm, r2(spot * 0.009), qty, iv),
        draft("sell", "put", atm, r2(spot * 0.008), qty, iv),
      ];
    case "iron_condor":
      return [
        draft("buy", "put", atm - 4 * tick, r2(spot * 0.003), qty, iv),
        draft("sell", "put", atm - 2 * tick, r2(spot * 0.006), qty, iv),
        draft("sell", "call", atm + 2 * tick, r2(spot * 0.006), qty, iv),
        draft("buy", "call", atm + 4 * tick, r2(spot * 0.003), qty, iv),
      ];
    case "long_put":
      return [draft("buy", "put", atm, r2(spot * 0.011), qty, iv)];
  }
}

export function parseLegDrafts(drafts: LegDraft[]): PayoffLeg[] | null {
  const out: PayoffLeg[] = [];
  for (const d of drafts) {
    const strike = Number(d.strike);
    const premium = Number(d.premium);
    const qty = Number(d.qty);
    if (!Number.isFinite(strike) || strike <= 0) return null;
    if (!Number.isFinite(premium) || premium < 0) return null;
    if (!Number.isFinite(qty) || qty <= 0) return null;
    const leg: PayoffLeg = { action: d.action, type: d.type, strike, premium, qty };
    if (d.iv.trim() !== "") {
      const iv = Number(d.iv);
      if (!Number.isFinite(iv) || iv < 0.0001 || iv > 5) return null;
      leg.iv = iv;
    }
    out.push(leg);
  }
  return out;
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

interface Outcome {
  resp: PayoffResponse;
  legCount: number;
}

export function PayoffPanel({ enabled }: Props) {
  const [spotText, setSpotText] = useState("100");
  const [legs, setLegs] = useState<LegDraft[]>(() => presetLegs("long_call", 100));
  const [daysToExpiry, setDaysToExpiry] = useState("5");
  const [daysPassed, setDaysPassed] = useState("0");
  const [ivShift, setIvShift] = useState("10");
  const [rangePct, setRangePct] = useState("10");
  const [steps, setSteps] = useState("21");
  const [ratePct, setRatePct] = useState("6.5");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [outcome, setOutcome] = useState<Outcome | null>(null);

  function updateLeg(i: number, patch: Partial<LegDraft>) {
    setLegs((prev) => prev.map((l, idx) => (idx === i ? { ...l, ...patch } : l)));
  }

  function applyPreset(id: PresetId) {
    const parsed = Number(spotText);
    const spot = Number.isFinite(parsed) && parsed > 0 ? parsed : 100;
    setLegs(presetLegs(id, spot));
    setError(null);
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    const spot = Number(spotText);
    if (!Number.isFinite(spot) || spot <= 0) {
      setError("Spot must be a positive number.");
      return;
    }
    if (legs.length === 0 || legs.length > 8) {
      setError("Add between 1 and 8 option legs.");
      return;
    }
    const parsedLegs = parseLegDrafts(legs);
    if (!parsedLegs) {
      setError("Each leg needs strike > 0, premium ≥ 0, qty > 0 and, if given, IV within 0.0001–5.");
      return;
    }
    const dte = daysToExpiry.trim() === "" ? NaN : Number(daysToExpiry);
    if (daysToExpiry.trim() !== "" && (!Number.isFinite(dte) || dte <= 0)) {
      setError("Days to expiry must be a positive number (leave blank for expiry-only).");
      return;
    }
    const passed = Number(daysPassed);
    if (!Number.isFinite(passed) || passed < 0 || (Number.isFinite(dte) && passed > dte)) {
      setError("Days passed must be within 0..days_to_expiry.");
      return;
    }

    const spec: PayoffSpec = {
      spot,
      legs: parsedLegs,
      price_range_pct: Number(rangePct) || 10,
      price_steps: Math.round(Number(steps)) || 21,
      iv_shift_pct: Number.isFinite(Number(ivShift)) ? Number(ivShift) : 10,
      rate: (Number.isFinite(Number(ratePct)) ? Number(ratePct) : 6.5) / 100,
    };
    if (Number.isFinite(dte)) {
      spec.days_to_expiry = dte;
      spec.days_passed = passed;
    }

    setBusy(true);
    try {
      const resp = await api.payoff(spec);
      setOutcome({ resp, legCount: parsedLegs.length });
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  const rep = outcome?.resp.report;
  const greeks = rep?.greeks ?? null;
  const scen = rep?.scenarios ?? null;

  return (
    <div className="two-col">
      <section className="panel">
        <h2 className="panel-title">Option payoff</h2>
        <form className="form" onSubmit={handleSubmit}>
          <div className="field-row">
            <label className="field">
              <span>Spot</span>
              <input
                type="number"
                min={0.01}
                step={0.5}
                value={spotText}
                onChange={(e) => setSpotText(e.target.value)}
              />
            </label>
            <div className="field">
              <span>Preset (uses current spot)</span>
              <div className="preset-row">
                {PRESETS.map((p) => (
                  <button
                    key={p.id}
                    type="button"
                    className="btn small ghost"
                    onClick={() => applyPreset(p.id)}
                  >
                    {p.label}
                  </button>
                ))}
              </div>
            </div>
          </div>

          <div className="leg-list">
            {legs.map((leg, i) => (
              <div className="leg-card" key={i}>
                <div className="leg-head">
                  <span className="leg-index">Leg {i + 1}</span>
                  <button
                    type="button"
                    className="btn small ghost"
                    disabled={legs.length <= 1}
                    onClick={() => setLegs((prev) => prev.filter((_, idx) => idx !== i))}
                  >
                    Remove
                  </button>
                </div>
                <div className="leg-grid">
                  <label className="field">
                    <span>Side</span>
                    <select
                      value={leg.action}
                      onChange={(e) =>
                        updateLeg(i, { action: e.target.value as PayoffLegAction })
                      }
                    >
                      <option value="buy">Buy</option>
                      <option value="sell">Sell</option>
                    </select>
                  </label>
                  <label className="field">
                    <span>Type</span>
                    <select
                      value={leg.type}
                      onChange={(e) =>
                        updateLeg(i, { type: e.target.value as PayoffOptionType })
                      }
                    >
                      <option value="call">CE (call)</option>
                      <option value="put">PE (put)</option>
                    </select>
                  </label>
                  <label className="field">
                    <span>Strike</span>
                    <input
                      type="number"
                      min={0.01}
                      step={0.5}
                      value={leg.strike}
                      onChange={(e) => updateLeg(i, { strike: e.target.value })}
                    />
                  </label>
                  <label className="field">
                    <span>Premium</span>
                    <input
                      type="number"
                      min={0}
                      step={0.05}
                      value={leg.premium}
                      onChange={(e) => updateLeg(i, { premium: e.target.value })}
                    />
                  </label>
                  <label className="field">
                    <span>Qty</span>
                    <input
                      type="number"
                      min={1}
                      step={1}
                      value={leg.qty}
                      onChange={(e) => updateLeg(i, { qty: e.target.value })}
                    />
                  </label>
                  <label className="field">
                    <span>IV (optional)</span>
                    <input
                      type="number"
                      min={0.0001}
                      max={5}
                      step={0.01}
                      value={leg.iv}
                      placeholder="e.g. 0.15"
                      onChange={(e) => updateLeg(i, { iv: e.target.value })}
                    />
                  </label>
                </div>
              </div>
            ))}
            <button
              type="button"
              className="btn small ghost"
              disabled={legs.length >= 8}
              onClick={() =>
                setLegs((prev) => [
                  ...prev,
                  { action: "buy", type: "call", strike: spotText, premium: "0", qty: "75", iv: "0.15" },
                ])
              }
            >
              + Add leg{legs.length >= 8 ? " (max 8)" : ""}
            </button>
          </div>

          <div className="field-row">
            <label className="field">
              <span>Days to expiry (blank = expiry-only)</span>
              <input
                type="number"
                min={0.01}
                step={1}
                value={daysToExpiry}
                onChange={(e) => setDaysToExpiry(e.target.value)}
              />
            </label>
            <label className="field">
              <span>Days passed</span>
              <input
                type="number"
                min={0}
                step={1}
                value={daysPassed}
                onChange={(e) => setDaysPassed(e.target.value)}
              />
            </label>
          </div>

          <div className="field-row">
            <label className="field">
              <span>IV shock ± %</span>
              <input
                type="number"
                min={0}
                max={100}
                step={1}
                value={ivShift}
                onChange={(e) => setIvShift(e.target.value)}
              />
            </label>
            <label className="field">
              <span>Price range ± %</span>
              <input
                type="number"
                min={0.5}
                max={50}
                step={0.5}
                value={rangePct}
                onChange={(e) => setRangePct(e.target.value)}
              />
            </label>
          </div>

          <div className="field-row">
            <label className="field">
              <span>Price steps</span>
              <input
                type="number"
                min={3}
                max={101}
                step={2}
                value={steps}
                onChange={(e) => setSteps(e.target.value)}
              />
            </label>
            <label className="field">
              <span>Risk-free rate %</span>
              <input
                type="number"
                min={0}
                max={25}
                step={0.25}
                value={ratePct}
                onChange={(e) => setRatePct(e.target.value)}
              />
            </label>
          </div>

          {!enabled ? (
            <div className="alert error">
              Payoff engine is offline — start the Go API with <code>ENGINE_BIN</code> set.
            </div>
          ) : null}
          {error ? <div className="alert error">{error}</div> : null}

          <button className="btn primary block" type="submit" disabled={busy}>
            {busy ? "Analysing…" : "Analyse payoff"}
          </button>
          <p className="hint">
            Deterministic expiry payoff (<code>payoff-v1</code>): net premium, max profit/loss
            with unboundedness, breakevens, and — when days to expiry and every leg&apos;s IV
            are given — Black–Scholes–Merton Greeks and a spot × IV scenario matrix.
            Premiums are illustrative placeholders; costs and early exercise are excluded.
          </p>
        </form>
      </section>

      <div className="stack">
        {!outcome || !rep ? (
          <section className="panel">
            <div className="empty-state">
              <p className="empty-title">Payoff curve appears here</p>
              <p>
                Build a leg list (or pick a preset), then analyse: you get the expiry P&amp;L
                curve across the price grid, breakevens, bounded or unbounded max profit and
                loss, optional BSM Greeks and a spot × IV stress grid. Research analytics
                only — no orders are placed.
              </p>
            </div>
          </section>
        ) : (
          <>
            <section className="panel">
              <div className="panel-head">
                <h2 className="panel-title">Payoff summary</h2>
                <div className="badge-row">
                  {rep.unbounded_profit ? <span className="badge warn">unbounded upside</span> : null}
                  {rep.unbounded_loss ? <span className="badge warn">unbounded loss</span> : null}
                  <span className="pill">
                    {rep.version} · spot {fmtNum(rep.spot, 2)} · {outcome.legCount} leg
                    {outcome.legCount === 1 ? "" : "s"}
                  </span>
                </div>
              </div>
              <div className="stat-grid">
                <Stat
                  label="Net premium"
                  value={`${rep.net_premium >= 0 ? "Debit" : "Credit"} ${fmtNum(Math.abs(rep.net_premium), 2)}`}
                  sub="paid (+) or received (−)"
                />
                <Stat
                  label="Max profit"
                  value={rep.max_profit == null ? "Unbounded" : fmtSigned(rep.max_profit, 2)}
                  tone={rep.max_profit == null || rep.max_profit >= 0 ? "up" : "down"}
                  sub="at expiry, before costs"
                />
                <Stat
                  label="Max loss"
                  value={rep.max_loss == null ? "Unbounded" : fmtSigned(rep.max_loss, 2)}
                  tone="down"
                  sub="at expiry, before costs"
                />
              </div>
              <div className="pb-block">
                <div className="pb-label">Breakevens at expiry</div>
                {rep.breakevens.length > 0 ? (
                  <div className="chips">
                    {rep.breakevens.map((be, i) => (
                      <span key={i} className="chip mono">
                        {fmtNum(be, 2)}
                      </span>
                    ))}
                  </div>
                ) : (
                  <div className="mono rationale">none</div>
                )}
              </div>
              <PayoffChart points={rep.expiry} breakevens={rep.breakevens} spot={rep.spot} />
            </section>

            {greeks ? (
              <section className="panel">
                <div className="panel-head">
                  <h2 className="panel-title">Greeks (BSM)</h2>
                  <span className="panel-sub slim">
                    position-weighted · T ={" "}
                    {scen ? fmtPct(scen.time_to_expiry_years * 365, 1) : "—"} days ·{" "}
                    {scen ? `${scen.days_passed} day${scen.days_passed === 1 ? "" : "s"} passed` : ""}
                  </span>
                </div>
                <div className="stat-grid">
                  <Stat label="Net delta" value={fmtSigned(greeks.net.delta, 3)} />
                  <Stat label="Net gamma" value={fmtSigned(greeks.net.gamma, 4)} />
                  <Stat
                    label="Net vega / vol pt"
                    value={fmtSigned(greeks.net.vega / 100, 2)}
                  />
                  <Stat
                    label="Net theta / day"
                    value={fmtSigned(greeks.net.theta / 365, 2)}
                    tone={greeks.net.theta <= 0 ? "down" : "up"}
                  />
                  <Stat label="Net rho" value={fmtSigned(greeks.net.rho, 2)} />
                </div>
                <div className="table-wrap">
                  <table className="data-table">
                    <thead>
                      <tr>
                        <th>Side</th>
                        <th>Type</th>
                        <th className="num">Strike</th>
                        <th className="num">Qty</th>
                        <th className="num">IV</th>
                        <th className="num">Price</th>
                        <th className="num">Delta</th>
                        <th className="num">Gamma</th>
                        <th className="num">Vega</th>
                        <th className="num">Theta</th>
                        <th className="num">Rho</th>
                      </tr>
                    </thead>
                    <tbody>
                      {greeks.legs.map((g: LegGreeks, i) => (
                        <tr key={i}>
                          <td className={g.action === "buy" ? "pos" : "neg"}>{g.action}</td>
                          <td>{g.type === "call" ? "CE" : "PE"}</td>
                          <td className="num">{fmtNum(g.strike, 2)}</td>
                          <td className="num">{fmtNum(g.qty, 0)}</td>
                          <td className="num">{fmtPct(g.iv * 100, 1)}</td>
                          <td className="num">{fmtNum(g.price, 2)}</td>
                          <td className="num">{fmtSigned(g.delta, 3)}</td>
                          <td className="num">{fmtNum(g.gamma, 4)}</td>
                          <td className="num">{fmtNum(g.vega, 2)}</td>
                          <td className="num">{fmtNum(g.theta, 2)}</td>
                          <td className="num">{fmtNum(g.rho, 2)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                  <div className="table-foot muted">
                    Per-leg values are per unit at the current spot; aggregates are signed and
                    scaled by qty (sell legs are negative). Vega per 1.00 of vol, theta per
                    year, rho per 1.00 of rate in the table; stat cards show per vol point and
                    per calendar day.
                  </div>
                </div>
              </section>
            ) : null}

            {scen ? (
              <section className="panel">
                <div className="panel-head">
                  <h2 className="panel-title">Scenario P&amp;L</h2>
                  <span className="panel-sub slim">
                    BSM mark-to-market − net premium · rows = spot · columns = IV shock
                  </span>
                </div>
                <div className="table-wrap">
                  <table className="data-table">
                    <thead>
                      <tr>
                        <th className="num">Spot</th>
                        {scen.iv_shifts_pct.map((shift) => (
                          <th key={shift} className="num">
                            IV {shift > 0 ? "+" : ""}
                            {shift}%
                          </th>
                        ))}
                      </tr>
                    </thead>
                    <tbody>
                      {scen.spots.map((s, r) => (
                        <tr key={r}>
                          <td className="num strong">{fmtNum(s, 2)}</td>
                          {scen.pnl[r].map((pnl, c) => (
                            <td
                              key={c}
                              className={`num ${scen.iv_shifts_pct[c] === 0 ? "col-base " : ""}${
                                pnl >= 0 ? "pos" : "neg"
                              }`}
                            >
                              {fmtSigned(pnl, 2)}
                            </td>
                          ))}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                  <div className="table-foot muted">
                    Each cell reprices every leg with Black–Scholes–Merton at the shocked spot
                    and IV (iv × (1 + shock)) with{" "}
                    {fmtPct(scen.time_to_expiry_years * 365, 1)} days left, minus the net
                    premium. The shaded column is the base IV scenario. Costs excluded.
                  </div>
                </div>
              </section>
            ) : null}

            <section className="panel">
              <h2 className="panel-title">Assumptions</h2>
              <ul className="evidence">
                {rep.assumptions.map((a, i) => (
                  <li key={i}>{a}</li>
                ))}
              </ul>
            </section>
          </>
        )}
      </div>
    </div>
  );
}
