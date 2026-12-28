import { describe, expect, it } from "vitest";
import {
  fmtDateTime,
  fmtNum,
  fmtPct,
  fmtSigned,
  fmtSignedPct,
  fmtTs,
  inr,
} from "./format";

describe("format helpers", () => {
  it("fmtNum uses en-IN grouping and fixed digits", () => {
    expect(fmtNum(123456.5)).toBe("1,23,456.50");
    expect(fmtNum(1000, 0)).toBe("1,000");
    expect(fmtNum(-12.345, 2)).toBe("-12.35");
  });

  it("fmtSigned prefixes only positive values", () => {
    expect(fmtSigned(12.5)).toBe("+12.50");
    expect(fmtSigned(0)).toBe("0.00");
    expect(fmtSigned(-3.1)).toBe("-3.10");
  });

  it("percentage helpers", () => {
    expect(fmtPct(1.234)).toBe("1.23%");
    expect(fmtSignedPct(0.5)).toBe("+0.50%");
    expect(fmtSignedPct(0)).toBe("0.00%");
    expect(fmtSignedPct(-2)).toBe("-2.00%");
  });

  it("inr renders rupee amounts", () => {
    expect(inr(200000)).toBe("₹2,00,000.00");
  });

  it("fmtTs renders epoch seconds in IST with 00:00 for midnight", () => {
    // 2026-04-27 09:15 IST == 2026-04-27T03:45:00Z
    const s = fmtTs(1777261500);
    expect(s).toContain("27");
    expect(s).toContain("Apr");
    expect(s).toContain("09:15");
    // 2026-04-27 00:00 IST == 1777228200
    expect(fmtTs(1777228200)).toContain("00:00");
  });

  it("fmtDateTime renders ISO timestamps in IST and passes through invalid input", () => {
    const s = fmtDateTime("2026-04-28T10:00:00Z"); // 15:30 IST
    expect(s).toContain("28");
    expect(s).toContain("Apr");
    expect(s).toContain("15:30");
    expect(fmtDateTime("not-a-date")).toBe("not-a-date");
  });
});
