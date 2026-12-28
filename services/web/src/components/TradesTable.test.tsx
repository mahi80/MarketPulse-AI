import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { TradesTable } from "./TradesTable";
import type { Trade } from "../types";

const trade: Trade = {
  entry_ts: 1777261500,
  entry_price: 100.5,
  exit_ts: 1777283100,
  exit_price: 104,
  qty: 120,
  gross_pnl: 420,
  costs: 49.76,
  entry_cost: 24.05,
  exit_cost: 25.71,
  fills: 2,
  net_pnl: 370.24,
};

describe("TradesTable", () => {
  it("shows the empty state with no trades", () => {
    const html = renderToStaticMarkup(<TradesTable trades={[]} />);
    expect(html).toContain("No trades were generated");
  });

  it("renders a fills column and formats P&L", () => {
    const html = renderToStaticMarkup(<TradesTable trades={[trade]} />);
    expect(html).toContain(">Fills</th>");
    expect(html).toContain(">2</td>");
    expect(html).toContain("+420.00");
    expect(html).toContain("+370.24");
    expect(html).toContain("Total costs");
  });

  it("shows an em dash when a legacy trade has no fills count", () => {
    const legacy: Trade = { ...trade, fills: 0 };
    const html = renderToStaticMarkup(<TradesTable trades={[legacy]} />);
    expect(html).toContain("—");
  });
});
