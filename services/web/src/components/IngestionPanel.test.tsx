import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { IngestReportView } from "./IngestionPanel";
import type { IngestReport } from "../types";

const appliedReport: IngestReport = {
  dry_run: false,
  receipt_id: "ing-20261228T101500Z-1a2b3c4d",
  source: "nse-bhavcopy-eod",
  dataset: "EOD cash",
  licence: "personal-research-only",
  entitlement: "delayed-eod",
  as_of: "2026-12-27T00:00:00Z",
  exchange: "NSE",
  format: "nse-udiff-eod",
  session_close_ist: "15:30",
  files: 1,
  rows_read: 14,
  rows_accepted: 12,
  rows_filtered: 1,
  rows_skipped: 1,
  rows_duplicate: 2,
  inserted: 3,
  updated: 1,
  unchanged: 8,
  symbols: [
    {
      symbol: "RELIANCE",
      rows: 7,
      inserted: 2,
      updated: 1,
      unchanged: 4,
      total: 9,
      first_ts: 1777284000,
      last_ts: 1777370400,
      meta: {
        symbol: "RELIANCE",
        source: "nse-bhavcopy-eod",
        dataset: "EOD cash",
        licence: "personal-research-only",
        entitlement: "delayed-eod",
        as_of: "2026-12-27T00:00:00Z",
        imported_at: "2026-12-28T10:15:00Z",
        fingerprint: "abcdef1234567890abcdef1234567890",
        bars: 9,
        first_ts: 1777284000,
        last_ts: 1777370400,
      },
    },
    {
      symbol: "CRUDEOIL",
      rows: 5,
      inserted: 1,
      updated: 0,
      unchanged: 4,
      total: 11,
      first_ts: 1777284000,
      last_ts: 1777370400,
      meta: {
        symbol: "CRUDEOIL",
        source: "nse-bhavcopy-eod",
        licence: "personal-research-only",
        entitlement: "delayed-eod",
        bars: 11,
        first_ts: 1777284000,
        last_ts: 1777370400,
        fingerprint: "fedcba0987654321fedcba0987654321",
      },
    },
  ],
  warnings: ["2 duplicate rows within the delivery were collapsed"],
};

const dryReport: IngestReport = {
  ...appliedReport,
  dry_run: true,
  receipt_id: undefined,
  exchange: "MCX",
  commodity_class: "agri",
  format: "column-map",
  session_close_ist: undefined,
  rows_skipped: 0,
  warnings: [],
  symbols: appliedReport.symbols.map((s) => ({ ...s, meta: undefined })),
};

describe("IngestReportView", () => {
  it("renders an applied delivery with provenance, counts, symbols and receipt", () => {
    const html = renderToStaticMarkup(
      <IngestReportView
        report={appliedReport}
        ingestedAt="2026-12-28T10:15:00Z"
        actor="api"
      />,
    );
    expect(html).toContain("Delivery applied");
    expect(html).toContain(">applied</span>");
    expect(html).toContain("nse-bhavcopy-eod");
    expect(html).toContain("EOD cash");
    expect(html).toContain("NSE");
    expect(html).toContain("nse-udiff-eod");
    expect(html).toContain("EOD stamped 15:30 IST");
    expect(html).toContain("ing-20261228T101500Z-1a2b3c4d");
    expect(html).toContain("Licence");
    expect(html).toContain("personal-research-only");
    expect(html).toContain("delayed-eod");
    expect(html).toContain("by api");
    // Stat labels and counts
    expect(html).toContain("Rows read");
    expect(html).toContain("Filtered");
    expect(html).toContain("no trade prices");
    expect(html).toContain("Duplicates");
    expect(html).toContain("Symbols (2)");
    expect(html).toContain(">14</div>");
    expect(html).toContain(">12</div>");
    // Per-symbol rows, deltas, totals and fingerprints
    expect(html).toContain("RELIANCE");
    expect(html).toContain("CRUDEOIL");
    expect(html).toContain(">9</td>");
    expect(html).toContain(">11</td>");
    expect(html).toContain("abcdef123456…");
    expect(html).toContain("fedcba098765…");
    // Warnings
    expect(html).toContain("2 duplicate rows within the delivery were collapsed");
    expect(html).not.toContain("Dry run");
    expect(html).not.toContain("nothing is stored");
  });

  it("renders a dry run with the resolved commodity market and no receipt", () => {
    const html = renderToStaticMarkup(<IngestReportView report={dryReport} />);
    expect(html).toContain("Dry run — nothing written");
    expect(html).toContain("dry run");
    expect(html).toContain("MCX agri");
    expect(html).toContain("column-map");
    expect(html).toContain("nothing is stored and no receipt is written");
    expect(html).not.toContain("EOD stamped");
    expect(html).not.toContain("receipt <code>");
    expect(html).not.toContain("Delivery applied");
    // No metadata sidecar on dry runs, so no fingerprints are shown.
    expect(html).toContain(">—</td>");
    expect(html).not.toContain("abcdef123456…");
  });

  it("labels MCX non-agri deliveries", () => {
    const html = renderToStaticMarkup(
      <IngestReportView
        report={{
          ...appliedReport,
          exchange: "MCX",
          commodity_class: "non_agri",
        }}
      />,
    );
    expect(html).toContain("MCX non-agri");
    expect(html).not.toContain("MCX agri");
  });
});
