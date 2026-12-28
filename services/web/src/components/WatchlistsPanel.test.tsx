import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { parseSymbols, WatchlistsPanelView, type WatchlistsViewProps } from "./WatchlistsPanel";
import type { SymbolInfo, Watchlist } from "../types";

const watchlist = (over: Partial<Watchlist> = {}): Watchlist => ({
  id: "wl-20261228T093000Z-1a2b3c4d",
  created_at: "2026-12-28T09:30:00Z",
  updated_at: "2026-12-28T09:30:00Z",
  revision: 1,
  actor: "trader",
  name: "F&O Focus",
  description: "liquid names",
  symbols: ["NIFTY", "RELIANCE"],
  ...over,
});

const stored: SymbolInfo[] = [
  { symbol: "NIFTY", count: 120, first_ts: 1777261500, last_ts: 1777347900 },
];

function baseProps(over: Partial<WatchlistsViewProps> = {}): WatchlistsViewProps {
  return {
    watchlists: [],
    symbols: [],
    form: { name: "", description: "", symbols: "" },
    editingId: null,
    busy: false,
    listError: null,
    formError: null,
    notice: null,
    onFormChange: () => {},
    onSubmit: () => {},
    onEdit: () => {},
    onCancelEdit: () => {},
    onDelete: () => {},
    onRefresh: () => {},
    ...over,
  };
}

describe("parseSymbols", () => {
  it("splits on commas/whitespace, uppercases and drops empties", () => {
    expect(parseSymbols(" nifty, reliance\nbanknifty  ,, tcs ")).toEqual([
      "NIFTY",
      "RELIANCE",
      "BANKNIFTY",
      "TCS",
    ]);
    expect(parseSymbols("   ")).toEqual([]);
  });
});

describe("WatchlistsPanelView", () => {
  it("renders the empty state and create form", () => {
    const html = renderToStaticMarkup(<WatchlistsPanelView {...baseProps()} />);
    expect(html).toContain("New watchlist");
    expect(html).toContain("Create watchlist");
    expect(html).toContain("No watchlists yet");
    expect(html).toContain("0 watchlists");
    expect(html).toContain('name="symbols"');
  });

  it("renders saved watchlists with symbol coverage badges", () => {
    const html = renderToStaticMarkup(
      <WatchlistsPanelView
        {...baseProps({ watchlists: [watchlist()], symbols: stored })}
      />,
    );
    expect(html).toContain("F&amp;O Focus");
    expect(html).toContain("liquid names");
    expect(html).toContain("rev 1");
    expect(html).toContain("trader");
    expect(html).toContain("NIFTY");
    expect(html).toContain("120 bars");
    expect(html).toContain("RELIANCE");
    expect(html).toContain("no bars");
    expect(html).toContain("1 watchlist<");
    expect(html).toContain("Watchlists");
    expect(html).toContain("Unique symbols");
    expect(html).toContain(">2</span>");
    // One of the two unique symbols is covered by stored bars.
    expect(html).toContain(">1</span>");
    expect(html).toContain("Edit");
    expect(html).toContain("Delete");
  });

  it("shows the edit state with cancel and save actions", () => {
    const wl = watchlist();
    const html = renderToStaticMarkup(
      <WatchlistsPanelView
        {...baseProps({
          watchlists: [wl],
          symbols: stored,
          editingId: wl.id,
          form: { name: "F&O Focus", description: "liquid names", symbols: "NIFTY, RELIANCE" },
        })}
      />,
    );
    expect(html).toContain("Edit watchlist");
    expect(html).toContain("Save watchlist");
    expect(html).toContain("Cancel");
    expect(html).toContain('value="F&amp;O Focus"');
    expect(html).toContain(">NIFTY, RELIANCE</textarea>");
  });

  it("surfaces list and form errors plus notices", () => {
    const html = renderToStaticMarkup(
      <WatchlistsPanelView
        {...baseProps({
          listError: "failed to list",
          formError: "name is required",
          notice: "Created Main.",
        })}
      />,
    );
    expect(html).toContain("failed to list");
    expect(html).toContain("name is required");
    expect(html).toContain("Created Main.");
  });
});
