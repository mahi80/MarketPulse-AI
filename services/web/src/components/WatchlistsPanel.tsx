import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { fmtDateTime, fmtTs } from "../format";
import type { SymbolInfo, Watchlist, WatchlistInput } from "../types";

interface FormState {
  name: string;
  description: string;
  symbols: string;
}

const EMPTY_FORM: FormState = { name: "", description: "", symbols: "" };

export function parseSymbols(text: string): string[] {
  return text
    .split(/[\s,]+/)
    .map((s) => s.trim().toUpperCase())
    .filter(Boolean);
}

function formFromWatchlist(wl: Watchlist): FormState {
  return {
    name: wl.name,
    description: wl.description ?? "",
    symbols: wl.symbols.join(", "),
  };
}

export interface WatchlistsViewProps {
  watchlists: Watchlist[];
  /** Stored bar series used to annotate each watchlist symbol's data availability. */
  symbols: SymbolInfo[];
  form: FormState;
  editingId: string | null;
  busy: boolean;
  listError: string | null;
  formError: string | null;
  notice: string | null;
  onFormChange: (next: FormState) => void;
  onSubmit: (e: FormEvent) => void;
  onEdit: (wl: Watchlist) => void;
  onCancelEdit: () => void;
  onDelete: (wl: Watchlist) => void;
  onRefresh: () => void;
}

/**
 * Pure presentation of watchlist management: create/edit form, saved lists
 * with symbol chips annotated by stored bar coverage. Testable via SSR.
 */
export function WatchlistsPanelView({
  watchlists,
  symbols,
  form,
  editingId,
  busy,
  listError,
  formError,
  notice,
  onFormChange,
  onSubmit,
  onEdit,
  onCancelEdit,
  onDelete,
  onRefresh,
}: WatchlistsViewProps) {
  const barsBySymbol = new Map<string, SymbolInfo>();
  for (const s of symbols) barsBySymbol.set(s.symbol.toUpperCase(), s);
  const totalSymbols = new Set<string>();
  for (const wl of watchlists) for (const s of wl.symbols) totalSymbols.add(s);
  let covered = 0;
  for (const s of totalSymbols) if (barsBySymbol.has(s)) covered++;
  const missing = totalSymbols.size - covered;

  return (
    <div className="two-col">
      <div className="stack">
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2 className="panel-title">
                {editingId ? "Edit watchlist" : "New watchlist"}
              </h2>
              <p className="panel-sub inline">
                Group research symbols into named lists. Symbols are normalised to
                uppercase and validated like bar series; stored bar coverage is shown
                next to each chip.
              </p>
            </div>
          </div>
          <form className="form stack" onSubmit={onSubmit}>
            <label className="field">
              <span>Name</span>
              <input
                type="text"
                name="name"
                placeholder="e.g. F&amp;O Focus"
                value={form.name}
                onChange={(e) => onFormChange({ ...form, name: e.target.value })}
              />
            </label>
            <label className="field">
              <span>Description (optional)</span>
              <input
                type="text"
                name="description"
                placeholder="Why this list exists"
                value={form.description}
                onChange={(e) => onFormChange({ ...form, description: e.target.value })}
              />
            </label>
            <label className="field">
              <span>Symbols (comma, space or newline separated)</span>
              <textarea
                rows={3}
                name="symbols"
                placeholder="NIFTY, BANKNIFTY, RELIANCE"
                value={form.symbols}
                onChange={(e) => onFormChange({ ...form, symbols: e.target.value })}
              />
            </label>
            {formError ? <div className="alert error">{formError}</div> : null}
            <div className="row-actions">
              <button className="btn primary" type="submit" disabled={busy}>
                {busy ? "Saving…" : editingId ? "Save watchlist" : "Create watchlist"}
              </button>
              {editingId ? (
                <button
                  className="btn ghost"
                  type="button"
                  disabled={busy}
                  onClick={onCancelEdit}
                >
                  Cancel
                </button>
              ) : null}
            </div>
            <p className="hint">
              Lists are stored under <code>DATA_DIR/watchlists/</code>. Each edit bumps
              the revision; symbols without stored bars can be imported on the Data tab.
            </p>
          </form>
        </section>

        <section className="panel">
          <div className="panel-head">
            <h2 className="panel-title">Coverage</h2>
          </div>
          <div className="journal-meta">
            <div className="journal-metric">
              <span className="journal-k">Watchlists</span>
              <span className="journal-v">{watchlists.length}</span>
            </div>
            <div className="journal-metric">
              <span className="journal-k">Unique symbols</span>
              <span className="journal-v">{totalSymbols.size}</span>
            </div>
            <div className="journal-metric">
              <span className="journal-k">With bars</span>
              <span className="journal-v">{covered}</span>
            </div>
            <div className="journal-metric">
              <span className="journal-k">Missing bars</span>
              <span className="journal-v">{missing}</span>
            </div>
          </div>
        </section>
      </div>

      <div className="stack">
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2 className="panel-title">Saved watchlists</h2>
              <p className="panel-sub inline">
                {watchlists.length === 1
                  ? "1 watchlist"
                  : `${watchlists.length} watchlists`}
              </p>
            </div>
            <button className="btn ghost small" type="button" onClick={onRefresh}>
              Refresh
            </button>
          </div>
          {listError ? <div className="alert error">{listError}</div> : null}
          {notice ? <div className="alert ok">{notice}</div> : null}
          {watchlists.length === 0 ? (
            <div className="empty-state">
              <p className="empty-title">No watchlists yet</p>
              <p>
                Create one by name and add comma-separated symbols such as NIFTY,
                BANKNIFTY or RELIANCE.
              </p>
            </div>
          ) : (
            <div className="stack">
              {watchlists.map((wl) => (
                <div key={wl.id} className="quality-section">
                  <div className="panel-head">
                    <div>
                      <h3 className="quality-h">{wl.name}</h3>
                      <p className="panel-sub inline">
                        {`${wl.symbols.length} symbols · rev ${wl.revision} · updated ${fmtDateTime(wl.updated_at)}`}
                        {wl.actor ? ` · ${wl.actor}` : ""}
                      </p>
                    </div>
                    <div className="row-actions">
                      <button
                        className="btn ghost small"
                        type="button"
                        disabled={busy}
                        onClick={() => onEdit(wl)}
                      >
                        Edit
                      </button>
                      <button
                        className="btn ghost small"
                        type="button"
                        disabled={busy}
                        onClick={() => onDelete(wl)}
                      >
                        Delete
                      </button>
                    </div>
                  </div>
                  {wl.description ? <p className="journal-text">{wl.description}</p> : null}
                  {wl.symbols.length === 0 ? (
                    <p className="empty-inline">No symbols yet — edit to add some.</p>
                  ) : (
                    <div className="chips">
                      {wl.symbols.map((sym) => {
                        const info = barsBySymbol.get(sym.toUpperCase());
                        return (
                          <span
                            key={sym}
                            className={info ? "chip chip-state" : "chip"}
                            title={
                              info
                                ? `${info.count} stored bars (${fmtTs(info.first_ts)} → ${fmtTs(info.last_ts)})`
                                : "no stored bars yet"
                            }
                          >
                            {sym}
                            <span className="chip-ts">
                              {info ? ` · ${info.count} bars` : " · no bars"}
                            </span>
                          </span>
                        );
                      })}
                    </div>
                  )}
                  <p className="hint">
                    <code>{wl.id}</code>
                  </p>
                </div>
              ))}
            </div>
          )}
        </section>
      </div>
    </div>
  );
}

export function WatchlistsPanel({ symbols }: { symbols: SymbolInfo[] }) {
  const [watchlists, setWatchlists] = useState<Watchlist[]>([]);
  const [form, setForm] = useState<FormState>(EMPTY_FORM);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [listError, setListError] = useState<string | null>(null);
  const [formError, setFormError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      setWatchlists(await api.listWatchlists());
      setListError(null);
    } catch (err) {
      setListError(errorMessage(err));
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setFormError(null);
    setNotice(null);
    const input: WatchlistInput = {
      name: form.name.trim(),
      description: form.description.trim(),
      symbols: parseSymbols(form.symbols),
    };
    if (!editingId && !input.name) {
      setFormError("Name is required.");
      return;
    }
    setBusy(true);
    try {
      const saved = editingId
        ? await api.updateWatchlist(editingId, input)
        : await api.createWatchlist(input);
      setWatchlists((cur) => {
        const next = cur.filter((w) => w.id !== saved.id);
        next.push(saved);
        next.sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()));
        return next;
      });
      setNotice(editingId ? `Saved ${saved.name}.` : `Created ${saved.name}.`);
      setEditingId(null);
      setForm(EMPTY_FORM);
    } catch (err) {
      setFormError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  function handleEdit(wl: Watchlist) {
    setEditingId(wl.id);
    setForm(formFromWatchlist(wl));
    setFormError(null);
    setNotice(null);
  }

  function handleCancelEdit() {
    setEditingId(null);
    setForm(EMPTY_FORM);
    setFormError(null);
  }

  async function handleDelete(wl: Watchlist) {
    if (!window.confirm(`Delete watchlist "${wl.name}"? This cannot be undone.`)) return;
    setListError(null);
    setNotice(null);
    setBusy(true);
    try {
      await api.deleteWatchlist(wl.id);
      setWatchlists((cur) => cur.filter((w) => w.id !== wl.id));
      if (editingId === wl.id) {
        setEditingId(null);
        setForm(EMPTY_FORM);
      }
      setNotice(`Deleted ${wl.name}.`);
    } catch (err) {
      setListError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <WatchlistsPanelView
      watchlists={watchlists}
      symbols={symbols}
      form={form}
      editingId={editingId}
      busy={busy}
      listError={listError}
      formError={formError}
      notice={notice}
      onFormChange={setForm}
      onSubmit={(e) => void handleSubmit(e)}
      onEdit={handleEdit}
      onCancelEdit={handleCancelEdit}
      onDelete={(wl) => void handleDelete(wl)}
      onRefresh={() => void load()}
    />
  );
}
