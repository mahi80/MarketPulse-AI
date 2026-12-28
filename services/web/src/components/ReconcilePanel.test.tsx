import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { ReconcileReportView, TradebookImportView } from "./ReconcilePanel";
import type {
  Fill,
  ReconcileReport,
  RoundTrip,
  Trade,
  TradebookImport,
} from "../types";

const trade = (over: Partial<Trade> = {}): Trade => ({
  entry_ts: 1777261500,
  entry_price: 100,
  exit_ts: 1777263300,
  exit_price: 105,
  qty: 10,
  gross_pnl: 50,
  costs: 5,
  entry_cost: 2.5,
  exit_cost: 2.5,
  fills: 2,
  net_pnl: 45,
  ...over,
});

const trip = (over: Partial<RoundTrip> = {}): RoundTrip => ({
  symbol: "RELIANCE",
  side: "long",
  entry_ts: 1777261500,
  exit_ts: 1777263300,
  qty: 10,
  entry_price: 101,
  exit_price: 104.75,
  gross_pnl: 37.5,
  entry_fills: 1,
  exit_fills: 1,
  ...over,
});

const report: ReconcileReport = {
  version: "reconcile-v1",
  run_id: "run-42",
  import_id: "tb-20261228T101500Z-1a2b3c4d",
  symbol: "RELIANCE",
  actual_fills: 2,
  other_symbol_fills: 1,
  other_symbols: ["TCS"],
  expected_trades: 2,
  actual_trades: 2,
  matched: 2,
  unmatched_expected: 0,
  unmatched_actual: 0,
  open_qty: 0,
  pairs: [
    {
      index: 0,
      expected: trade(),
      actual: trip(),
      entry_diff: 1,
      exit_diff: -0.25,
      entry_diff_bps: 100,
      exit_diff_bps: -23.80952380952381,
      qty_diff: 0,
      gross_diff: -12.5,
      entry_ts_diff: 0,
      exit_ts_diff: 0,
    },
    {
      index: 1,
      expected: trade({
        entry_ts: 1777265100,
        entry_price: 200,
        exit_ts: 1777266900,
        exit_price: 195,
        qty: 5,
        gross_pnl: -25,
      }),
      actual: trip({
        side: "short",
        entry_ts: 1777265100,
        exit_ts: 1777266900,
        qty: 5,
        entry_price: 200,
        exit_price: 196,
        gross_pnl: 20,
      }),
      entry_diff: 0,
      exit_diff: 1,
      entry_diff_bps: 0,
      exit_diff_bps: 51.28205128205128,
      qty_diff: 0,
      gross_diff: 45,
      entry_ts_diff: 60,
      exit_ts_diff: -60,
    },
  ],
  unmatched_expected_trades: [],
  unmatched_actual_trips: [],
  total_expected_gross: 25,
  total_actual_gross: 57.5,
  total_gross_diff: 32.5,
  matched_expected_gross: 25,
  matched_actual_gross: 57.5,
  matched_gross_diff: 32.5,
  avg_entry_diff_bps: 66.66666666666667,
  avg_exit_diff_bps: -6.666666666666667,
  warnings: ["ignored 1 fill(s) for other symbols in the import: TCS"],
  assumptions: [
    "P&L comparison is gross (exit - entry) x qty; broker charges are not part of the actual side, so net_pnl is not compared.",
    "bps = diff / expected price x 10,000; averages are quantity-weighted over matched pairs.",
  ],
};

const partial: ReconcileReport = {
  ...report,
  pairs: [],
  matched: 0,
  expected_trades: 1,
  actual_trades: 1,
  unmatched_expected: 1,
  unmatched_actual: 1,
  open_qty: 2.5,
  total_expected_gross: 50,
  total_actual_gross: -20,
  total_gross_diff: -70,
  matched_expected_gross: 0,
  matched_actual_gross: 0,
  matched_gross_diff: 0,
  avg_entry_diff_bps: 0,
  avg_exit_diff_bps: 0,
  unmatched_expected_trades: [trade()],
  unmatched_actual_trips: [
    trip({ side: "short", entry_price: 102, exit_price: 106, gross_pnl: -20, entry_fills: 2, exit_fills: 1 }),
  ],
  warnings: [
    "1 expected trade(s) have no actual round trip",
    "1 actual round trip(s) have no expected backtest trade",
  ],
};

describe("ReconcileReportView", () => {
  it("renders a fully matched report with pairs, diffs, warnings and assumptions", () => {
    const html = renderToStaticMarkup(<ReconcileReportView report={report} />);
    expect(html).toContain("Fill reconciliation");
    expect(html).toContain("fully matched");
    expect(html).toContain("<code>run-42</code>");
    expect(html).toContain("<code>tb-20261228T101500Z-1a2b3c4d</code>");
    expect(html).toContain("reconcile-v1");
    // Stat cards
    expect(html).toContain("2 expected · 2 actual");
    expect(html).toContain("+66.7 bps");
    expect(html).toContain("-6.7 bps");
    expect(html).toContain("+32.50");
    expect(html).toContain("Matched pairs (2)");
    // Pair 1: actual entry 101 vs expected 100, exit 104.75 vs 105
    expect(html).toContain(">101.00</td>");
    expect(html).toContain(">104.75</td>");
    expect(html).toContain("diff +1.00");
    expect(html).toContain("diff -0.25");
    expect(html).toContain(">+100.0</td>");
    expect(html).toContain(">-23.8</td>");
    expect(html).toContain(">-12.50</td>");
    // Pair 2: short side, +45 gross diff, +/-60s timestamp shifts
    expect(html).toContain(">short</span>");
    expect(html).toContain(">+45.00</td>");
    expect(html).toContain(">+60 / -60</td>");
    // Totals and provenance
    expect(html).toContain("Matched gross diff");
    expect(html).toContain("(+1 other symbol)");
    // Warnings and assumptions
    expect(html).toContain("ignored 1 fill(s) for other symbols in the import: TCS");
    expect(html).toContain("broker charges are not part of the actual side");
    expect(html).not.toContain("Unmatched expected trades");
    expect(html).not.toContain("Unmatched actual round trips");
  });

  it("renders a partial match with unmatched trades, open qty and warnings", () => {
    const html = renderToStaticMarkup(<ReconcileReportView report={partial} />);
    expect(html).toContain("no matched trades");
    expect(html).toContain("No trades were paired");
    expect(html).toContain("1 expected · 1 actual");
    expect(html).toContain("Unmatched expected trades (1)");
    expect(html).toContain("Unmatched actual round trips (1)");
    expect(html).toContain("2 / 1");
    expect(html).toContain("left open — ignored");
    expect(html).toContain(">2.50</div>");
    expect(html).toContain("1 expected trade(s) have no actual round trip");
    expect(html).toContain(">-70.00</div>");
    expect(html).not.toContain("fully matched");
  });

  it("flags unmatched counts on an otherwise matched report", () => {
    const html = renderToStaticMarkup(
      <ReconcileReportView
        report={{
          ...report,
          unmatched_expected: 1,
          unmatched_expected_trades: [trade({ entry_price: 300, exit_price: 310 })],
        }}
      />,
    );
    expect(html).toContain("partial match");
    expect(html).toContain("1 expected · 0 actual");
    expect(html).toContain("Unmatched expected trades (1)");
    expect(html).not.toContain("fully matched");
  });
});

describe("TradebookImportView", () => {
  const fills: Fill[] = [
    {
      ts: 1777261500,
      symbol: "RELIANCE",
      side: "buy",
      qty: 10,
      price: 985.5,
      order_id: "O1",
      trade_id: "T1",
      exchange: "NSE",
    },
    {
      ts: 1777270500,
      symbol: "RELIANCE",
      side: "sell",
      qty: 10,
      price: 990.25,
      order_id: "O2",
      trade_id: "T2",
      exchange: "NSE",
    },
  ];
  const imp: TradebookImport = {
    import_id: "tb-20261228T101500Z-1a2b3c4d",
    imported_at: "2026-12-28T10:15:00Z",
    actor: "api",
    source: "zerodha",
    file_name: "tradebook.csv",
    rows: 3,
    accepted: 2,
    duplicates: 1,
    first_ts: 1777261500,
    last_ts: 1777270500,
    symbols: ["RELIANCE"],
    fills,
  };

  it("renders import provenance, counts and normalized fills", () => {
    const html = renderToStaticMarkup(<TradebookImportView imp={imp} />);
    expect(html).toContain("Tradebook import");
    expect(html).toContain("tb-20261228T101500Z-1a2b3c4d");
    expect(html).toContain("zerodha");
    expect(html).toContain("tradebook.csv");
    expect(html).toContain("by api");
    expect(html).toContain("2 fills");
    expect(html).toContain(">3</div>");
    expect(html).toContain("same trade_id dropped");
    expect(html).toContain("Normalized fills (2)");
    expect(html).toContain(">RELIANCE</span>");
    expect(html).toContain(">buy</span>");
    expect(html).toContain(">sell</span>");
    expect(html).toContain(">985.50</td>");
    expect(html).toContain(">990.25</td>");
    expect(html).toContain(">O1</td>");
    expect(html).toContain(">T2</td>");
    expect(html).toContain(">NSE</td>");
    expect(html).toContain("2 fills in file order");
    expect(html).not.toContain("showing first");
  });

  it("caps the fills table at 200 rows", () => {
    const many = Array.from({ length: 201 }, (_, i) => ({
      ...fills[0],
      ts: 1777261500 + i * 60,
      trade_id: `T${i + 1}`,
    }));
    const html = renderToStaticMarkup(
      <TradebookImportView
        imp={{ ...imp, rows: 201, accepted: 201, duplicates: 0, fills: many }}
      />,
    );
    expect(html).toContain("201 fills");
    expect(html).toContain("Normalized fills (201)");
    expect(html).toContain("showing first 200");
    expect(html).not.toContain(">T201</td>");
  });
});
