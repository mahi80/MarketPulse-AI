import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { fmtDateTime, fmtNum, fmtSigned, inr } from "../format";
import type { JournalDraft, JournalEntry, JournalSide, JournalStatus } from "../types";

interface FormState {
  symbol: string;
  side: JournalSide;
  status: JournalStatus;
  segment: string;
  strategy: string;
  confidence: string;
  entryPrice: string;
  stopLoss: string;
  target: string;
  qty: string;
  plannedRisk: string;
  exitPrice: string;
  exitReason: string;
  tags: string;
  thesis: string;
  riskPlan: string;
  review: string;
}

const EMPTY_FORM: FormState = {
  symbol: "",
  side: "long",
  status: "planned",
  segment: "",
  strategy: "",
  confidence: "3",
  entryPrice: "",
  stopLoss: "",
  target: "",
  qty: "",
  plannedRisk: "",
  exitPrice: "",
  exitReason: "",
  tags: "",
  thesis: "",
  riskPlan: "",
  review: "",
};

const SEGMENTS = [
  { value: "", label: "— unspecified —" },
  { value: "options", label: "Options" },
  { value: "futures", label: "Futures" },
  { value: "equity", label: "Equity" },
];

function str(v: number | string | undefined | null): string {
  return v == null ? "" : String(v);
}

function formFromEntry(e: JournalEntry): FormState {
  return {
    symbol: e.symbol,
    side: e.side,
    status: e.status,
    segment: e.segment ?? "",
    strategy: e.strategy ?? "",
    confidence: str(e.confidence),
    entryPrice: str(e.entry_price),
    stopLoss: str(e.stop_loss),
    target: str(e.target),
    qty: str(e.qty),
    plannedRisk: str(e.planned_risk),
    exitPrice: str(e.exit_price),
    exitReason: e.exit_reason ?? "",
    tags: (e.tags ?? []).join(", "),
    thesis: e.thesis,
    riskPlan: e.risk_plan ?? "",
    review: e.review ?? "",
  };
}

/** undefined = blank, null = unparseable number */
function optNum(text: string): number | undefined | null {
  const t = text.trim();
  if (t === "") return undefined;
  const n = Number(t);
  return Number.isFinite(n) ? n : null;
}

function inrSigned(v: number): string {
  if (v < 0) return `-${inr(Math.abs(v))}`;
  return `${v > 0 ? "+" : ""}${inr(v)}`;
}

function statusTone(s: JournalStatus): string {
  if (s === "open") return "accent";
  if (s === "closed") return "up";
  return "muted";
}

interface SummaryStats {
  total: number;
  open: number;
  planned: number;
  closed: number;
  wins: number;
  losses: number;
  realized: number;
  avgR: number | null;
  winRate: number | null;
}

function summarize(entries: JournalEntry[]): SummaryStats {
  const out: SummaryStats = {
    total: entries.length,
    open: 0,
    planned: 0,
    closed: 0,
    wins: 0,
    losses: 0,
    realized: 0,
    avgR: null,
    winRate: null,
  };
  let rSum = 0;
  let rCount = 0;
  for (const e of entries) {
    if (e.status === "closed") {
      out.closed++;
      if (e.realized_pnl != null) {
        out.realized += e.realized_pnl;
        if (e.realized_pnl > 0) out.wins++;
        else if (e.realized_pnl < 0) out.losses++;
      }
      if (e.r_multiple != null) {
        rSum += e.r_multiple;
        rCount++;
      }
    } else if (e.status === "open") {
      out.open++;
    } else {
      out.planned++;
    }
  }
  if (out.wins + out.losses > 0) out.winRate = out.wins / (out.wins + out.losses);
  if (rCount > 0) out.avgR = rSum / rCount;
  return out;
}

export function JournalPanel() {
  const [entries, setEntries] = useState<JournalEntry[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [listError, setListError] = useState<string | null>(null);
  const [form, setForm] = useState<FormState>(EMPTY_FORM);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const refresh = useCallback(async () => {
    try {
      setEntries(await api.journalList());
      setListError(null);
    } catch (err) {
      setListError(errorMessage(err));
    } finally {
      setLoaded(true);
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  function set<K extends keyof FormState>(key: K, value: FormState[K]) {
    setForm((f) => ({ ...f, [key]: value }));
  }

  function resetForm() {
    setForm(EMPTY_FORM);
    setEditingId(null);
    setError(null);
  }

  function startEdit(entry: JournalEntry) {
    setEditingId(entry.id);
    setForm(formFromEntry(entry));
    setError(null);
  }

  async function handleDelete(entry: JournalEntry) {
    if (!window.confirm(`Delete the journal entry for ${entry.symbol}? This cannot be undone.`)) {
      return;
    }
    setListError(null);
    try {
      await api.journalDelete(entry.id);
      if (editingId === entry.id) resetForm();
      await refresh();
    } catch (err) {
      setListError(errorMessage(err));
    }
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setError(null);

    if (!form.symbol.trim()) {
      setError("Symbol is required.");
      return;
    }
    if (!form.thesis.trim()) {
      setError("Thesis is required — write down why this trade exists.");
      return;
    }

    const entryPrice = optNum(form.entryPrice);
    const stopLoss = optNum(form.stopLoss);
    const target = optNum(form.target);
    const qty = optNum(form.qty);
    const plannedRiskInput = optNum(form.plannedRisk);
    const exitPrice = optNum(form.exitPrice);

    const numeric: [string, number | undefined | null][] = [
      ["Entry price", entryPrice],
      ["Stop loss", stopLoss],
      ["Target", target],
      ["Qty", qty],
      ["Exit price", exitPrice],
    ];
    for (const [label, v] of numeric) {
      if (v === null) {
        setError(`${label} must be a number.`);
        return;
      }
      if (v !== undefined && v <= 0) {
        setError(`${label} must be > 0.`);
        return;
      }
    }
    if (plannedRiskInput === null) {
      setError("Planned risk must be a number.");
      return;
    }
    if (plannedRiskInput !== undefined && plannedRiskInput < 0) {
      setError("Planned risk must be ≥ 0.");
      return;
    }

    let confidence: number | undefined;
    if (form.confidence.trim() !== "") {
      const c = Number(form.confidence);
      if (!Number.isInteger(c) || c < 1 || c > 5) {
        setError("Confidence must be a whole number from 1 to 5.");
        return;
      }
      confidence = c;
    }

    if (form.status === "closed" && exitPrice === undefined) {
      setError("Closed trades need an exit price.");
      return;
    }

    // Blanks were normalised to undefined and bad numbers returned above.
    const np = {
      entry: entryPrice ?? undefined,
      stop: stopLoss ?? undefined,
      target: target ?? undefined,
      qty: qty ?? undefined,
      planned: plannedRiskInput ?? undefined,
      exit: exitPrice ?? undefined,
    };

    const tags = form.tags
      .split(/[\s,]+/)
      .map((t) => t.trim())
      .filter(Boolean);

    const draft: JournalDraft = {
      symbol: form.symbol.trim(),
      side: form.side,
      status: form.status,
      thesis: form.thesis.trim(),
      ...(form.segment ? { segment: form.segment } : {}),
      ...(form.strategy.trim() ? { strategy: form.strategy.trim() } : {}),
      ...(form.riskPlan.trim() ? { risk_plan: form.riskPlan.trim() } : {}),
      ...(form.review.trim() ? { review: form.review.trim() } : {}),
      ...(np.entry !== undefined ? { entry_price: np.entry } : {}),
      ...(np.stop !== undefined ? { stop_loss: np.stop } : {}),
      ...(np.target !== undefined ? { target: np.target } : {}),
      ...(np.qty !== undefined ? { qty: np.qty } : {}),
      ...(np.planned !== undefined ? { planned_risk: np.planned } : {}),
      ...(confidence !== undefined ? { confidence } : {}),
      ...(form.status === "closed" && np.exit !== undefined
        ? {
            exit_price: np.exit,
            ...(form.exitReason.trim() ? { exit_reason: form.exitReason.trim() } : {}),
          }
        : {}),
      ...(tags.length ? { tags } : {}),
    };

    setBusy(true);
    try {
      if (editingId) {
        await api.journalUpdate(editingId, draft);
      } else {
        await api.journalCreate(draft);
      }
      await refresh();
      resetForm();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  // Live preview of the server-derived planned risk.
  const eNum = optNum(form.entryPrice);
  const sNum = optNum(form.stopLoss);
  const qNum = optNum(form.qty);
  const autoRisk =
    typeof eNum === "number" && typeof sNum === "number" && typeof qNum === "number" && eNum > 0 && sNum > 0 && qNum > 0
      ? Math.abs(eNum - sNum) * qNum
      : null;

  const stats = summarize(entries);

  return (
    <div className="two-col">
      <section className="panel">
        <h2 className="panel-title">{editingId ? "Edit journal entry" : "New journal entry"}</h2>
        <form className="form" onSubmit={handleSubmit}>
          <div className="field-row">
            <label className="field">
              <span>Symbol</span>
              <input
                type="text"
                placeholder="NIFTY"
                value={form.symbol}
                onChange={(e) => set("symbol", e.target.value)}
              />
            </label>
            <label className="field">
              <span>Side</span>
              <select
                value={form.side}
                onChange={(e) => set("side", e.target.value as JournalSide)}
              >
                <option value="long">Long</option>
                <option value="short">Short</option>
              </select>
            </label>
          </div>

          <div className="field-row">
            <label className="field">
              <span>Status</span>
              <select
                value={form.status}
                onChange={(e) => set("status", e.target.value as JournalStatus)}
              >
                <option value="planned">Planned</option>
                <option value="open">Open</option>
                <option value="closed">Closed</option>
              </select>
            </label>
            <label className="field">
              <span>Segment</span>
              <select value={form.segment} onChange={(e) => set("segment", e.target.value)}>
                {SEGMENTS.map((s) => (
                  <option key={s.value} value={s.value}>
                    {s.label}
                  </option>
                ))}
              </select>
            </label>
          </div>

          <div className="field-row">
            <label className="field">
              <span>Strategy / playbook</span>
              <input
                type="text"
                placeholder="ORB breakout"
                value={form.strategy}
                onChange={(e) => set("strategy", e.target.value)}
              />
            </label>
            <label className="field">
              <span>Confidence (1–5)</span>
              <input
                type="number"
                min={1}
                max={5}
                step={1}
                value={form.confidence}
                onChange={(e) => set("confidence", e.target.value)}
              />
            </label>
          </div>

          <div className="field-row">
            <label className="field">
              <span>Entry price</span>
              <input
                type="number"
                step="any"
                placeholder="23500"
                value={form.entryPrice}
                onChange={(e) => set("entryPrice", e.target.value)}
              />
            </label>
            <label className="field">
              <span>Stop loss</span>
              <input
                type="number"
                step="any"
                placeholder="23460"
                value={form.stopLoss}
                onChange={(e) => set("stopLoss", e.target.value)}
              />
            </label>
            <label className="field">
              <span>Target</span>
              <input
                type="number"
                step="any"
                placeholder="23620"
                value={form.target}
                onChange={(e) => set("target", e.target.value)}
              />
            </label>
          </div>

          <div className="field-row">
            <label className="field">
              <span>Qty</span>
              <input
                type="number"
                step="any"
                placeholder="75"
                value={form.qty}
                onChange={(e) => set("qty", e.target.value)}
              />
            </label>
            <label className="field">
              <span>Planned risk (₹)</span>
              <input
                type="number"
                step="any"
                placeholder={autoRisk != null ? fmtNum(autoRisk) : "auto from stop"}
                value={form.plannedRisk}
                onChange={(e) => set("plannedRisk", e.target.value)}
              />
            </label>
          </div>
          {autoRisk != null ? (
            <p className="hint">
              1R from entry/stop/qty = {inr(autoRisk)} — leave Planned risk blank to use this.
            </p>
          ) : null}

          {form.status === "closed" ? (
            <div className="field-row">
              <label className="field">
                <span>Exit price</span>
                <input
                  type="number"
                  step="any"
                  placeholder="23600"
                  value={form.exitPrice}
                  onChange={(e) => set("exitPrice", e.target.value)}
                />
              </label>
              <label className="field">
                <span>Exit reason</span>
                <input
                  type="text"
                  placeholder="target hit"
                  value={form.exitReason}
                  onChange={(e) => set("exitReason", e.target.value)}
                />
              </label>
            </div>
          ) : null}

          <label className="field">
            <span>Thesis (why this trade)</span>
            <textarea
              rows={3}
              placeholder="Opening range breakout with volume above VWAP; sector aligned."
              value={form.thesis}
              onChange={(e) => set("thesis", e.target.value)}
            />
          </label>

          <label className="field">
            <span>Risk plan</span>
            <textarea
              rows={2}
              placeholder="Risk 1R to stop; trail to breakeven after +1R; no adds."
              value={form.riskPlan}
              onChange={(e) => set("riskPlan", e.target.value)}
            />
          </label>

          <label className="field">
            <span>Review (after exit)</span>
            <textarea
              rows={2}
              placeholder="What worked, what to fix next time."
              value={form.review}
              onChange={(e) => set("review", e.target.value)}
            />
          </label>

          <label className="field">
            <span>Tags (comma or space separated)</span>
            <input
              type="text"
              placeholder="ORB, momentum"
              value={form.tags}
              onChange={(e) => set("tags", e.target.value)}
            />
          </label>

          {error ? <div className="alert error">{error}</div> : null}

          <button className="btn primary block" type="submit" disabled={busy}>
            {busy ? "Saving…" : editingId ? "Update entry" : "Save entry"}
          </button>
          {editingId ? (
            <button className="btn ghost block" type="button" onClick={resetForm} disabled={busy}>
              Cancel edit
            </button>
          ) : null}
          <p className="hint">
            Paper-only journal: thesis, planned risk and review live in{" "}
            <code>data/journal/</code>. Realized P&amp;L and R-multiple are derived on the
            server from entry, exit, qty and 1R risk when a trade is marked closed.
          </p>
        </form>
      </section>

      <div className="stack">
        <section className="panel">
          <div className="panel-head">
            <h2 className="panel-title">Journal summary</h2>
            <span className="panel-sub slim">derived from saved entries</span>
          </div>
          <div className="stat-grid">
            <div className="stat">
              <div className="stat-label">Entries</div>
              <div className="stat-value">{stats.total}</div>
              <div className="stat-sub">
                {stats.open} open · {stats.planned} planned · {stats.closed} closed
              </div>
            </div>
            <div className="stat">
              <div className="stat-label">Closed win rate</div>
              <div className="stat-value">
                {stats.winRate == null ? "—" : `${Math.round(stats.winRate * 100)}%`}
              </div>
              <div className="stat-sub">
                {stats.wins} win{stats.wins === 1 ? "" : "s"} · {stats.losses} loss
                {stats.losses === 1 ? "" : "es"}
              </div>
            </div>
            <div className="stat">
              <div className="stat-label">Realized P&amp;L</div>
              <div
                className={`stat-value ${stats.realized > 0 ? "up" : stats.realized < 0 ? "down" : "neutral"}`}
              >
                {stats.closed === 0 ? "—" : inrSigned(stats.realized)}
              </div>
              <div className="stat-sub">closed trades only</div>
            </div>
            <div className="stat">
              <div className="stat-label">Avg R (closed)</div>
              <div
                className={`stat-value ${stats.avgR == null ? "neutral" : stats.avgR >= 0 ? "up" : "down"}`}
              >
                {stats.avgR == null ? "—" : `${fmtSigned(stats.avgR)}R`}
              </div>
              <div className="stat-sub">realized ÷ planned 1R</div>
            </div>
          </div>
        </section>

        <section className="panel">
          <div className="panel-head">
            <h2 className="panel-title">Entries</h2>
            <span className="panel-sub slim">newest first</span>
          </div>
          {listError ? <div className="alert error">{listError}</div> : null}
          {!loaded ? (
            <div className="empty-state">
              <p>Loading journal…</p>
            </div>
          ) : entries.length === 0 ? (
            <div className="empty-state">
              <p className="empty-title">No journal entries yet</p>
              <p>
                Log the thesis, planned risk and review for every paper trade. Track realized
                P&amp;L and R-multiples across the book.
              </p>
            </div>
          ) : (
            <div className="journal-list">
              {entries.map((en) => {
                const metrics: [string, string][] = [];
                if (en.entry_price != null) metrics.push(["Entry", fmtNum(en.entry_price)]);
                if (en.stop_loss != null) metrics.push(["Stop", fmtNum(en.stop_loss)]);
                if (en.target != null) metrics.push(["Target", fmtNum(en.target)]);
                if (en.qty != null) metrics.push(["Qty", fmtNum(en.qty, 0)]);
                if (en.planned_risk != null) metrics.push(["1R risk", inr(en.planned_risk)]);
                if (en.exit_price != null) metrics.push(["Exit", fmtNum(en.exit_price)]);
                return (
                  <article
                    key={en.id}
                    className={`journal-card ${editingId === en.id ? "editing" : ""}`}
                  >
                    <div className="journal-head">
                      <div className="journal-title">
                        <span className="strong">{en.symbol}</span>
                        <span className={`badge ${en.side === "long" ? "up" : "down"}`}>
                          {en.side}
                        </span>
                        <span className={`badge ${statusTone(en.status)}`}>{en.status}</span>
                        {en.segment ? <span className="badge muted">{en.segment}</span> : null}
                        {en.strategy ? <span className="badge muted">{en.strategy}</span> : null}
                        {en.confidence != null ? (
                          <span className="badge muted">conv {en.confidence}/5</span>
                        ) : null}
                      </div>
                      <div className="journal-actions">
                        <button
                          className="btn small"
                          type="button"
                          onClick={() => startEdit(en)}
                          disabled={busy}
                        >
                          Edit
                        </button>
                        <button
                          className="btn small ghost"
                          type="button"
                          onClick={() => void handleDelete(en)}
                          disabled={busy}
                        >
                          Delete
                        </button>
                      </div>
                    </div>
                    <div className="journal-dates">
                      Created {fmtDateTime(en.created_at)}
                      {en.updated_at !== en.created_at
                        ? ` · updated ${fmtDateTime(en.updated_at)}`
                        : ""}
                    </div>
                    {metrics.length > 0 ||
                    en.realized_pnl != null ||
                    en.r_multiple != null ||
                    en.exit_reason ? (
                      <div className="journal-meta">
                        {metrics.map(([k, v]) => (
                          <div key={k} className="journal-metric">
                            <span className="journal-k">{k}</span>
                            <span className="journal-v">{v}</span>
                          </div>
                        ))}
                        {en.realized_pnl != null ? (
                          <div className="journal-metric">
                            <span className="journal-k">Realized</span>
                            <span
                              className={`journal-v ${en.realized_pnl > 0 ? "pos" : en.realized_pnl < 0 ? "neg" : ""}`}
                            >
                              {inrSigned(en.realized_pnl)}
                            </span>
                          </div>
                        ) : null}
                        {en.r_multiple != null ? (
                          <div className="journal-metric">
                            <span className="journal-k">R multiple</span>
                            <span
                              className={`journal-v ${en.r_multiple > 0 ? "pos" : en.r_multiple < 0 ? "neg" : ""}`}
                            >
                              {fmtSigned(en.r_multiple)}R
                            </span>
                          </div>
                        ) : null}
                      </div>
                    ) : null}
                    {en.exit_reason ? (
                      <div className="journal-reason">
                        <span className="journal-k">Exit reason</span> {en.exit_reason}
                      </div>
                    ) : null}
                    <div className="journal-section">
                      <div className="journal-k">Thesis</div>
                      <p className="journal-text">{en.thesis}</p>
                    </div>
                    {en.risk_plan ? (
                      <div className="journal-section">
                        <div className="journal-k">Risk plan</div>
                        <p className="journal-text">{en.risk_plan}</p>
                      </div>
                    ) : null}
                    {en.review ? (
                      <div className="journal-section">
                        <div className="journal-k">Review</div>
                        <p className="journal-text">{en.review}</p>
                      </div>
                    ) : null}
                    {en.tags && en.tags.length > 0 ? (
                      <div className="chips">
                        {en.tags.map((t) => (
                          <span key={t} className="chip">
                            {t}
                          </span>
                        ))}
                      </div>
                    ) : null}
                  </article>
                );
              })}
            </div>
          )}
        </section>
      </div>
    </div>
  );
}
