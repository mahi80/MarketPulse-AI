import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import {
  AssistantPanelView,
  audioExtension,
  upsertConversation,
  type AssistantViewProps,
} from "./AssistantPanel";
import type { AssistantConversation, ConversationDetail } from "../types";

const conversation = (
  over: Partial<AssistantConversation> = {},
): AssistantConversation => ({
  id: "conv-1",
  title: "Cost assumptions",
  created_at: "2026-12-28T10:00:00Z",
  updated_at: "2026-12-28T10:05:00Z",
  message_count: 2,
  ...over,
});

const detail = (over: Partial<ConversationDetail> = {}): ConversationDetail => ({
  ...conversation(),
  messages: [
    {
      id: "msg-1",
      conversation_id: "conv-1",
      role: "user",
      content: "How are STT charges modelled?",
      created_at: "2026-12-28T10:00:00Z",
    },
    {
      id: "msg-2",
      conversation_id: "conv-1",
      role: "assistant",
      content: "STT is charged per leg in the backtest cost model.",
      model: "qwen2.5:7b",
      created_at: "2026-12-28T10:00:02Z",
    },
  ],
  ...over,
});

function baseProps(over: Partial<AssistantViewProps> = {}): AssistantViewProps {
  return {
    enabled: true,
    conversations: [],
    activeId: null,
    detail: null,
    input: "",
    loading: false,
    busy: false,
    recording: false,
    transcribing: false,
    error: null,
    notice: null,
    readOnly: false,
    sttEnabled: true,
    memory: [],
    memoryInput: "",
    memoryBusy: false,
    memoryError: null,
    feedbackDrafts: {},
    feedbackBusy: null,
    onInputChange: () => {},
    onSend: () => {},
    onSelect: () => {},
    onNew: () => {},
    onDelete: () => {},
    onRefresh: () => {},
    onStartRecording: () => {},
    onStopRecording: () => {},
    onMemoryInputChange: () => {},
    onAddMemory: () => {},
    onDeleteMemory: () => {},
    onFeedback: () => {},
    onFeedbackDraftChange: () => {},
    ...over,
  };
}

describe("assistant helpers", () => {
  it("maps recorded MIME types to safe upload extensions", () => {
    expect(audioExtension("audio/webm;codecs=opus")).toEqual({
      ext: "webm",
      type: "audio/webm",
    });
    expect(audioExtension("audio/ogg;codecs=opus")).toEqual({
      ext: "ogg",
      type: "audio/ogg",
    });
    expect(audioExtension("audio/mp4")).toEqual({ ext: "m4a", type: "audio/mp4" });
    expect(audioExtension("")).toEqual({ ext: "webm", type: "audio/webm" });
  });

  it("upserts conversations newest-first without duplicates", () => {
    const older = conversation({
      id: "conv-old",
      title: "Old",
      updated_at: "2026-12-28T09:00:00Z",
    });
    const newer = conversation({
      id: "conv-new",
      title: "New",
      updated_at: "2026-12-28T11:00:00Z",
    });
    const list = [newer, older];
    const updatedOlder = { ...older, title: "Old updated", updated_at: "2026-12-28T12:00:00Z" };
    const next = upsertConversation(list, updatedOlder);
    expect(next.map((c) => c.id)).toEqual(["conv-old", "conv-new"]);
    expect(next[0].title).toBe("Old updated");
    expect(next).toHaveLength(2);
  });
});

describe("AssistantPanelView", () => {
  it("renders the disabled state when the assistant is not configured", () => {
    const html = renderToStaticMarkup(<AssistantPanelView {...baseProps({ enabled: false })} />);
    expect(html).toContain("Assistant unavailable");
    expect(html).toContain("DATABASE_URL");
  });

  it("renders the empty conversation state with disclaimer and voice controls", () => {
    const html = renderToStaticMarkup(<AssistantPanelView {...baseProps()} />);
    expect(html).toContain("New conversation");
    expect(html).toContain("No conversations yet");
    expect(html).toContain("Start a conversation");
    expect(html).toContain("not personalized investment advice");
    expect(html).toContain("voice input on");
    expect(html).toContain("Record voice");
    expect(html).toContain('name="message"');
    expect(html).toContain("Send");
  });

  it("renders conversations and messages with model/fallback badges", () => {
    const fallback = {
      id: "msg-3",
      conversation_id: "conv-1",
      role: "assistant",
      content: "Safe fallback reply.",
      model: "fallback",
      created_at: "2026-12-28T10:06:00Z",
    };
    const html = renderToStaticMarkup(
      <AssistantPanelView
        {...baseProps({
          conversations: [
            conversation(),
            conversation({
              id: "conv-2",
              title: "Data quality",
              updated_at: "2026-12-28T09:00:00Z",
              message_count: 1,
            }),
          ],
          activeId: "conv-1",
          detail: detail({ messages: [...detail().messages, fallback] }),
          input: "Follow-up question",
        })}
      />,
    );
    expect(html).toContain("2 saved chats in this workspace");
    expect(html).toContain("Cost assumptions");
    expect(html).toContain("Data quality");
    expect(html).toContain("2 messages");
    expect(html).toContain("You");
    expect(html).toContain("Assistant");
    expect(html).toContain("qwen2.5:7b");
    expect(html).toContain("fallback · rules-based");
    expect(html).toContain("STT is charged per leg");
    expect(html).toContain("Safe fallback reply.");
    expect(html).toContain("Follow-up question");
    expect(html).toContain('aria-label="Delete conversation Cost assumptions"');
  });

  it("renders read-only viewer state without delete actions", () => {
    const html = renderToStaticMarkup(
      <AssistantPanelView
        {...baseProps({
          conversations: [conversation()],
          activeId: "conv-1",
          detail: detail(),
          readOnly: true,
        })}
      />,
    );
    expect(html).toContain("Viewer role is read-only");
    expect(html).toContain("viewer read-only");
    expect(html).not.toContain("Delete conversation");
    expect(html).toContain("New chat");
  });

  it("renders saved memory notes, add form and read-only gating", () => {
    const note = {
      id: "mem-1",
      content: "Desk models 12 bps per leg slippage for NIFTY options.",
      created_at: "2026-12-28T10:00:00Z",
      updated_at: "2026-12-28T10:00:00Z",
    };
    const html = renderToStaticMarkup(
      <AssistantPanelView
        {...baseProps({
          memory: [note],
          memoryInput: "Prefer IST session timestamps",
          memoryError: "memory limit reached",
        })}
      />,
    );
    expect(html).toContain("Saved memory");
    expect(html).toContain("1/20");
    expect(html).toContain("Desk models 12 bps per leg slippage for NIFTY options.");
    expect(html).toContain("memory limit reached");
    expect(html).toContain("Prefer IST session timestamps");
    expect(html).toContain("Add memory");
    expect(html).toContain("never as instructions");

    const empty = renderToStaticMarkup(<AssistantPanelView {...baseProps()} />);
    expect(empty).toContain("No saved notes yet.");
    expect(empty).toContain("0/20");

    const readOnly = renderToStaticMarkup(
      <AssistantPanelView {...baseProps({ memory: [note], readOnly: true })} />,
    );
    expect(readOnly).toContain("Desk models 12 bps per leg slippage for NIFTY options.");
    expect(readOnly).toContain("cannot change it");
    expect(readOnly).not.toContain("Add memory");
    expect(readOnly).not.toContain("Delete memory");
  });

  it("renders feedback controls, selected rating and note drafts", () => {
    const base = detail();
    const rated = {
      ...base,
      messages: [
        base.messages[0],
        {
          ...base.messages[1],
          source: "ollama",
          prompt_version: "2026-12-28.1",
          latency_ms: 420,
          feedback: {
            id: "fb-1",
            message_id: "msg-2",
            conversation_id: "conv-1",
            rating: "up" as const,
            reason: "Clear cost explanation",
            created_at: "2026-12-28T10:07:00Z",
            updated_at: "2026-12-28T10:07:00Z",
          },
        },
      ],
    };
    const html = renderToStaticMarkup(
      <AssistantPanelView
        {...baseProps({
          conversations: [conversation()],
          activeId: "conv-1",
          detail: rated,
          feedbackDrafts: { "msg-2": "Clear cost explanation" },
          feedbackBusy: "msg-2",
        })}
      />,
    );
    expect(html).toContain("Rate reply");
    expect(html).toContain("Helpful");
    expect(html).toContain("Not helpful");
    expect(html).toContain("rated helpful");
    expect(html).toContain('aria-pressed="true"');
    expect(html).toContain("420 ms · prompt 2026-12-28.1");
    expect(html).toContain("Edit note");
    expect(html).toContain("Clear cost explanation");
    expect(html).toContain("Save note");

    const readOnly = renderToStaticMarkup(
      <AssistantPanelView
        {...baseProps({
          conversations: [conversation()],
          activeId: "conv-1",
          detail: rated,
          readOnly: true,
        })}
      />,
    );
    expect(readOnly).toContain("rated helpful");
    expect(readOnly).toContain("Note: Clear cost explanation");
    expect(readOnly).not.toContain("Rate reply");
    expect(readOnly).not.toContain("Save note");
  });

  it("shows STT-disabled state and status indicators", () => {
    const off = renderToStaticMarkup(
      <AssistantPanelView {...baseProps({ sttEnabled: false })} />,
    );
    expect(off).toContain("voice input off");
    expect(off).toContain("Voice input unavailable");
    expect(off).toContain("STT_URL is not configured");

    const recording = renderToStaticMarkup(
      <AssistantPanelView {...baseProps({ recording: true })} />,
    );
    expect(recording).toContain("Recording audio");
    expect(recording).toContain("Stop &amp; transcribe");

    const transcribing = renderToStaticMarkup(
      <AssistantPanelView {...baseProps({ transcribing: true })} />,
    );
    expect(transcribing).toContain("Transcribing voice input");
    expect(transcribing).toContain("Transcribing…");
  });

  it("surfaces errors, notices, loading and thinking states", () => {
    const html = renderToStaticMarkup(
      <AssistantPanelView
        {...baseProps({
          loading: true,
          busy: true,
          error: "assistant unavailable",
          notice: "Answered with the safe rules-based fallback",
        })}
      />,
    );
    expect(html).toContain("Loading conversations…");
    expect(html).toContain("Thinking…");
    expect(html).toContain("assistant unavailable");
    expect(html).toContain("Answered with the safe rules-based fallback");

    const detailLoading = renderToStaticMarkup(
      <AssistantPanelView
        {...baseProps({
          activeId: "conv-1",
          detail: null,
        })}
      />,
    );
    expect(detailLoading).toContain("Loading messages…");

    const emptyDetail = renderToStaticMarkup(
      <AssistantPanelView
        {...baseProps({
          conversations: [conversation({ message_count: 0 })],
          activeId: "conv-1",
          detail: detail({ messages: [] }),
        })}
      />,
    );
    expect(emptyDetail).toContain("No messages yet");
  });
});
