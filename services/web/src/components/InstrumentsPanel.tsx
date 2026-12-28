import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { fmtDateTime, fmtNum } from "../format";
import type {
  CalendarDay,
  CalendarSessionsResponse,
  Instrument,
  InstrumentExchange,
  InstrumentInput,
  InstrumentStatus,
  InstrumentType,
} from "../types";

type ExchangeFilter = "" | InstrumentExchange;
type TypeFilter = "" | InstrumentType;

const TYPE_LABEL: Record<InstrumentType, string> = {
  index: "Index",
  equity: "Equity",
  future: "Future",
  option: "Option",
  commodity: "Commodity",
};

const REASON_TONE: Record<CalendarDay["reason"], string> = {
  session: "up",
  holiday: "warn",
  weekend: "muted",
};

export function InstrumentsPanel() {
  const [q, setQ] = useState("");
  const [exchange, setExchange] = useState<ExchangeFilter>("");
  const [type, setType] = useState<TypeFilter>("");

  const [items, setItems] = useState<Instrument[]>([]);
  const [total, setTotal] = useState(0);
  const [seedVersion, setSeedVersion] = useState("");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [selected, setSelected] = useState<Instrument | null>(null);
  const [editTarget, setEditTarget] = useState<Instrument | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.listInstruments({
        q: q.trim() || undefined,
        exchange: exchange || undefined,
        type: type || undefined,
      });
      setItems(res.instruments ?? []);
      setTotal(res.count ?? 0);
      setSeedVersion(res.seed_version ?? "");
      setError(null);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setLoading(false);
    }
  }, [q, exchange, type]);

  useEffect(() => {
    void load();
  }, [load]);

  async function handleDelete(inst: Instrument) {
    if (!window.confirm(`Delete custom instrument ${inst.symbol}?`)) return;
    try {
      await api.deleteInstrument(inst.symbol);
      setNotice(`Deleted ${inst.symbol}.`);
      setSelected((cur) => (cur?.symbol === inst.symbol ? null : cur));
      setEditTarget((cur) => (cur?.symbol === inst.symbol ? null : cur));
      await load();
    } catch (err) {
      setError(errorMessage(err));
    }
  }

  function handleEdit(inst: Instrument) {
    setNotice(null);
    setEditTarget(inst);
  }

  function handleNew() {
    setNotice(null);
    setEditTarget(null);
  }

  function handleSaved(inst: Instrument, created: boolean) {
    setNotice(`${created ? "Created" : "Updated"} ${inst.symbol}.`);
    setSelected(inst);
    setEditTarget(inst);
    void load();
  }

  return (
    <div className="two-col">
      <div className="stack">
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2 className="panel-title">Instrument master</h2>
              <p className="panel-sub inline">
                {total} instrument{total === 1 ? "" : "s"}
                {seedVersion ? ` · seed ${seedVersion}` : ""} · built-ins are read-only; custom
                derivative contracts are stored locally
              </p>
            </div>
            <button className="btn ghost" type="button" onClick={() => void load()}>
              Refresh
            </button>
          </div>

          <div className="filter-row">
            <label className="field">
              <span>Search</span>
              <input
                type="text"
                value={q}
                placeholder="symbol, name, alias or ISIN"
                onChange={(e) => setQ(e.target.value)}
                spellCheck={false}
              />
            </label>
            <label className="field">
              <span>Exchange</span>
              <select value={exchange} onChange={(e) => setExchange(e.target.value as ExchangeFilter)}>
                <option value="">All</option>
                <option value="NSE">NSE</option>
                <option value="BSE">BSE</option>
                <option value="MCX">MCX</option>
              </select>
            </label>
            <label className="field">
              <span>Type</span>
              <select value={type} onChange={(e) => setType(e.target.value as TypeFilter)}>
                <option value="">All</option>
                <option value="index">Index</option>
                <option value="equity">Equity</option>
                <option value="future">Future</option>
                <option value="option">Option</option>
                <option value="commodity">Commodity</option>
              </select>
            </label>
          </div>

          {error ? <div className="alert error">{error}</div> : null}
          {notice ? <div className="alert ok">{notice}</div> : null}

          {loading && items.length === 0 ? (
            <div className="empty-inline">Loading instruments…</div>
          ) : items.length === 0 ? (
            <div className="empty-inline">No instruments match these filters.</div>
          ) : (
            <div className="table-wrap scroll-y">
              <table className="data-table">
                <thead>
                  <tr>
                    <th>Symbol</th>
                    <th>Name</th>
                    <th>Exch</th>
                    <th>Type</th>
                    <th>Underlying</th>
                    <th className="num">Lot</th>
                    <th className="num">Tick</th>
                    <th>Status</th>
                    <th />
                  </tr>
                </thead>
                <tbody>
                  {items.map((inst) => (
                    <tr
                      key={inst.symbol}
                      className={selected?.symbol === inst.symbol ? "row-selected" : ""}
                    >
                      <td className="strong">
                        {inst.symbol}
                        {inst.builtin ? "" : " *"}
                      </td>
                      <td>
                        {inst.name}
                        {inst.expiry ? (
                          <span className="muted">
                            {" "}
                            · {inst.expiry}
                            {inst.type === "option"
                              ? ` ${fmtNum(inst.strike ?? 0, 0)} ${inst.option_type ?? ""}`
                              : ""}
                          </span>
                        ) : null}
                      </td>
                      <td>{inst.exchange}</td>
                      <td>{TYPE_LABEL[inst.type]}</td>
                      <td>{inst.underlying ?? "—"}</td>
                      <td className="num">{inst.lot_size ?? "—"}</td>
                      <td className="num">{inst.tick_size !== undefined ? fmtNum(inst.tick_size, 2) : "—"}</td>
                      <td>
                        <span className={`badge ${inst.status === "active" ? "up" : "muted"}`}>
                          {inst.status}
                        </span>
                      </td>
                      <td>
                        <div className="row-actions">
                          <button
                            className="btn ghost small"
                            type="button"
                            onClick={() => {
                              setSelected(inst);
                              setNotice(null);
                            }}
                          >
                            View
                          </button>
                          {inst.builtin ? null : (
                            <>
                              <button
                                className="btn ghost small"
                                type="button"
                                onClick={() => handleEdit(inst)}
                              >
                                Edit
                              </button>
                              <button
                                className="btn ghost small"
                                type="button"
                                onClick={() => void handleDelete(inst)}
                              >
                                Delete
                              </button>
                            </>
                          )}
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <p className="hint">
            * custom (local) record. Seed lot sizes reflect NSE/BSE index-derivative market lots and
            MCX commodity contract lots (in price-quote units) for 2026 — reference metadata only,
            verify against the exchange contract master.
          </p>
        </section>

        {selected ? (
          <InstrumentDetail
            inst={selected}
            onEdit={handleEdit}
            onDelete={handleDelete}
            onClose={() => setSelected(null)}
          />
        ) : null}
      </div>

      <div className="stack">
        <InstrumentForm key={editTarget?.symbol ?? "new"} target={editTarget} onNew={handleNew} onSaved={handleSaved} />
        <CalendarPanel />
      </div>
    </div>
  );
}

function InstrumentDetail({
  inst,
  onEdit,
  onDelete,
  onClose,
}: {
  inst: Instrument;
  onEdit: (inst: Instrument) => void;
  onDelete: (inst: Instrument) => void | Promise<void>;
  onClose: () => void;
}) {
  return (
    <section className="panel">
      <div className="panel-head">
        <div>
          <h2 className="panel-title">{inst.symbol}</h2>
          <p className="panel-sub inline">{inst.name}</p>
        </div>
        <div className="row-actions">
          <span className={`badge ${inst.builtin ? "accent" : "warn"}`}>
            {inst.builtin ? "built-in" : "custom"}
          </span>
          {inst.builtin ? null : (
            <>
              <button className="btn ghost small" type="button" onClick={() => onEdit(inst)}>
                Edit
              </button>
              <button className="btn ghost small" type="button" onClick={() => void onDelete(inst)}>
                Delete
              </button>
            </>
          )}
          <button className="btn ghost small" type="button" onClick={onClose}>
            Close
          </button>
        </div>
      </div>

      <div className="journal-meta">
        <Metric k="Exchange" v={inst.exchange} />
        <Metric k="Segment" v={inst.segment} />
        <Metric k="Type" v={TYPE_LABEL[inst.type]} />
        <Metric k="Underlying" v={inst.underlying ?? "—"} />
        <Metric k="ISIN" v={inst.isin ?? "—"} />
        <Metric k="Lot size" v={inst.lot_size !== undefined ? String(inst.lot_size) : "—"} />
        <Metric k="Tick size" v={inst.tick_size !== undefined ? fmtNum(inst.tick_size, 2) : "—"} />
        <Metric k="Expiry" v={inst.expiry ?? "—"} />
        <Metric k="Strike" v={inst.strike !== undefined ? fmtNum(inst.strike, 2) : "—"} />
        <Metric k="Option type" v={inst.option_type ?? "—"} />
        <Metric k="Currency" v={inst.currency} />
        <Metric k="Status" v={inst.status} />
        <Metric k="Source" v={inst.source} />
        {inst.created_at ? <Metric k="Created (IST)" v={fmtDateTime(inst.created_at)} /> : null}
        {inst.updated_at ? <Metric k="Updated (IST)" v={fmtDateTime(inst.updated_at)} /> : null}
      </div>

      {inst.aliases && inst.aliases.length > 0 ? (
        <div className="quality-section">
          <h3 className="quality-h">Aliases</h3>
          <div className="chips">
            {inst.aliases.map((a) => (
              <span key={a} className="chip">
                {a}
              </span>
            ))}
          </div>
        </div>
      ) : null}
    </section>
  );
}

function Metric({ k, v }: { k: string; v: string }) {
  return (
    <div className="journal-metric">
      <span className="journal-k">{k}</span>
      <span className="journal-v">{v}</span>
    </div>
  );
}

interface FormState {
  symbol: string;
  name: string;
  exchange: InstrumentExchange;
  type: InstrumentType;
  underlying: string;
  isin: string;
  lot_size: string;
  tick_size: string;
  expiry: string;
  strike: string;
  option_type: "" | "CE" | "PE";
  status: InstrumentStatus;
  aliases: string;
}

const EMPTY_FORM: FormState = {
  symbol: "",
  name: "",
  exchange: "NSE",
  type: "equity",
  underlying: "",
  isin: "",
  lot_size: "",
  tick_size: "",
  expiry: "",
  strike: "",
  option_type: "",
  status: "active",
  aliases: "",
};

function formFromInstrument(inst: Instrument): FormState {
  return {
    symbol: inst.symbol,
    name: inst.name,
    exchange: inst.exchange,
    type: inst.type,
    underlying: inst.underlying ?? "",
    isin: inst.isin ?? "",
    lot_size: inst.lot_size !== undefined ? String(inst.lot_size) : "",
    tick_size: inst.tick_size !== undefined ? String(inst.tick_size) : "",
    expiry: inst.expiry ?? "",
    strike: inst.strike !== undefined ? String(inst.strike) : "",
    option_type: inst.option_type ?? "",
    status: inst.status,
    aliases: (inst.aliases ?? []).join(", "),
  };
}

function numField(raw: string, label: string, integer = false): { value?: number; error?: string } {
  const s = raw.trim();
  if (!s) return {};
  const n = Number(s);
  if (!Number.isFinite(n)) return { error: `${label} must be a number.` };
  if (integer && !Number.isInteger(n)) return { error: `${label} must be a whole number.` };
  return { value: n };
}

function InstrumentForm({
  target,
  onNew,
  onSaved,
}: {
  target: Instrument | null;
  onNew: () => void;
  onSaved: (inst: Instrument, created: boolean) => void;
}) {
  const [form, setForm] = useState<FormState>(target ? formFromInstrument(target) : EMPTY_FORM);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  function set<K extends keyof FormState>(key: K, value: FormState[K]) {
    setForm((f) => ({ ...f, [key]: value }));
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    if (!form.symbol.trim()) {
      setError("Symbol is required.");
      return;
    }
    if (!form.name.trim()) {
      setError("Name is required.");
      return;
    }
    const lot = numField(form.lot_size, "Lot size", true);
    const tick = numField(form.tick_size, "Tick size");
    const strike = numField(form.strike, "Strike");
    const bad = lot.error ?? tick.error ?? strike.error;
    if (bad) {
      setError(bad);
      return;
    }
    const input: InstrumentInput = {
      symbol: form.symbol.trim(),
      name: form.name.trim(),
      exchange: form.exchange,
      type: form.type,
      status: form.status,
    };
    if (form.underlying.trim()) input.underlying = form.underlying.trim();
    if (form.isin.trim()) input.isin = form.isin.trim();
    if (lot.value !== undefined) input.lot_size = lot.value;
    if (tick.value !== undefined) input.tick_size = tick.value;
    if (form.expiry.trim()) input.expiry = form.expiry.trim();
    if (strike.value !== undefined) input.strike = strike.value;
    if (form.option_type) input.option_type = form.option_type;
    if (form.type === "option" && !input.option_type) {
      setError("Option type (CE or PE) is required for options.");
      return;
    }
    const aliases = form.aliases
      .split(",")
      .map((a) => a.trim())
      .filter(Boolean);
    if (aliases.length > 0) input.aliases = aliases;

    setBusy(true);
    try {
      const res = await api.saveInstrument(input);
      onSaved(res.instrument, res.created);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="panel">
      <div className="panel-head">
        <div>
          <h2 className="panel-title">
            {target ? `Edit ${target.symbol}` : "Add custom instrument"}
          </h2>
          <p className="panel-sub inline">
            Save a custom contract or bar-store symbol. Built-in symbols cannot be overwritten.
          </p>
        </div>
        {target ? (
          <button className="btn ghost" type="button" onClick={onNew}>
            New
          </button>
        ) : null}
      </div>

      <form className="form" onSubmit={submit}>
        <div className="field-row">
          <label className="field">
            <span>Symbol</span>
            <input
              type="text"
              value={form.symbol}
              placeholder="e.g. NIFTY-20261231-24000-CE"
              onChange={(e) => set("symbol", e.target.value)}
              spellCheck={false}
            />
          </label>
          <label className="field">
            <span>Exchange</span>
            <select
              value={form.exchange}
              onChange={(e) => {
                const next = e.target.value as InstrumentExchange;
                setForm((f) => {
                  const isEqOrIdx = f.type === "index" || f.type === "equity";
                  const type: InstrumentType =
                    next === "MCX" && isEqOrIdx
                      ? "commodity"
                      : next !== "MCX" && f.type === "commodity"
                        ? "future"
                        : f.type;
                  return { ...f, exchange: next, type };
                });
              }}
            >
              <option value="NSE">NSE</option>
              <option value="BSE">BSE</option>
              <option value="MCX">MCX</option>
            </select>
          </label>
        </div>

        <label className="field">
          <span>Name</span>
          <input
            type="text"
            value={form.name}
            placeholder="e.g. Nifty 24000 CE 31 Dec 2026"
            onChange={(e) => set("name", e.target.value)}
          />
        </label>

        <div className="field-row">
          <label className="field">
            <span>Type</span>
            <select
              value={form.type}
              onChange={(e) => set("type", e.target.value as InstrumentType)}
            >
              <option value="index">Index</option>
              <option value="equity">Equity</option>
              <option value="future">Future</option>
              <option value="option">Option</option>
              <option value="commodity">Commodity (MCX)</option>
            </select>
          </label>
          <label className="field">
            <span>Status</span>
            <select
              value={form.status}
              onChange={(e) => set("status", e.target.value as InstrumentStatus)}
            >
              <option value="active">Active</option>
              <option value="inactive">Inactive</option>
            </select>
          </label>
        </div>

        {form.type === "future" || form.type === "option" ? (
          <div className="field-row">
            <label className="field">
              <span>Underlying (required)</span>
              <input
                type="text"
                value={form.underlying}
                placeholder="e.g. NIFTY"
                onChange={(e) => set("underlying", e.target.value)}
                spellCheck={false}
              />
            </label>
            <label className="field">
              <span>Lot size (required)</span>
              <input
                type="number"
                min={1}
                step={1}
                value={form.lot_size}
                placeholder="e.g. 65"
                onChange={(e) => set("lot_size", e.target.value)}
              />
            </label>
          </div>
        ) : (
          <div className="field-row">
            <label className="field">
              <span>
                {form.type === "index"
                  ? "Lot size (required)"
                  : form.type === "commodity"
                    ? "Lot size (required, quote units)"
                    : "Lot size (default 1)"}
              </span>
              <input
                type="number"
                min={1}
                step={1}
                value={form.lot_size}
                placeholder={
                  form.type === "index" ? "e.g. 65" : form.type === "commodity" ? "e.g. 100" : "1"
                }
                onChange={(e) => set("lot_size", e.target.value)}
              />
            </label>
            <label className="field">
              <span>
                ISIN{" "}
                {form.type === "index"
                  ? "(not allowed for indices)"
                  : form.type === "commodity"
                    ? "(not allowed for commodities)"
                    : "(optional)"}
              </span>
              <input
                type="text"
                value={form.isin}
                placeholder="e.g. INE002A01018"
                onChange={(e) => set("isin", e.target.value)}
                spellCheck={false}
                disabled={form.type === "index" || form.type === "commodity"}
              />
            </label>
          </div>
        )}

        {form.type === "future" || form.type === "option" ? (
          <div className="field-row">
            <label className="field">
              <span>Expiry {form.type === "option" ? "(required)" : "(optional, YYYY-MM-DD)"}</span>
              <input
                type="date"
                value={form.expiry}
                onChange={(e) => set("expiry", e.target.value)}
              />
            </label>
            {form.type === "option" ? (
              <>
                <label className="field">
                  <span>Strike (required)</span>
                  <input
                    type="number"
                    min={0}
                    step="any"
                    value={form.strike}
                    placeholder="e.g. 24000"
                    onChange={(e) => set("strike", e.target.value)}
                  />
                </label>
                <label className="field">
                  <span>Option type</span>
                  <select
                    value={form.option_type}
                    onChange={(e) => set("option_type", e.target.value as "" | "CE" | "PE")}
                  >
                    <option value="">—</option>
                    <option value="CE">CE (call)</option>
                    <option value="PE">PE (put)</option>
                  </select>
                </label>
              </>
            ) : null}
          </div>
        ) : null}

        <div className="field-row">
          <label className="field">
            <span>Tick size (optional)</span>
            <input
              type="number"
              min={0}
              step="any"
              value={form.tick_size}
              placeholder={
                form.type === "equity" ? "0.01" : form.type === "commodity" ? "0.05 or 1" : "0.05"
              }
              onChange={(e) => set("tick_size", e.target.value)}
            />
          </label>
          <label className="field">
            <span>Aliases (comma separated)</span>
            <input
              type="text"
              value={form.aliases}
              placeholder="e.g. NIFTY FUT, NF"
              onChange={(e) => set("aliases", e.target.value)}
            />
          </label>
        </div>

        {error ? <div className="alert error">{error}</div> : null}

        <button className="btn primary block" type="submit" disabled={busy}>
          {busy ? "Saving…" : target ? "Save changes" : "Save instrument"}
        </button>
        <p className="hint">
          Server rules: index and derivative records need a lot size; futures need underlying and
          lot size (expiry optional); options also need expiry, strike and CE/PE; commodities are
          MCX-only and need a lot size in price-quote units (no underlying, ISIN or expiry); ISIN
          is allowed only for equities; currency is INR. Lot/tick defaults: equity 1 / 0.01,
          others 0.05 tick.
        </p>
      </form>
    </section>
  );
}

function CalendarPanel() {
  const [date, setDate] = useState("");
  const [day, setDay] = useState<CalendarDay | null>(null);
  const [dayErr, setDayErr] = useState<string | null>(null);
  const [dayBusy, setDayBusy] = useState(false);

  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [exchange, setExchange] = useState<InstrumentExchange>("NSE");
  const [category, setCategory] = useState<"non_agri" | "agri">("non_agri");
  const [range, setRange] = useState<CalendarSessionsResponse | null>(null);
  const [rangeErr, setRangeErr] = useState<string | null>(null);
  const [rangeBusy, setRangeBusy] = useState(false);

  const categoryParam = exchange === "MCX" ? category : undefined;

  const loadDay = useCallback(async (d: string, ex: string, cat?: string) => {
    setDayBusy(true);
    try {
      setDay(await api.calendarDay(d || undefined, ex, cat));
      setDayErr(null);
    } catch (err) {
      setDayErr(errorMessage(err));
    } finally {
      setDayBusy(false);
    }
  }, []);

  const loadRange = useCallback(async (f: string, t: string, ex: string, cat?: string) => {
    setRangeBusy(true);
    try {
      setRange(
        await api.calendarSessions({ from: f || undefined, to: t || undefined, exchange: ex, category: cat }),
      );
      setRangeErr(null);
    } catch (err) {
      setRangeErr(errorMessage(err));
    } finally {
      setRangeBusy(false);
    }
  }, []);

  useEffect(() => {
    void loadDay("", "NSE", undefined);
    void loadRange("", "", "NSE", undefined);
  }, [loadDay, loadRange]);

  return (
    <section className="panel">
      <div className="panel-head">
        <div>
          <h2 className="panel-title">Session calendar</h2>
          <p className="panel-sub inline">
            Weekday sessions minus holidays from DATA_DIR/holidays.txt · NSE/BSE 09:15–15:30 IST ·
            MCX 09:00–23:30 (non-agri) / 17:00 (agri) IST
          </p>
        </div>
      </div>

      <div className="calendar-block">
        <h3 className="quality-h">Check a date</h3>
        <div className="calendar-controls">
          <input
            type="date"
            value={date}
            aria-label="Date to check"
            onChange={(e) => setDate(e.target.value)}
          />
          <button
            className="btn ghost small"
            type="button"
            disabled={dayBusy}
            onClick={() => void loadDay(date, exchange, categoryParam)}
          >
            {dayBusy ? "…" : date ? "Check" : "Today"}
          </button>
        </div>
        {dayErr ? <div className="alert error">{dayErr}</div> : null}
        {day ? (
          <div className="calendar-day">
            <span className={`badge ${REASON_TONE[day.reason]}`}>{day.reason}</span>
            <span className="strong">
              {day.date} ({day.weekday}){day.category ? ` · ${day.category}` : ""}
            </span>
            <span className="muted">
              {day.is_session
                ? `pre-open ${day.pre_open_ist} · ${day.open_ist}–${day.close_ist} IST`
                : "no trading session"}
            </span>
            <span className="calendar-neighbours muted">
              prev session {day.prev_session ?? "—"} · next session {day.next_session ?? "—"}
            </span>
          </div>
        ) : null}
      </div>

      <div className="calendar-block">
        <h3 className="quality-h">List sessions</h3>
        <div className="calendar-controls">
          <input
            type="date"
            value={from}
            aria-label="From date"
            onChange={(e) => setFrom(e.target.value)}
          />
          <input
            type="date"
            value={to}
            aria-label="To date"
            onChange={(e) => setTo(e.target.value)}
          />
          <select
            value={exchange}
            aria-label="Exchange"
            onChange={(e) => setExchange(e.target.value as InstrumentExchange)}
          >
            <option value="NSE">NSE</option>
            <option value="BSE">BSE</option>
            <option value="MCX">MCX</option>
          </select>
          {exchange === "MCX" ? (
            <select
              value={category}
              aria-label="Commodity class"
              onChange={(e) => setCategory(e.target.value as "non_agri" | "agri")}
            >
              <option value="non_agri">Non-agri</option>
              <option value="agri">Agri</option>
            </select>
          ) : null}
          <button
            className="btn ghost small"
            type="button"
            disabled={rangeBusy}
            onClick={() => void loadRange(from, to, exchange, categoryParam)}
          >
            {rangeBusy ? "…" : "List"}
          </button>
        </div>
        {rangeErr ? <div className="alert error">{rangeErr}</div> : null}
        {range ? (
          <div className="calendar-result">
            <div className="muted calendar-summary">
              {range.exchange}
              {range.category ? ` · ${range.category}` : ""} · {range.from} → {range.to} ·{" "}
              {range.count} session
              {range.count === 1 ? "" : "s"}
              {range.from === "" ? " (defaults: today → +30 days)" : ""}
            </div>
            {range.holidays.length > 0 ? (
              <div className="chips">
                {range.holidays.map((h) => (
                  <span key={h} className="chip" title="Holiday skipped">
                    {h}
                  </span>
                ))}
              </div>
            ) : null}
            {range.sessions.length > 0 ? (
              <div className="table-wrap scroll-y">
                <table className="data-table">
                  <thead>
                    <tr>
                      <th>Date</th>
                      <th>Day</th>
                      <th>Pre-open</th>
                      <th>Open</th>
                      <th>Close</th>
                    </tr>
                  </thead>
                  <tbody>
                    {range.sessions.map((s) => (
                      <tr key={s.date}>
                        <td className="mono">{s.date}</td>
                        <td>{s.weekday}</td>
                        <td>{s.pre_open_ist}</td>
                        <td>{s.open_ist}</td>
                        <td>{s.close_ist}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : (
              <div className="empty-inline">No sessions in this range.</div>
            )}
          </div>
        ) : null}
        <p className="hint">
          Dates without an explicit range default to today (IST) through the next 30 days; ranges
          are capped at 366 days. NSE and BSE share the same regular 09:15–15:30 IST hours; MCX
          runs 09:00–23:30 IST (non-agri) or 09:00–17:00 IST (agri) with an 08:45 pre-open.
        </p>
      </div>
    </section>
  );
}
