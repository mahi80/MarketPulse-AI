import { useCallback, useEffect, useState, type FormEvent, type ReactNode } from "react";
import { api, errorMessage } from "../api";
import { fmtDateTime, fmtSigned, inr } from "../format";
import type { Review, ReviewSummary, RunSummary, TradebookImportSummary } from "../types";
import { ReconcileReportView } from "./ReconcilePanel";

interface CreateForm {
  runId: string;
  importId: string;
  title: string;
  hypothesis: string;
  lesson: string;
  tags: string;
}

interface EditForm {
  title: string;
  hypothesis: string;
  lesson: string;
  tags: string;
}

const EMPTY_CREATE: CreateForm = {
  runId: "",
  importId: "",
  title: "",
  hypothesis: "",
  lesson: "",
  tags: "",
};

function parseTags(text: string): string[] {
  return text
    .split(/[\s,]+/)
    .map((t) => t.trim())
    .filter(Boolean);
}

function editFormFrom(r: Review): EditForm {
  return {
    title: r.title,
    hypothesis: r.hypothesis ?? "",
    lesson: r.lesson ?? "",
    tags: (r.tags ?? []).join(", "),
  };
}

function Metric({ k, children }: { k: string; children: ReactNode }) {
  return (
    <div className="journal-metric">
      <span className="journal-k">{k}</span>
      <span className="journal-v">{children}</span>
    </div>
  );
}

/**
 * Pure presentation of one evidence-linked review: editable notes plus the
 * frozen provenance and reconciliation snapshot computed at creation time.
 */
export function ReviewView({ review }: { review: Review }) {
  const ev = review.evidence;
  const run = ev.run;
  const imp = ev.import;
  const unmatched = ev.reconcile.unmatched_expected + ev.reconcile.unmatched_actual;
  return (
    <div className="stack">
      <section className="panel">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">{review.title}</h2>
            <p className="panel-sub inline">
              {`${review.symbol} · review `}
              <code>{review.id}</code>
              {` · rev ${review.revision} · created ${fmtDateTime(review.created_at)}`}
              {review.updated_at !== review.created_at
                ? ` · updated ${fmtDateTime(review.updated_at)}`
                : ""}
            </p>
          </div>
          <span className="badge accent">{`rev ${review.revision}`}</span>
        </div>
        {review.tags && review.tags.length > 0 ? (
          <div className="chips">
            {review.tags.map((t) => (
              <span key={t} className="chip">
                {t}
              </span>
            ))}
          </div>
        ) : null}
        <div className="quality-section">
          <h3 className="quality-h">Hypothesis</h3>
          {review.hypothesis ? (
            <p className="journal-text">{review.hypothesis}</p>
          ) : (
            <p className="empty-inline">No hypothesis recorded — edit the notes to add one.</p>
          )}
        </div>
        <div className="quality-section">
          <h3 className="quality-h">Lesson</h3>
          {review.lesson ? (
            <p className="journal-text">{review.lesson}</p>
          ) : (
            <p className="empty-inline">No lesson recorded yet.</p>
          )}
        </div>
        <div className="quality-section">
          <h3 className="quality-h">Frozen evidence</h3>
          <p className="hint">
            {`Computed by the server when this review was created (${ev.reconcile.version}). Run, import and reconciliation are immutable; only the notes above can be edited, and each edit bumps the revision.`}
          </p>
          <div className="report-kv">
            <Metric k="Run">
              <code>{review.run_id}</code>
            </Metric>
            <Metric k="Strategy">{run.strategy || "—"}</Metric>
            <Metric k="Run created">{fmtDateTime(run.created_at)}</Metric>
            <Metric k="Inputs fingerprint">
              {run.inputs_fingerprint ? <code>{run.inputs_fingerprint}</code> : "—"}
            </Metric>
            <Metric k="Import">
              <code>{review.import_id}</code>
            </Metric>
            <Metric k="Source">{imp.source || "—"}</Metric>
            <Metric k="File">{imp.file_name || "—"}</Metric>
            <Metric k="Imported">{fmtDateTime(imp.imported_at)}</Metric>
            <Metric k="Tradebook rows">
              {`${imp.accepted} accepted of ${imp.rows} · ${imp.duplicates} duplicate${imp.duplicates === 1 ? "" : "s"}`}
            </Metric>
            <Metric k="Import charges">
              {imp.charges_included
                ? `${inr(imp.total_charges)} across fills`
                : "not in import"}
            </Metric>
            <Metric k="Reconcile">
              {`${ev.reconcile.version} · ${ev.reconcile.matched} matched · ${unmatched} unmatched`}
            </Metric>
            <Metric k="Evidence digest">
              <code className="mono" title={ev.reconcile_digest}>
                {ev.reconcile_digest}
              </code>
            </Metric>
          </div>
        </div>
      </section>
      <ReconcileReportView report={ev.reconcile} />
    </div>
  );
}

export function ReviewPanel() {
  const [reviews, setReviews] = useState<ReviewSummary[]>([]);
  const [listLoaded, setListLoaded] = useState(false);
  const [listError, setListError] = useState<string | null>(null);
  const [runs, setRuns] = useState<RunSummary[]>([]);
  const [imports, setImports] = useState<TradebookImportSummary[]>([]);
  const [optionsError, setOptionsError] = useState<string | null>(null);

  const [create, setCreate] = useState<CreateForm>(EMPTY_CREATE);
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState<string | null>(null);

  const [opened, setOpened] = useState<Review | null>(null);
  const [openLoadingId, setOpenLoadingId] = useState<string | null>(null);
  const [openError, setOpenError] = useState<string | null>(null);
  const [edit, setEdit] = useState<EditForm | null>(null);
  const [savingEdit, setSavingEdit] = useState(false);
  const [editError, setEditError] = useState<string | null>(null);

  const loadReviews = useCallback(async () => {
    try {
      setReviews(await api.listReviews());
      setListError(null);
    } catch (err) {
      setListError(errorMessage(err));
    } finally {
      setListLoaded(true);
    }
  }, []);

  const loadOptions = useCallback(async () => {
    try {
      const [runList, importList] = await Promise.all([api.listRuns(), api.listTradebooks()]);
      setRuns(runList.filter((r) => r.symbol));
      setImports(importList);
      setOptionsError(null);
    } catch (err) {
      setOptionsError(errorMessage(err));
    }
  }, []);

  useEffect(() => {
    void loadReviews();
    void loadOptions();
  }, [loadReviews, loadOptions]);

  // Default the pickers to the newest saved run and tradebook import.
  useEffect(() => {
    setCreate((c) => {
      const runId = c.runId || runs[0]?.id || "";
      const importId = c.importId || imports[0]?.import_id || "";
      return runId === c.runId && importId === c.importId ? c : { ...c, runId, importId };
    });
  }, [runs, imports]);

  async function openReview(id: string) {
    setOpenLoadingId(id);
    setOpenError(null);
    try {
      const rev = await api.getReview(id);
      setOpened(rev);
      setEdit(editFormFrom(rev));
      setEditError(null);
    } catch (err) {
      setOpenError(errorMessage(err));
    } finally {
      setOpenLoadingId(null);
    }
  }

  async function handleCreate(e: FormEvent) {
    e.preventDefault();
    setCreateError(null);
    if (!create.runId) {
      setCreateError("Select a saved backtest run.");
      return;
    }
    if (!create.importId) {
      setCreateError("Select a stored tradebook import.");
      return;
    }
    const tags = parseTags(create.tags);
    setCreating(true);
    try {
      const rev = await api.createReview({
        run_id: create.runId,
        import_id: create.importId,
        ...(create.title.trim() ? { title: create.title.trim() } : {}),
        ...(create.hypothesis.trim() ? { hypothesis: create.hypothesis.trim() } : {}),
        ...(create.lesson.trim() ? { lesson: create.lesson.trim() } : {}),
        ...(tags.length ? { tags } : {}),
      });
      setOpened(rev);
      setEdit(editFormFrom(rev));
      setEditError(null);
      setCreate((c) => ({ ...EMPTY_CREATE, runId: c.runId, importId: c.importId }));
      await loadReviews();
    } catch (err) {
      setCreateError(errorMessage(err));
    } finally {
      setCreating(false);
    }
  }

  async function handleSaveEdit(e: FormEvent) {
    e.preventDefault();
    if (!opened || !edit) return;
    setEditError(null);
    setSavingEdit(true);
    try {
      const rev = await api.updateReview(opened.id, {
        title: edit.title.trim(),
        hypothesis: edit.hypothesis.trim(),
        lesson: edit.lesson.trim(),
        tags: parseTags(edit.tags),
      });
      setOpened(rev);
      setEdit(editFormFrom(rev));
      await loadReviews();
    } catch (err) {
      setEditError(errorMessage(err));
    } finally {
      setSavingEdit(false);
    }
  }

  async function handleDelete(r: ReviewSummary) {
    if (!window.confirm(`Delete the execution review "${r.title}"? This cannot be undone.`)) {
      return;
    }
    setListError(null);
    try {
      await api.deleteReview(r.id);
      if (opened?.id === r.id) {
        setOpened(null);
        setEdit(null);
        setEditError(null);
      }
      await loadReviews();
    } catch (err) {
      setListError(errorMessage(err));
    }
  }

  return (
    <div className="two-col">
      <div className="stack">
        <section className="panel">
          <div className="panel-head">
            <div>
              <h2 className="panel-title">New execution review</h2>
              <p className="panel-sub inline">
                Link a saved backtest run to a stored broker tradebook import. The server
                computes the reconciliation once and freezes it as immutable evidence.
              </p>
            </div>
          </div>
          <form className="form stack" onSubmit={handleCreate}>
            {optionsError ? <div className="alert error">{optionsError}</div> : null}
            <label className="field">
              <span>Backtest run</span>
              <select
                value={create.runId}
                onChange={(e) => setCreate((c) => ({ ...c, runId: e.target.value }))}
              >
                <option value="">— select a saved run —</option>
                {runs.map((r) => (
                  <option key={r.id} value={r.id}>
                    {`${r.symbol} · ${r.strategy} · ${fmtDateTime(r.created_at)} · ${r.id}`}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              <span>Tradebook import</span>
              <select
                value={create.importId}
                onChange={(e) => setCreate((c) => ({ ...c, importId: e.target.value }))}
              >
                <option value="">— select a stored import —</option>
                {imports.map((i) => (
                  <option key={i.import_id} value={i.import_id}>
                    {`${i.symbols.join(", ") || "no fills"} · ${fmtDateTime(i.imported_at)} · ${i.accepted} fills · ${i.import_id}`}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              <span>Title (optional)</span>
              <input
                type="text"
                placeholder="defaults to <SYMBOL> execution review"
                value={create.title}
                onChange={(e) => setCreate((c) => ({ ...c, title: e.target.value }))}
              />
            </label>
            <label className="field">
              <span>Hypothesis</span>
              <textarea
                rows={2}
                placeholder="What did the backtest assume would happen?"
                value={create.hypothesis}
                onChange={(e) => setCreate((c) => ({ ...c, hypothesis: e.target.value }))}
              />
            </label>
            <label className="field">
              <span>Lesson</span>
              <textarea
                rows={2}
                placeholder="What did the actual fills teach you?"
                value={create.lesson}
                onChange={(e) => setCreate((c) => ({ ...c, lesson: e.target.value }))}
              />
            </label>
            <label className="field">
              <span>Tags (comma or space separated)</span>
              <input
                type="text"
                placeholder="retest, slippage"
                value={create.tags}
                onChange={(e) => setCreate((c) => ({ ...c, tags: e.target.value }))}
              />
            </label>
            {createError ? <div className="alert error">{createError}</div> : null}
            <div className="row-actions">
              <button className="btn primary" type="submit" disabled={creating}>
                {creating ? "Saving…" : "Create review"}
              </button>
            </div>
            <p className="hint">
              Evidence is frozen at creation under <code>DATA_DIR/reviews/</code>: run and
              import provenance, the full reconciliation report and its SHA-256 digest.
              Slippage and costs come straight from the reconciled fills; notes stay
              editable and each edit increments the revision.
            </p>
          </form>
        </section>

        <section className="panel">
          <div className="panel-head">
            <h2 className="panel-title">Saved reviews</h2>
            <button
              className="btn ghost small"
              type="button"
              onClick={() => void loadReviews()}
            >
              Refresh
            </button>
          </div>
          {listError ? <div className="alert error">{listError}</div> : null}
          {!listLoaded ? (
            <div className="empty-state">
              <p>Loading reviews…</p>
            </div>
          ) : reviews.length === 0 ? (
            <div className="empty-state">
              <p className="empty-title">No execution reviews yet</p>
              <p>
                Create one after importing broker fills to tie what actually happened back to
                the backtest that predicted it.
              </p>
            </div>
          ) : (
            <div className="table-wrap">
              <table className="data-table">
                <thead>
                  <tr>
                    <th>Review</th>
                    <th>Symbol</th>
                    <th>Run</th>
                    <th>Import</th>
                    <th className="num">Matched</th>
                    <th className="num">Gross Δ</th>
                    <th className="num">Net Δ</th>
                    <th>Lesson</th>
                    <th></th>
                  </tr>
                </thead>
                <tbody>
                  {reviews.map((r) => (
                    <tr key={r.id} className={opened?.id === r.id ? "row-selected" : ""}>
                      <td>
                        <div className="strong">{r.title}</div>
                        <div className="muted mono">{`${r.id} · rev ${r.revision}`}</div>
                        {r.tags && r.tags.length > 0 ? (
                          <div className="chips">
                            {r.tags.map((t) => (
                              <span key={t} className="chip">
                                {t}
                              </span>
                            ))}
                          </div>
                        ) : null}
                      </td>
                      <td>{r.symbol}</td>
                      <td className="mono">{r.run_id}</td>
                      <td className="mono">{r.import_id}</td>
                      <td className="num">
                        {r.matched}
                        <div className="muted">
                          {`${r.unmatched_expected} exp · ${r.unmatched_actual} act unmatched`}
                        </div>
                      </td>
                      <td
                        className={`num ${r.total_gross_diff >= 0 ? "pos" : "neg"}`}
                      >
                        {fmtSigned(r.total_gross_diff)}
                      </td>
                      <td
                        className={`num ${!r.charges_included ? "" : r.total_net_diff >= 0 ? "pos" : "neg"}`}
                        title={r.charges_included ? undefined : "no charges in import"}
                      >
                        {r.charges_included ? fmtSigned(r.total_net_diff) : "—"}
                      </td>
                      <td>{r.has_lesson ? "yes" : "—"}</td>
                      <td>
                        <div className="row-actions">
                          <button
                            className="btn small"
                            type="button"
                            disabled={openLoadingId === r.id}
                            onClick={() => void openReview(r.id)}
                          >
                            {openLoadingId === r.id ? "Opening…" : "Open"}
                          </button>
                          <button
                            className="btn small ghost"
                            type="button"
                            onClick={() => void handleDelete(r)}
                          >
                            Delete
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
      </div>

      <div className="stack">
        {openError ? <div className="alert error">{openError}</div> : null}
        {opened ? (
          <>
            <section className="panel">
              <div className="panel-head">
                <div>
                  <h2 className="panel-title">Edit notes</h2>
                  <p className="panel-sub inline">
                    {`Editing `}
                    <code>{opened.id}</code>
                    {` · rev ${opened.revision} — only title, hypothesis, lesson and tags change; frozen evidence stays untouched.`}
                  </p>
                </div>
              </div>
              {edit ? (
                <form className="form stack" onSubmit={handleSaveEdit}>
                  <label className="field">
                    <span>Title</span>
                    <input
                      type="text"
                      value={edit.title}
                      onChange={(e) => setEdit((f) => (f ? { ...f, title: e.target.value } : f))}
                    />
                  </label>
                  <label className="field">
                    <span>Hypothesis</span>
                    <textarea
                      rows={2}
                      value={edit.hypothesis}
                      onChange={(e) =>
                        setEdit((f) => (f ? { ...f, hypothesis: e.target.value } : f))
                      }
                    />
                  </label>
                  <label className="field">
                    <span>Lesson</span>
                    <textarea
                      rows={2}
                      value={edit.lesson}
                      onChange={(e) =>
                        setEdit((f) => (f ? { ...f, lesson: e.target.value } : f))
                      }
                    />
                  </label>
                  <label className="field">
                    <span>Tags (comma or space separated)</span>
                    <input
                      type="text"
                      value={edit.tags}
                      onChange={(e) => setEdit((f) => (f ? { ...f, tags: e.target.value } : f))}
                    />
                  </label>
                  {editError ? <div className="alert error">{editError}</div> : null}
                  <div className="row-actions">
                    <button className="btn primary" type="submit" disabled={savingEdit}>
                      {savingEdit ? "Saving…" : "Save notes"}
                    </button>
                    <button
                      className="btn ghost"
                      type="button"
                      disabled={savingEdit}
                      onClick={() => setEdit(editFormFrom(opened))}
                    >
                      Reset
                    </button>
                  </div>
                </form>
              ) : null}
            </section>
            <ReviewView review={opened} />
          </>
        ) : (
          <section className="panel">
            <div className="empty-state">
              <p className="empty-title">Open a review</p>
              <p>
                Pick a saved review to inspect its frozen evidence, reconciliation and the
                lesson you recorded.
              </p>
            </div>
          </section>
        )}
      </div>
    </div>
  );
}
