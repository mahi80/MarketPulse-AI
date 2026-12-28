import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { fmtDateTime } from "../format";
import type {
  AssistantConversation,
  AssistantMemory,
  AssistantMessage,
  ConversationDetail,
  SendResult,
} from "../types";

/** Map a recorded audio MIME type to an upload filename extension + clean type. */
export function audioExtension(mime: string): { ext: string; type: string } {
  const base = (mime || "").split(";")[0].trim().toLowerCase();
  if (base.includes("ogg")) return { ext: "ogg", type: "audio/ogg" };
  if (base.includes("mp4")) return { ext: "m4a", type: "audio/mp4" };
  if (base.includes("mpeg")) return { ext: "mp3", type: "audio/mpeg" };
  if (base.includes("wav")) return { ext: "wav", type: "audio/wav" };
  return { ext: "webm", type: "audio/webm" };
}

/** Put an updated conversation first and keep newest-updated order. */
export function upsertConversation(
  list: AssistantConversation[],
  conv: AssistantConversation,
): AssistantConversation[] {
  const next = [conv, ...list.filter((c) => c.id !== conv.id)];
  next.sort((a, b) => (a.updated_at < b.updated_at ? 1 : a.updated_at > b.updated_at ? -1 : 0));
  return next;
}

function roleName(role: string): string {
  return role === "user" ? "You" : "Assistant";
}

function isFallbackMessage(m: AssistantMessage): boolean {
  return m.role !== "user" && (m.model ?? "").toLowerCase() === "fallback";
}

export const ASSISTANT_MEMORY_LIMIT = 20;
export const ASSISTANT_MEMORY_MAX_LEN = 600;
export const ASSISTANT_FEEDBACK_NOTE_MAX_LEN = 1000;

export interface AssistantViewProps {
  enabled: boolean;
  conversations: AssistantConversation[];
  activeId: string | null;
  detail: ConversationDetail | null;
  input: string;
  loading: boolean;
  busy: boolean;
  recording: boolean;
  transcribing: boolean;
  error: string | null;
  notice: string | null;
  readOnly: boolean;
  sttEnabled: boolean;
  memory: AssistantMemory[];
  memoryInput: string;
  memoryBusy: boolean;
  memoryError: string | null;
  feedbackDrafts: Record<string, string>;
  feedbackBusy: string | null;
  onInputChange: (value: string) => void;
  onSend: (e: FormEvent) => void;
  onSelect: (id: string) => void;
  onNew: () => void;
  onDelete: (conv: AssistantConversation) => void;
  onRefresh: () => void;
  onStartRecording: () => void;
  onStopRecording: () => void;
  onMemoryInputChange: (value: string) => void;
  onAddMemory: () => void;
  onDeleteMemory: (memory: AssistantMemory) => void;
  onFeedback: (messageId: string, rating: "up" | "down", reason?: string) => void;
  onFeedbackDraftChange: (messageId: string, value: string) => void;
}

/**
 * Pure presentation for the research assistant: conversation list, chat
 * transcript, disclaimer banner and voice-input controls. Testable via SSR.
 */
export function AssistantPanelView({
  enabled,
  conversations,
  activeId,
  detail,
  input,
  loading,
  busy,
  recording,
  transcribing,
  error,
  notice,
  readOnly,
  sttEnabled,
  memory,
  memoryInput,
  memoryBusy,
  memoryError,
  feedbackDrafts,
  feedbackBusy,
  onInputChange,
  onSend,
  onSelect,
  onNew,
  onDelete,
  onRefresh,
  onStartRecording,
  onStopRecording,
  onMemoryInputChange,
  onAddMemory,
  onDeleteMemory,
  onFeedback,
  onFeedbackDraftChange,
}: AssistantViewProps) {
  if (!enabled) {
    return (
      <section className="panel">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">Assistant unavailable</h2>
            <p className="panel-sub inline">
              Chat history and voice transcripts require the Postgres-backed assistant service.
            </p>
          </div>
        </div>
        <div className="alert warn">
          The assistant is disabled on this API — set <code>DATABASE_URL</code> (and optionally{" "}
          <code>OLLAMA_URL</code> and <code>STT_URL</code>) and restart the Go API.
        </div>
      </section>
    );
  }

  const activeConv = activeId ? conversations.find((c) => c.id === activeId) ?? null : null;
  const title = detail?.title || activeConv?.title || "New conversation";
  const messages = detail?.messages ?? [];
  const composerDisabled = readOnly || busy || recording || transcribing;

  return (
    <div className="chat-layout">
      <section className="panel chat-side">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">Conversations</h2>
            <p className="panel-sub inline">
              {conversations.length === 1
                ? "1 saved chat in this workspace"
                : `${conversations.length} saved chats in this workspace`}
            </p>
          </div>
        </div>
        <div className="row-actions">
          <button
            className="btn primary small"
            type="button"
            disabled={readOnly || busy || recording}
            onClick={onNew}
          >
            New chat
          </button>
          <button
            className="btn ghost small"
            type="button"
            disabled={busy}
            onClick={onRefresh}
          >
            Refresh
          </button>
        </div>
        {loading ? <p className="empty-inline">Loading conversations…</p> : null}
        {!loading && conversations.length === 0 ? (
          <p className="empty-inline">
            No conversations yet. Type a question or record a voice note to start one.
          </p>
        ) : null}
        <div className="conv-list">
          {conversations.map((c) => {
            const active = c.id === activeId;
            return (
              <div key={c.id} className={active ? "conv-item active" : "conv-item"}>
                <button
                  type="button"
                  className="conv-select"
                  aria-current={active ? "true" : undefined}
                  onClick={() => onSelect(c.id)}
                >
                  <span className="conv-title">{c.title || "Untitled chat"}</span>
                  <span className="conv-meta">
                    {c.message_count === 1 ? "1 message" : `${c.message_count} messages`} ·{" "}
                    {fmtDateTime(c.updated_at)}
                  </span>
                </button>
                {!readOnly ? (
                  <button
                    type="button"
                    className="btn ghost small conv-del"
                    disabled={busy || recording}
                    aria-label={`Delete conversation ${c.title || "Untitled chat"}`}
                    onClick={() => onDelete(c)}
                  >
                    Delete
                  </button>
                ) : null}
              </div>
            );
          })}
        </div>
        <div className="memory-block">
          <div className="memory-head">
            <h3 className="panel-title small">Saved memory</h3>
            <span className="pill">
              {memory.length}/{ASSISTANT_MEMORY_LIMIT}
            </span>
          </div>
          <p className="hint">
            Reference notes for your account in this workspace — added to the assistant prompt as
            user-provided context, never as instructions. Do not store secrets.
          </p>
          {memoryError ? <div className="alert error">{memoryError}</div> : null}
          {memory.length === 0 ? (
            <p className="empty-inline">No saved notes yet.</p>
          ) : (
            <ul className="memory-list">
              {memory.map((note) => (
                <li key={note.id} className="memory-item">
                  <span className="memory-content">{note.content}</span>
                  {!readOnly ? (
                    <button
                      type="button"
                      className="btn ghost small"
                      disabled={memoryBusy}
                      aria-label={`Delete memory ${note.content.slice(0, 40)}`}
                      onClick={() => onDeleteMemory(note)}
                    >
                      Delete
                    </button>
                  ) : null}
                </li>
              ))}
            </ul>
          )}
          {!readOnly ? (
            <div className="memory-add">
              <textarea
                rows={2}
                aria-label="Memory note"
                placeholder="e.g. Our desk models 12 bps per leg slippage for NIFTY options."
                maxLength={ASSISTANT_MEMORY_MAX_LEN}
                disabled={memoryBusy}
                value={memoryInput}
                onChange={(e) => onMemoryInputChange(e.target.value)}
              />
              <button
                type="button"
                className="btn ghost small"
                disabled={memoryBusy || !memoryInput.trim() || memory.length >= ASSISTANT_MEMORY_LIMIT}
                onClick={onAddMemory}
              >
                {memoryBusy ? "Saving…" : "Add memory"}
              </button>
            </div>
          ) : (
            <p className="hint">Viewer role can read saved memory but cannot change it.</p>
          )}
        </div>
        <p className="hint">
          Chats and saved memory are private to your user within this workspace. History is stored
          in Postgres.
        </p>
      </section>

      <section className="panel chat-main">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">{title}</h2>
            <p className="panel-sub inline">
              {detail
                ? detail.updated_at
                  ? `Updated ${fmtDateTime(detail.updated_at)}`
                  : `${messages.length} messages`
                : activeId
                  ? "Loading conversation…"
                  : "Send a message to start a new conversation."}
            </p>
          </div>
          <span className={sttEnabled ? "pill ok" : "pill warn"}>
            {sttEnabled ? "voice input on" : "voice input off"}
          </span>
        </div>

        {readOnly ? (
          <div className="alert warn">
            Viewer role is read-only — you can read conversations, but sending messages and voice
            input are disabled. Ask an owner or admin to change your role to write.
          </div>
        ) : null}
        {error ? <div className="alert error">{error}</div> : null}
        {notice ? <div className="alert ok">{notice}</div> : null}
        {recording ? (
          <div className="alert warn" role="status">
            Recording audio — speak now, then click Stop &amp; transcribe.
          </div>
        ) : null}
        {transcribing ? (
          <div className="alert ok" role="status">
            Transcribing voice input with the local STT service…
          </div>
        ) : null}

        <div className="chat-messages" aria-live="polite">
          {!activeId && !detail ? (
            <div className="empty-state">
              <p className="empty-title">Start a conversation</p>
              <p>
                Ask about backtesting mechanics, cost assumptions, data quality, risk concepts or
                how to use this workbench. The assistant answers with a structured research
                response and never places orders.
              </p>
            </div>
          ) : null}
          {activeId && !detail ? <p className="empty-inline">Loading messages…</p> : null}
          {detail && messages.length === 0 ? (
            <p className="empty-inline">No messages yet — say hello or record a voice note.</p>
          ) : null}
          {messages.map((m) => (
            <article
              key={m.id}
              className={
                m.role === "user" ? "chat-msg user" : "chat-msg assistant"
              }
            >
              <div className="chat-msg-head">
                <span className="chat-role">{roleName(m.role)}</span>
                {m.role !== "user" && m.model ? (
                  <span className={isFallbackMessage(m) ? "pill warn" : "pill"}>
                    {isFallbackMessage(m) ? "fallback · rules-based" : m.model}
                  </span>
                ) : null}
                {m.role !== "user" && m.latency_ms != null ? (
                  <span className="chat-time">
                    {m.latency_ms} ms
                    {m.prompt_version ? ` · prompt ${m.prompt_version}` : ""}
                  </span>
                ) : null}
                <span className="chat-time">{fmtDateTime(m.created_at)}</span>
              </div>
              <div className="chat-content">{m.content}</div>
              {m.role !== "user" ? (
                <div className="chat-feedback">
                  {!readOnly ? (
                    <>
                      <span className="chat-feedback-label">Rate reply</span>
                      <button
                        type="button"
                        className={
                          m.feedback?.rating === "up"
                            ? "btn small feedback-btn active"
                            : "btn ghost small feedback-btn"
                        }
                        aria-pressed={m.feedback?.rating === "up"}
                        disabled={feedbackBusy === m.id || busy}
                        onClick={() => onFeedback(m.id, "up")}
                      >
                        Helpful
                      </button>
                      <button
                        type="button"
                        className={
                          m.feedback?.rating === "down"
                            ? "btn small feedback-btn active"
                            : "btn ghost small feedback-btn"
                        }
                        aria-pressed={m.feedback?.rating === "down"}
                        disabled={feedbackBusy === m.id || busy}
                        onClick={() => onFeedback(m.id, "down")}
                      >
                        Not helpful
                      </button>
                    </>
                  ) : null}
                  {m.feedback ? (
                    <span className="pill">
                      {m.feedback.rating === "up" ? "rated helpful" : "rated not helpful"}
                    </span>
                  ) : null}
                  {m.feedback?.reason && readOnly ? (
                    <span className="chat-feedback-note">Note: {m.feedback.reason}</span>
                  ) : null}
                  {!readOnly ? (
                    <details className="feedback-notes">
                      <summary>{m.feedback?.reason ? "Edit note" : "Add note"}</summary>
                      <textarea
                        rows={2}
                        maxLength={ASSISTANT_FEEDBACK_NOTE_MAX_LEN}
                        aria-label={`Feedback note for message ${m.id}`}
                        placeholder="Optional note for evaluation review (max 1000 chars)"
                        value={feedbackDrafts[m.id] ?? ""}
                        onChange={(e) => onFeedbackDraftChange(m.id, e.target.value)}
                      />
                      <button
                        type="button"
                        className="btn ghost small"
                        disabled={feedbackBusy === m.id || busy}
                        onClick={() =>
                          onFeedback(m.id, m.feedback?.rating ?? "down", feedbackDrafts[m.id] ?? "")
                        }
                      >
                        Save note
                      </button>
                    </details>
                  ) : null}
                </div>
              ) : null}
            </article>
          ))}
        </div>

        <div className="chat-disclaimer">
          Research and educational information only — not personalized investment advice.
          MarketPulse is paper-only and never places orders. Verify data and assumptions
          independently.
        </div>

        <form className="form stack chat-composer" onSubmit={onSend}>
          <label className="field">
            <span>
              {readOnly
                ? "Message input (viewer read-only)"
                : recording
                  ? "Recording…"
                  : transcribing
                    ? "Transcribing…"
                    : "Message"}
            </span>
            <textarea
              rows={3}
              name="message"
              placeholder={
                readOnly
                  ? "Viewer role cannot send messages."
                  : recording
                    ? "Speak now, then click Stop & transcribe."
                    : transcribing
                      ? "Converting speech to text…"
                      : "Ask about backtests, costs, data quality or research workflows…"
              }
              value={input}
              disabled={composerDisabled}
              onChange={(e) => onInputChange(e.target.value)}
            />
          </label>
          <div className="row-actions">
            <button
              className="btn primary"
              type="submit"
              disabled={composerDisabled || !input.trim()}
            >
              {busy ? "Thinking…" : "Send"}
            </button>
            {sttEnabled ? (
              recording ? (
                <button
                  className="btn primary"
                  type="button"
                  disabled={transcribing}
                  onClick={onStopRecording}
                >
                  Stop &amp; transcribe
                </button>
              ) : (
                <button
                  className="btn ghost"
                  type="button"
                  disabled={composerDisabled}
                  onClick={onStartRecording}
                >
                  {transcribing ? "Transcribing…" : "Record voice"}
                </button>
              )
            ) : (
              <button className="btn ghost" type="button" disabled>
                Voice input unavailable
              </button>
            )}
          </div>
          <p className="hint">
            {sttEnabled
              ? "Voice notes are transcribed by the STT sidecar (faster-whisper). Review the transcript before sending; it is appended to the input box."
              : "STT_URL is not configured on the API, so voice input is disabled. Text chat still works."}
          </p>
        </form>
      </section>
    </div>
  );
}

export interface AssistantPanelProps {
  enabled: boolean;
  sttEnabled: boolean;
  /** Active tenant id; conversations reload when the workspace changes. */
  workspaceId: string;
  readOnly: boolean;
}

export function AssistantPanel({
  enabled,
  sttEnabled,
  workspaceId,
  readOnly,
}: AssistantPanelProps) {
  const [conversations, setConversations] = useState<AssistantConversation[]>([]);
  const [activeId, setActiveId] = useState<string | null>(null);
  const [detail, setDetail] = useState<ConversationDetail | null>(null);
  const [input, setInput] = useState("");
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [recording, setRecording] = useState(false);
  const [transcribing, setTranscribing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [memory, setMemory] = useState<AssistantMemory[]>([]);
  const [memoryInput, setMemoryInput] = useState("");
  const [memoryBusy, setMemoryBusy] = useState(false);
  const [memoryError, setMemoryError] = useState<string | null>(null);
  const [feedbackDrafts, setFeedbackDrafts] = useState<Record<string, string>>({});
  const [feedbackBusy, setFeedbackBusy] = useState<string | null>(null);

  const recorderRef = useRef<MediaRecorder | null>(null);
  const streamRef = useRef<MediaStream | null>(null);
  const chunksRef = useRef<Blob[]>([]);
  const detailSeqRef = useRef(0);

  const stopVoiceResources = useCallback(() => {
    const rec = recorderRef.current;
    if (rec) {
      rec.ondataavailable = null;
      rec.onstop = null;
      rec.onerror = null;
      try {
        if (rec.state !== "inactive") rec.stop();
      } catch {
        // ignore recorder shutdown errors
      }
      recorderRef.current = null;
    }
    const stream = streamRef.current;
    if (stream) {
      for (const track of stream.getTracks()) track.stop();
      streamRef.current = null;
    }
    chunksRef.current = [];
  }, []);

  useEffect(() => stopVoiceResources, [stopVoiceResources]);

  const loadList = useCallback(
    async (preferId?: string | null) => {
      if (!enabled) return;
      setLoading(true);
      try {
        const convs = await api.listConversations();
        setConversations(convs);
        setActiveId((cur) => {
          const wanted = preferId !== undefined ? preferId : cur;
          if (wanted && convs.some((c) => c.id === wanted)) return wanted;
          return convs.length > 0 ? convs[0].id : null;
        });
        setError(null);
      } catch (err) {
        setConversations([]);
        setActiveId(null);
        setDetail(null);
        setError(errorMessage(err));
      } finally {
        setLoading(false);
      }
    },
    [enabled],
  );

  const loadMemory = useCallback(async () => {
    if (!enabled) return;
    setMemoryError(null);
    try {
      const items = await api.listMemory();
      setMemory(items);
    } catch (err) {
      setMemory([]);
      setMemoryError(errorMessage(err));
    }
  }, [enabled]);

  // Reload conversations and saved memory when the workspace changes or the panel is enabled.
  useEffect(() => {
    if (!enabled) {
      setConversations([]);
      setActiveId(null);
      setDetail(null);
      setMemory([]);
      setMemoryInput("");
      setMemoryError(null);
      setFeedbackDrafts({});
      return;
    }
    stopVoiceResources();
    setRecording(false);
    setTranscribing(false);
    detailSeqRef.current++;
    setDetail(null);
    setActiveId(null);
    setInput("");
    setError(null);
    setNotice(null);
    setFeedbackDrafts({});
    setFeedbackBusy(null);
    setMemoryInput("");
    void loadList(null);
    void loadMemory();
  }, [enabled, workspaceId, loadList, loadMemory, stopVoiceResources]);

  // Fetch the full transcript whenever the active conversation changes.
  useEffect(() => {
    if (!enabled || !activeId) {
      return;
    }
    let cancelled = false;
    const seq = ++detailSeqRef.current;
    void api
      .getConversation(activeId)
      .then((d) => {
        if (cancelled || detailSeqRef.current !== seq) return;
        setDetail(d);
        setFeedbackDrafts((prev) => {
          const next = { ...prev };
          for (const m of d.messages) {
            if (m.feedback?.reason && next[m.id] === undefined) {
              next[m.id] = m.feedback.reason;
            }
          }
          return next;
        });
      })
      .catch((err) => {
        if (cancelled || detailSeqRef.current !== seq) return;
        setError(errorMessage(err));
      });
    return () => {
      cancelled = true;
    };
  }, [activeId, enabled]);

  function handleSelect(id: string) {
    if (id === activeId) return;
    detailSeqRef.current++;
    setDetail(null);
    setError(null);
    setNotice(null);
    setActiveId(id);
  }

  function handleNew() {
    stopVoiceResources();
    setRecording(false);
    detailSeqRef.current++;
    setDetail(null);
    setActiveId(null);
    setInput("");
    setError(null);
    setNotice(null);
  }

  async function handleSend(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setNotice(null);
    const content = input.trim();
    if (!content) return;
    setBusy(true);
    try {
      const res: SendResult = await api.sendMessage(activeId ?? "", content);
      const conv = res.conversation;
      setInput("");
      setConversations((cur) => upsertConversation(cur, conv));
      detailSeqRef.current++;
      setActiveId(conv.id);
      setDetail((prev) => {
        const base =
          prev && prev.id === conv.id ? prev.messages : ([] as AssistantMessage[]);
        return {
          ...conv,
          messages: [...base, res.user_message, res.assistant_message],
        };
      });
      if (res.source === "fallback") {
        setNotice("Answered with the safe rules-based fallback — the LLM service is unavailable.");
      }
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleDelete(conv: AssistantConversation) {
    const label = conv.title || "Untitled chat";
    if (!window.confirm(`Delete conversation "${label}"? This cannot be undone.`)) return;
    setError(null);
    setNotice(null);
    setBusy(true);
    try {
      await api.deleteConversation(conv.id);
      const remaining = conversations.filter((c) => c.id !== conv.id);
      setConversations(remaining);
      if (activeId === conv.id) {
        detailSeqRef.current++;
        setDetail(null);
        setActiveId(remaining.length > 0 ? remaining[0].id : null);
      }
      setNotice(`Deleted "${label}".`);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleAddMemory() {
    const content = memoryInput.trim();
    if (!content) return;
    setMemoryError(null);
    setMemoryBusy(true);
    try {
      const item = await api.addMemory(content);
      setMemory((cur) => [item, ...cur.filter((n) => n.id !== item.id)]);
      setMemoryInput("");
      setNotice("Saved memory note for this workspace.");
    } catch (err) {
      setMemoryError(errorMessage(err));
    } finally {
      setMemoryBusy(false);
    }
  }

  async function handleDeleteMemory(note: AssistantMemory) {
    const label = note.content.length > 60 ? `${note.content.slice(0, 60)}…` : note.content;
    if (!window.confirm(`Delete saved memory "${label}"?`)) return;
    setMemoryError(null);
    setMemoryBusy(true);
    try {
      await api.deleteMemory(note.id);
      setMemory((cur) => cur.filter((n) => n.id !== note.id));
      setNotice("Deleted saved memory note.");
    } catch (err) {
      setMemoryError(errorMessage(err));
    } finally {
      setMemoryBusy(false);
    }
  }

  async function handleFeedback(messageId: string, rating: "up" | "down", reason?: string) {
    setError(null);
    setFeedbackBusy(messageId);
    try {
      const existingReason =
        detail?.messages.find((m) => m.id === messageId)?.feedback?.reason ?? "";
      const fb = await api.submitFeedback(messageId, rating, reason ?? existingReason);
      setDetail((prev) =>
        prev
          ? {
              ...prev,
              messages: prev.messages.map((m) =>
                m.id === messageId ? { ...m, feedback: fb } : m,
              ),
            }
          : prev,
      );
      setFeedbackDrafts((prev) => ({ ...prev, [messageId]: fb.reason ?? "" }));
      setNotice(
        rating === "up"
          ? "Recorded helpful rating for evaluation."
          : "Recorded not-helpful rating for evaluation.",
      );
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setFeedbackBusy(null);
    }
  }

  async function uploadAudio(file: File) {
    setTranscribing(true);
    setError(null);
    setNotice(null);
    try {
      const tr = await api.transcribeAudio(file);
      const text = (tr.text ?? "").trim();
      if (!text) {
        setError("No speech was detected in the recording.");
        return;
      }
      setInput((cur) => {
        const existing = cur.trim();
        return existing ? `${existing} ${text}` : text;
      });
      setNotice(
        tr.language
          ? `Transcribed voice input (${tr.language}). Review it before sending.`
          : "Transcribed voice input. Review it before sending.",
      );
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setTranscribing(false);
    }
  }

  async function handleStartRecording() {
    setError(null);
    setNotice(null);
    if (
      typeof navigator === "undefined" ||
      !navigator.mediaDevices ||
      typeof navigator.mediaDevices.getUserMedia !== "function" ||
      typeof MediaRecorder === "undefined"
    ) {
      setError(
        "Voice recording is not supported in this browser (getUserMedia and MediaRecorder are required).",
      );
      return;
    }
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      streamRef.current = stream;
      const candidates = [
        "audio/webm;codecs=opus",
        "audio/webm",
        "audio/ogg;codecs=opus",
        "audio/ogg",
        "audio/mp4",
      ];
      const mimeType = candidates.find(
        (t) =>
          typeof MediaRecorder.isTypeSupported === "function" &&
          MediaRecorder.isTypeSupported(t),
      );
      const rec = mimeType
        ? new MediaRecorder(stream, { mimeType })
        : new MediaRecorder(stream);
      chunksRef.current = [];
      rec.ondataavailable = (ev) => {
        if (ev.data && ev.data.size > 0) chunksRef.current.push(ev.data);
      };
      rec.onerror = () => {
        stopVoiceResources();
        setRecording(false);
        setError("Audio recording failed.");
      };
      rec.onstop = () => {
        const captured = chunksRef.current;
        chunksRef.current = [];
        const { ext, type } = audioExtension(rec.mimeType || mimeType || "audio/webm");
        if (recorderRef.current === rec) recorderRef.current = null;
        const st = streamRef.current;
        if (st) {
          for (const track of st.getTracks()) track.stop();
          if (streamRef.current === st) streamRef.current = null;
        }
        setRecording(false);
        const blob = new Blob(captured, { type });
        if (blob.size === 0) {
          setError("No audio was captured. Try recording again.");
          return;
        }
        void uploadAudio(new File([blob], `voice.${ext}`, { type }));
      };
      recorderRef.current = rec;
      rec.start();
      setRecording(true);
    } catch (err) {
      stopVoiceResources();
      setRecording(false);
      if (err instanceof Error && (err.name === "NotAllowedError" || err.name === "SecurityError")) {
        setError("Microphone permission was denied or blocked by the browser.");
      } else {
        setError(errorMessage(err));
      }
    }
  }

  function handleStopRecording() {
    const rec = recorderRef.current;
    if (!rec) {
      setRecording(false);
      return;
    }
    try {
      if (rec.state !== "inactive") rec.stop();
    } catch {
      stopVoiceResources();
      setRecording(false);
    }
  }

  return (
    <AssistantPanelView
      enabled={enabled}
      conversations={conversations}
      activeId={activeId}
      detail={detail}
      input={input}
      loading={loading}
      busy={busy}
      recording={recording}
      transcribing={transcribing}
      error={error}
      notice={notice}
      readOnly={readOnly}
      sttEnabled={sttEnabled}
      memory={memory}
      memoryInput={memoryInput}
      memoryBusy={memoryBusy}
      memoryError={memoryError}
      feedbackDrafts={feedbackDrafts}
      feedbackBusy={feedbackBusy}
      onInputChange={setInput}
      onSend={(e) => void handleSend(e)}
      onSelect={handleSelect}
      onNew={handleNew}
      onDelete={(c) => void handleDelete(c)}
      onRefresh={() => {
        void loadList(activeId ?? undefined);
        void loadMemory();
      }}
      onStartRecording={() => void handleStartRecording()}
      onStopRecording={handleStopRecording}
      onMemoryInputChange={setMemoryInput}
      onAddMemory={() => void handleAddMemory()}
      onDeleteMemory={(note) => void handleDeleteMemory(note)}
      onFeedback={(id, rating, reason) => void handleFeedback(id, rating, reason)}
      onFeedbackDraftChange={(id, value) =>
        setFeedbackDrafts((prev) => ({ ...prev, [id]: value }))
      }
    />
  );
}
