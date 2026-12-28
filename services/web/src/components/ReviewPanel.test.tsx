import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { ReviewView } from "./ReviewPanel";
import type { ReconcileReport, Review, RoundTrip, Trade } from "../types";

const trade = (over: Partial<Trade> = {}): Trade => ({
  entry_ts: 1777261500,
  entry_price: 100,
  exit_ts: 1777263300,
  exit_price: 105,
  qty: 10,
  gross_pnl: 50,
  costs: 20,
  entry_cost: 9,
  exit_cost: 11,
  fills: 2,
  net_pnl: 30,
  ...over,
});

const trip = (over: Partial<RoundTrip> = {}): RoundTrip => ({
  symbol: "RELIANCE",
  side: "long",
  entry_ts: 1777261500,
  exit_ts: 1777263300,
  qty: 10,
  entry_price: 101,
  exit_price: 105.5,
  gross_pnl: 45,
  charges: 24.72,
  net_pnl: 20.28,
  entry_fills: 1,
  exit_fills: 1,
  ...over,
});

const report: ReconcileReport = {
  version: "reconcile-v2",
  run_id: "run-42",
  import_id: "tb-20261228T101500Z-1a2b3c4d",
  symbol: "RELIANCE",
  actual_fills: 2,
  other_symbol_fills: 0,
  expected_trades: 1,
  actual_trades: 1,
  matched: 1,
  unmatched_expected: 0,
  unmatched_actual: 0,
  open_qty: 0,
  pairs: [
    {
      index: 0,
      expected: trade(),
      actual: trip(),
      entry_diff: 1,
      exit_diff: 0.5,
      entry_diff_bps: 100,
      exit_diff_bps: 47.61904761904762,
      qty_diff: 0,
      gross_diff: -5,
      actual_charges: 24.72,
      actual_net_pnl: 20.28,
      costs_diff: 4.72,
      net_diff: -9.72,
      entry_ts_diff: 0,
      exit_ts_diff: 0,
    },
  ],
  unmatched_expected_trades: [],
  unmatched_actual_trips: [],
  total_expected_gross: 50,
  total_actual_gross: 45,
  total_gross_diff: -5,
  matched_expected_gross: 50,
  matched_actual_gross: 45,
  matched_gross_diff: -5,
  avg_entry_diff_bps: 100,
  avg_exit_diff_bps: 47.61904761904762,
  charges_included: true,
  fills_with_charges: 2,
  actual_fill_charges: 24.72,
  actual_charge_breakdown: {
    brokerage: 15,
    stt: 2,
    exchange_txn: 4,
    stamp_duty: 1,
    sebi_fee: 0.2,
    gst: 2.52,
    total: 24.72,
  },
  total_expected_costs: 20,
  total_charges_diff: 4.72,
  run_cost_breakdown: {
    brokerage: 10,
    stt: 5,
    exchange_txn: 2,
    stamp_duty: 1,
    sebi_fee: 0.2,
    gst: 1.8,
  },
  total_expected_net: 30,
  total_actual_charges: 24.72,
  total_actual_net: 20.28,
  total_net_diff: -9.72,
  matched_expected_costs: 20,
  matched_expected_net: 30,
  matched_actual_charges: 24.72,
  matched_actual_net: 20.28,
  matched_costs_diff: 4.72,
  matched_net_diff: -9.72,
  warnings: [],
  assumptions: ["an assumption"],
};

const digest = "a".repeat(64);

const review: Review = {
  id: "rv-20261228T101500Z-1a2b3c4d",
  created_at: "2026-12-28T10:15:00Z",
  updated_at: "2026-12-28T11:45:00Z",
  revision: 2,
  actor: "api",
  run_id: "run-42",
  import_id: report.import_id,
  symbol: "RELIANCE",
  title: "RELIANCE retest review",
  hypothesis: "Breakout retest holds above VWAP",
  lesson: "Enter only after the retest candle closes green",
  tags: ["retest", "ORB"],
  evidence: {
    symbol: "RELIANCE",
    run: {
      created_at: "2026-12-20T03:45:00Z",
      strategy: "ema_cross",
      inputs_fingerprint: "fp-abc123",
    },
    import: {
      imported_at: "2026-12-28T09:30:00Z",
      source: "zerodha",
      file_name: "charges.csv",
      rows: 3,
      accepted: 2,
      duplicates: 1,
      charges_included: true,
      total_charges: 24.72,
    },
    reconcile: report,
    reconcile_digest: digest,
  },
};

describe("ReviewView", () => {
  it("renders notes, provenance, frozen digest and embedded reconciliation", () => {
    const html = renderToStaticMarkup(<ReviewView review={review} />);

    expect(html).toContain("RELIANCE retest review");
    expect(html).toContain("rv-20261228T101500Z-1a2b3c4d");
    expect(html).toContain("rev 2");
    expect(html).toContain(">retest</span>");
    expect(html).toContain(">ORB</span>");
    expect(html).toContain("Breakout retest holds above VWAP");
    expect(html).toContain("Enter only after the retest candle closes green");
    expect(html).toContain("· updated ");
    expect(html).toContain("Frozen evidence");
    expect(html).toContain("Computed by the server when this review was created (reconcile-v2)");
    expect(html).toContain("<code>run-42</code>");
    expect(html).toContain("ema_cross");
    expect(html).toContain("<code>fp-abc123</code>");
    expect(html).toContain(`${"<code>"}${report.import_id}</code>`);
    expect(html).toContain("zerodha");
    expect(html).toContain("charges.csv");
    expect(html).toContain("2 accepted of 3 · 1 duplicate");
    expect(html).toContain("₹24.72 across fills");
    expect(html).toContain("reconcile-v2 · 1 matched · 0 unmatched");
    expect(html).toContain(`title="${digest}"`);
    expect(html).toContain(`>${digest}</code>`);

    // The reconciliation report is rendered by the shared ReconcileReportView.
    expect(html).toContain("Fill reconciliation");
    expect(html).toContain("fully matched");
    expect(html).toContain("Net diff (matched)");
    expect(html).toContain("-9.72");
    expect(html).toContain("Charges &amp; net P&amp;L");
    expect(html).not.toContain("net p&amp;L comparison is unavailable");
  });

  it("renders placeholder notes and missing import provenance", () => {
    const bare: Review = {
      ...review,
      id: "rv-20261228T101501Z-deadbeef",
      created_at: "2026-12-28T10:15:00Z",
      updated_at: "2026-12-28T10:15:00Z",
      revision: 1,
      title: "NIFTY execution review",
      hypothesis: undefined,
      lesson: undefined,
      tags: undefined,
      evidence: {
        ...review.evidence,
        import: {
          ...review.evidence.import,
          source: undefined,
          file_name: undefined,
          rows: 2,
          accepted: 2,
          duplicates: 0,
          charges_included: false,
          total_charges: 0,
        },
      },
    };
    const html = renderToStaticMarkup(<ReviewView review={bare} />);
    expect(html).toContain("NIFTY execution review");
    expect(html).toContain("No hypothesis recorded — edit the notes to add one.");
    expect(html).toContain("No lesson recorded yet.");
    expect(html).toContain("2 accepted of 2 · 0 duplicates");
    expect(html).toContain("not in import");
    expect(html).not.toContain(">retest</span>");
    expect(html).not.toContain("· updated ");
  });
});
