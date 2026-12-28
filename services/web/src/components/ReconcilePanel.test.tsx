import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { ReconcileReportView, TradebookImportView } from "./ReconcilePanel";
import type {
  ChargeBreakdown,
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

const trip = (over: Partial<RoundTrip> = {}): RoundTrip => {
  const gross = over.gross_pnl ?? 37.5;
  const charges = over.charges ?? 0;
  return {
    symbol: "RELIANCE",
    side: "long",
    entry_ts: 1777261500,
    exit_ts: 1777263300,
    qty: 10,
    entry_price: 101,
    exit_price: 104.75,
    gross_pnl: gross,
    charges,
    net_pnl: gross - charges,
    entry_fills: 1,
    exit_fills: 1,
    ...over,
  };
};

const report: ReconcileReport = {
  version: "reconcile-v2",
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
      actual_charges: 0,
      actual_net_pnl: 37.5,
      costs_diff: -5,
      net_diff: -7.5,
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
      actual_charges: 0,
      actual_net_pnl: 20,
      costs_diff: -5,
      net_diff: -25,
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
  charges_included: false,
  fills_with_charges: 0,
  actual_fill_charges: 0,
  total_expected_costs: 15,
  total_charges_diff: 0,
  total_expected_net: 10,
  total_actual_charges: 0,
  total_actual_net: 57.5,
  total_net_diff: 47.5,
  matched_expected_costs: 15,
  matched_expected_net: 10,
  matched_actual_charges: 0,
  matched_actual_net: 57.5,
  matched_costs_diff: -15,
  matched_net_diff: 47.5,
  warnings: ["ignored 1 fill(s) for other symbols in the import: TCS"],
  assumptions: [
    "P&L comparison is gross (exit - entry) x qty; broker charges are not part of the actual side, so net_pnl is not compared.",
    "bps = diff / expected price x 10,000; averages are quantity-weighted over matched pairs.",
  ],
};

const actualBreakdown: ChargeBreakdown = {
  brokerage: 10,
  stt: 8,
  exchange_txn: 2,
  stamp_duty: 1,
  sebi_fee: 0.1,
  gst: 3.9,
  total: 25,
};

const runBreakdown = {
  brokerage: 6,
  stt: 4,
  exchange_txn: 2,
  stamp_duty: 1,
  sebi_fee: 0.2,
  gst: 1.8,
};

const charged: ReconcileReport = {
  ...report,
  charges_included: true,
  fills_with_charges: 2,
  actual_fill_charges: 25,
  actual_charge_breakdown: actualBreakdown,
  total_expected_costs: 15,
  total_charges_diff: 10,
  run_cost_breakdown: runBreakdown,
  total_expected_net: 10,
  total_actual_charges: 25,
  total_actual_net: 32.5,
  total_net_diff: 22.5,
  matched_expected_costs: 15,
  matched_expected_net: 10,
  matched_actual_charges: 25,
  matched_actual_net: 32.5,
  matched_costs_diff: 10,
  matched_net_diff: 22.5,
  pairs: [
    {
      ...report.pairs[0],
      actual: trip({ charges: 14 }),
      actual_charges: 14,
      actual_net_pnl: 23.5,
      costs_diff: 9,
      net_diff: -21.5,
    },
    {
      ...report.pairs[1],
      actual: trip({
        side: "short",
        entry_ts: 1777265100,
        exit_ts: 1777266900,
        qty: 5,
        entry_price: 200,
        exit_price: 196,
        gross_pnl: 20,
        charges: 11,
      }),
      actual_charges: 11,
      actual_net_pnl: 9,
      costs_diff: 6,
      net_diff: -36,
    },
  ],
  warnings: [
    "charge comparison covers all fills and trades, not only matched pairs (unmatched trades or open positions present)",
  ],
  assumptions: [
    "Gross P&L comparison is (exit - entry) x qty; net P&L comparison uses actual fill charges when the import carries charge columns (see charges_included).",
    "Actual net P&L = gross P&L - allocated charges; costs diff = actual charges - expected costs; net diff = actual net P&L - expected net P&L.",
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
    expect(html).toContain("reconcile-v2");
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
    // Without charge columns the net comparison is explicitly unavailable
    expect(html).not.toContain("Net Δ</th>");
    expect(html).not.toContain("Costs Δ</th>");
    expect(html).not.toContain("Charges &amp; net P&amp;L");
    expect(html).toContain("net P&amp;L comparison is unavailable");
    // Warnings and assumptions
    expect(html).toContain("ignored 1 fill(s) for other symbols in the import: TCS");
    expect(html).toContain("broker charges are not part of the actual side");
    expect(html).not.toContain("Unmatched expected trades");
    expect(html).not.toContain("Unmatched actual round trips");
  });

  it("renders charges and net P&L comparison when charges are included", () => {
    const html = renderToStaticMarkup(<ReconcileReportView report={charged} />);
    expect(html).toContain("reconcile-v2");
    expect(html).toContain("fully matched");
    // Net and charge stat cards
    expect(html).toContain("Net diff (matched)");
    expect(html).toContain("+22.50");
    expect(html).toContain("Total charges diff");
    expect(html).toContain("+10.00");
    expect(html).toContain("25.00 actual vs 15.00 modelled");
    // Pair table gains cost/net columns and populates them per pair
    expect(html).toContain(">Costs Δ</th>");
    expect(html).toContain(">Net Δ</th>");
    expect(html).toContain(">+9.00</td>");
    expect(html).toContain(">-21.50</td>");
    expect(html).toContain(">+6.00</td>");
    expect(html).toContain(">-36.00</td>");
    expect(html).toContain("actual charges 14.00 − expected costs 5.00");
    expect(html).toContain("actual net +23.50 − expected net +45.00");
    expect(html).toContain("Net: expected +10.00 · actual +32.50 · Δ +22.50");
    // Charges and net P&L section with component comparison
    expect(html).toContain("Charges &amp; net P&amp;L");
    expect(html).toContain("2 of 2");
    expect(html).toContain(">Brokerage</td>");
    expect(html).toContain(">STT / CTT</td>");
    expect(html).toContain(">Exchange txn</td>");
    expect(html).toContain(">Stamp duty</td>");
    expect(html).toContain(">SEBI fee</td>");
    expect(html).toContain(">GST</td>");
    expect(html).toContain(">6.00</td>");
    expect(html).toContain(">10.00</td>");
    expect(html).toContain(">+4.00</td>");
    expect(html).toContain(">1.80</td>");
    expect(html).toContain(">3.90</td>");
    expect(html).toContain(">+2.10</td>");
    expect(html).toContain(">Total</td>");
    expect(html).toContain(">15.00</td>");
    expect(html).toContain(">25.00</td>");
    expect(html).toContain("Component deltas are actual − modelled");
    // Warnings and scope note
    expect(html).toContain("charge comparison covers all fills and trades");
    expect(html).not.toContain("net P&amp;L comparison is unavailable");
  });

  it("renders charges and net on unmatched actual trips when included", () => {
    const html = renderToStaticMarkup(
      <ReconcileReportView
        report={{
          ...charged,
          unmatched_actual: 1,
          unmatched_actual_trips: [
            trip({
              side: "short",
              qty: 5,
              entry_price: 102,
              exit_price: 106,
              gross_pnl: -20,
              charges: 4,
            }),
          ],
        }}
      />,
    );
    expect(html).toContain("Unmatched actual round trips (1)");
    expect(html).toContain('<th class="num">Charges</th>');
    expect(html).toContain('<th class="num">Net</th>');
    expect(html).toContain(">4.00</td>");
    expect(html).toContain(">-24.00</td>");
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
    charges_included: false,
    total_charges: 0,
    fills,
  };

  const chargedFills: Fill[] = [
    {
      ...fills[0],
      charges: {
        brokerage: 5,
        stt: 0,
        exchange_txn: 2,
        stamp_duty: 1,
        sebi_fee: 0.1,
        gst: 1.26,
        total: 9.36,
      },
    },
    {
      ...fills[1],
      charges: {
        brokerage: 5,
        stt: 7,
        exchange_txn: 2,
        stamp_duty: 0,
        sebi_fee: 0.1,
        gst: 1.26,
        total: 15.36,
      },
    },
  ];
  const impCharged: TradebookImport = {
    ...imp,
    charges_included: true,
    total_charges: 24.72,
    fills: chargedFills,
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
    // Charge-free imports keep the charges column and summary hidden.
    expect(html).not.toContain("Charges</th>");
    expect(html).not.toContain("charges total");
  });

  it("renders imported fill charges when the tradebook carried them", () => {
    const html = renderToStaticMarkup(<TradebookImportView imp={impCharged} />);
    expect(html).toContain("Charges");
    expect(html).toContain("₹24.72");
    expect(html).toContain("2 of 2 fills carry charges");
    expect(html).toContain('<th class="num">Charges</th>');
    expect(html).toContain(">9.36</td>");
    expect(html).toContain(">15.36</td>");
    expect(html).toContain("brokerage 5.00 · STT/CTT 7.00 · exchange 2.00");
    expect(html).toContain("charges total 24.72");

    // Partially charged imports show a dash for fills without charges.
    const partialHtml = renderToStaticMarkup(
      <TradebookImportView
        imp={{ ...impCharged, fills: [chargedFills[0], fills[1]] }}
      />,
    );
    expect(partialHtml).toContain("1 of 2 fills carry charges");
    expect(partialHtml).toContain("no charges on this fill");
    expect(partialHtml).toContain(">—</td>");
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
