package fills

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

func approx(t *testing.T, name string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Fatalf("%s = %v, want %v (±%v)", name, got, want, tol)
	}
}

func fill(ts int64, sym, side string, qty, price float64) Fill {
	return Fill{Ts: ts, Symbol: sym, Side: side, Qty: qty, Price: price}
}

func TestRoundTripsWeightedAverageAcrossFills(t *testing.T) {
	fs := []Fill{
		fill(10, "RELIANCE", "buy", 4, 100),
		fill(20, "RELIANCE", "buy", 6, 102),
		fill(30, "RELIANCE", "sell", 5, 105),
		fill(40, "RELIANCE", "sell", 5, 108),
	}
	trips, openQty, warnings := RoundTrips(fs)
	if openQty != 0 || len(warnings) != 0 {
		t.Fatalf("openQty=%v warnings=%v", openQty, warnings)
	}
	if len(trips) != 1 {
		t.Fatalf("trips = %d, want 1", len(trips))
	}
	tr := trips[0]
	if tr.Symbol != "RELIANCE" || tr.Side != "long" || tr.Qty != 10 || tr.EntryTs != 10 || tr.ExitTs != 40 {
		t.Fatalf("trip = %+v", tr)
	}
	approx(t, "entry price", tr.EntryPrice, 101.2, 1e-9)
	approx(t, "exit price", tr.ExitPrice, 106.5, 1e-9)
	approx(t, "gross pnl", tr.GrossPnl, 53, 1e-9)
	if tr.EntryFills != 2 || tr.ExitFills != 2 {
		t.Fatalf("fill counts = %d/%d", tr.EntryFills, tr.ExitFills)
	}
}

func TestRoundTripsShortFlipAndOpenPosition(t *testing.T) {
	// Short then partial cover leaves an open short position.
	trips, openQty, warnings := RoundTrips([]Fill{
		fill(10, "NIFTY", "sell", 10, 100),
		fill(20, "NIFTY", "buy", 4, 95),
	})
	if len(trips) != 0 || openQty != 6 {
		t.Fatalf("trips=%d openQty=%v", len(trips), openQty)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "open short position") || !strings.Contains(warnings[0], "NIFTY") {
		t.Fatalf("warnings = %v", warnings)
	}

	// Closed short makes a profitable round trip.
	trips, openQty, _ = RoundTrips([]Fill{
		fill(10, "NIFTY", "sell", 10, 100),
		fill(20, "NIFTY", "buy", 10, 90),
	})
	if len(trips) != 1 || openQty != 0 {
		t.Fatalf("trips=%d openQty=%v", len(trips), openQty)
	}
	if trips[0].Side != "short" {
		t.Fatalf("side = %q", trips[0].Side)
	}
	approx(t, "short gross", trips[0].GrossPnl, 100, 1e-9)

	// Opposite-side excess flips the position: close long 10, open short 5.
	trips, openQty, warnings = RoundTrips([]Fill{
		fill(10, "TCS", "buy", 10, 100),
		fill(20, "TCS", "sell", 15, 110),
		fill(30, "TCS", "buy", 5, 105),
	})
	if len(trips) != 2 || openQty != 0 || len(warnings) != 0 {
		t.Fatalf("trips=%d openQty=%v warnings=%v", len(trips), openQty, warnings)
	}
	if trips[0].Side != "long" || trips[0].Qty != 10 || trips[0].EntryTs != 10 || trips[0].ExitTs != 20 {
		t.Fatalf("trip0 = %+v", trips[0])
	}
	approx(t, "trip0 gross", trips[0].GrossPnl, 100, 1e-9)
	if trips[1].Side != "short" || trips[1].Qty != 5 || trips[1].EntryTs != 20 || trips[1].ExitTs != 30 {
		t.Fatalf("trip1 = %+v", trips[1])
	}
	approx(t, "trip1 gross", trips[1].GrossPnl, 25, 1e-9)
}

func TestRoundTripsChronologicalAcrossSymbols(t *testing.T) {
	fs := []Fill{
		fill(50, "TCS", "buy", 1, 10),
		fill(40, "RELIANCE", "buy", 1, 100),
		fill(60, "TCS", "sell", 1, 11),
		fill(45, "RELIANCE", "sell", 1, 101),
	}
	trips, _, _ := RoundTrips(fs)
	if len(trips) != 2 {
		t.Fatalf("trips = %d", len(trips))
	}
	if trips[0].Symbol != "RELIANCE" || trips[0].EntryTs != 40 {
		t.Fatalf("trip0 = %+v", trips[0])
	}
	if trips[1].Symbol != "TCS" || trips[1].EntryTs != 50 {
		t.Fatalf("trip1 = %+v", trips[1])
	}
}

func TestReconcilePairsTradesAndComputesDiffs(t *testing.T) {
	expected := []engine.Trade{
		{EntryTs: 100, EntryPrice: 100, ExitTs: 200, ExitPrice: 105, Qty: 10, GrossPnl: 50, NetPnl: 40},
		{EntryTs: 300, EntryPrice: 200, ExitTs: 400, ExitPrice: 190, Qty: 5, GrossPnl: -50, NetPnl: -60},
	}
	fills := []Fill{
		fill(110, "RELIANCE", "buy", 10, 101),
		fill(205, "RELIANCE", "sell", 10, 105.5),
		fill(310, "RELIANCE", "buy", 5, 200),
		fill(410, "RELIANCE", "sell", 5, 188),
		fill(500, "TCS", "buy", 1, 50),
		fill(600, "TCS", "sell", 1, 55),
		fill(700, "RELIANCE", "buy", 2, 50),
		fill(800, "RELIANCE", "sell", 2, 55),
	}
	imp := Import{ImportID: "tb-20260427T160000Z-11223344", Fills: fills}
	rep, err := Reconcile("run-1", "reliance", Expected{Trades: expected}, imp)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if rep.Version != ReconcileVersion || rep.RunID != "run-1" || rep.ImportID != imp.ImportID || rep.Symbol != "RELIANCE" {
		t.Fatalf("header = %+v", rep)
	}
	if rep.ActualFills != 6 || rep.OtherSymbolFills != 2 {
		t.Fatalf("fills = actual %d other %d", rep.ActualFills, rep.OtherSymbolFills)
	}
	if len(rep.OtherSymbols) != 1 || rep.OtherSymbols[0] != "TCS" {
		t.Fatalf("other symbols = %v", rep.OtherSymbols)
	}
	if rep.ExpectedTrades != 2 || rep.ActualTrades != 3 || rep.Matched != 2 || rep.UnmatchedExpected != 0 || rep.UnmatchedActual != 1 {
		t.Fatalf("counts = %+v", rep)
	}
	if len(rep.Pairs) != 2 || len(rep.UnmatchedActualTrips) != 1 || len(rep.UnmatchedExpectedTrades) != 0 {
		t.Fatalf("pairs/unmatched lengths = %d/%d/%d", len(rep.Pairs), len(rep.UnmatchedActualTrips), len(rep.UnmatchedExpectedTrades))
	}
	if rep.UnmatchedActualTrips[0].EntryTs != 700 {
		t.Fatalf("unmatched actual = %+v", rep.UnmatchedActualTrips[0])
	}

	p0 := rep.Pairs[0]
	approx(t, "p0 entry diff", p0.EntryDiff, 1, 1e-9)
	approx(t, "p0 exit diff", p0.ExitDiff, 0.5, 1e-9)
	approx(t, "p0 entry bps", p0.EntryDiffBps, 100, 1e-9)
	approx(t, "p0 exit bps", p0.ExitDiffBps, 0.5/105*10000, 1e-6)
	approx(t, "p0 qty diff", p0.QtyDiff, 0, 1e-9)
	approx(t, "p0 gross diff", p0.GrossDiff, 45-50, 1e-9)
	if p0.EntryTsDiff != 10 || p0.ExitTsDiff != 5 {
		t.Fatalf("p0 ts diffs = %d/%d", p0.EntryTsDiff, p0.ExitTsDiff)
	}
	p1 := rep.Pairs[1]
	approx(t, "p1 exit diff", p1.ExitDiff, -2, 1e-9)
	approx(t, "p1 gross diff", p1.GrossDiff, -60-(-50), 1e-9)
	if p1.EntryTsDiff != 10 || p1.ExitTsDiff != 10 {
		t.Fatalf("p1 ts diffs = %d/%d", p1.EntryTsDiff, p1.ExitTsDiff)
	}

	approx(t, "total expected gross", rep.TotalExpectedGross, 0, 1e-9)
	approx(t, "total actual gross", rep.TotalActualGross, -5, 1e-9)
	approx(t, "total gross diff", rep.TotalGrossDiff, -5, 1e-9)
	approx(t, "matched expected gross", rep.MatchedExpectedGross, 0, 1e-9)
	approx(t, "matched actual gross", rep.MatchedActualGross, -15, 1e-9)
	approx(t, "matched gross diff", rep.MatchedGrossDiff, -15, 1e-9)
	approx(t, "avg entry bps", rep.AvgEntryDiffBps, (100*10+0*5)/15.0, 1e-6)
	approx(t, "avg exit bps", rep.AvgExitDiffBps, (0.5/105*10000*10+(-2.0/190*10000)*5)/15, 1e-6)

	if rep.OpenQty != 0 {
		t.Fatalf("open qty = %v", rep.OpenQty)
	}
	if len(rep.Assumptions) == 0 {
		t.Fatal("assumptions missing")
	}
	joined := strings.Join(rep.Warnings, "\n")
	if !strings.Contains(joined, "1 actual round trip(s) have no expected backtest trade") {
		t.Fatalf("warnings = %v", rep.Warnings)
	}
	if !strings.Contains(joined, "ignored 2 fill(s) for other symbols") || !strings.Contains(joined, "TCS") {
		t.Fatalf("warnings = %v", rep.Warnings)
	}
}

func TestReconcileNoFillsForSymbolAndOpenPosition(t *testing.T) {
	expected := []engine.Trade{{EntryTs: 100, EntryPrice: 100, ExitTs: 200, ExitPrice: 105, Qty: 10, GrossPnl: 50}}

	// Import has only another symbol: no actual trades, one unmatched expected.
	rep, err := Reconcile("run-2", "RELIANCE", Expected{Trades: expected}, Import{
		ImportID: "tb-20260427T160000Z-11223344",
		Fills:    []Fill{fill(1, "TCS", "buy", 1, 10), fill(2, "TCS", "sell", 1, 11)},
	})
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if rep.ActualFills != 0 || rep.OtherSymbolFills != 2 || rep.ActualTrades != 0 || rep.Matched != 0 || rep.UnmatchedExpected != 1 {
		t.Fatalf("counts = %+v", rep)
	}
	if len(rep.Pairs) != 0 || len(rep.UnmatchedExpectedTrades) != 1 || len(rep.UnmatchedActualTrips) != 0 {
		t.Fatalf("slices = pairs %d expected %d actual %d", len(rep.Pairs), len(rep.UnmatchedExpectedTrades), len(rep.UnmatchedActualTrips))
	}
	approx(t, "total expected gross", rep.TotalExpectedGross, 50, 1e-9)
	approx(t, "total actual gross", rep.TotalActualGross, 0, 1e-9)
	joined := strings.Join(rep.Warnings, "\n")
	if !strings.Contains(joined, "no fills for RELIANCE") {
		t.Fatalf("warnings = %v", rep.Warnings)
	}
	if !strings.Contains(joined, "1 expected trade(s) have no actual round trip") {
		t.Fatalf("warnings = %v", rep.Warnings)
	}

	// Open actual position is reported, never treated as a completed trade.
	rep, err = Reconcile("run-3", "RELIANCE", Expected{Trades: expected}, Import{
		ImportID: "tb-20260427T160000Z-11223344",
		Fills:    []Fill{fill(1, "RELIANCE", "buy", 10, 100)},
	})
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if rep.ActualTrades != 0 || rep.OpenQty != 10 {
		t.Fatalf("actualTrades=%d openQty=%v", rep.ActualTrades, rep.OpenQty)
	}
	if !strings.Contains(strings.Join(rep.Warnings, "\n"), "open long position") {
		t.Fatalf("warnings = %v", rep.Warnings)
	}
}

func TestReconcileNoExpectedTrades(t *testing.T) {
	rep, err := Reconcile("run-4", "RELIANCE", Expected{}, Import{
		ImportID: "tb-20260427T160000Z-11223344",
		Fills:    []Fill{fill(1, "RELIANCE", "buy", 1, 100), fill(2, "RELIANCE", "sell", 1, 101)},
	})
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if rep.ExpectedTrades != 0 || rep.ActualTrades != 1 || rep.Matched != 0 || rep.UnmatchedActual != 1 {
		t.Fatalf("counts = %+v", rep)
	}
	joined := strings.Join(rep.Warnings, "\n")
	if !strings.Contains(joined, "backtest run has no trades to reconcile") {
		t.Fatalf("warnings = %v", rep.Warnings)
	}
}

func TestReconcileValidation(t *testing.T) {
	if _, err := Reconcile("", "RELIANCE", Expected{}, Import{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty run id error = %v", err)
	}
	if _, err := Reconcile("run-1", " ", Expected{}, Import{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty symbol error = %v", err)
	}
}

func charged(ts int64, sym, side string, qty, price, charge float64) Fill {
	f := fill(ts, sym, side, qty, price)
	f.Charges = &ChargeBreakdown{Total: charge}
	return f
}

func TestRoundTripsAllocateChargesProRata(t *testing.T) {
	// Flip: the sell charge splits pro-rata by quantity across the closed long
	// (10/15) and the new short (5/15).
	trips, openQty, warnings := RoundTrips([]Fill{
		charged(10, "TCS", "buy", 10, 100, 30),
		charged(20, "TCS", "sell", 15, 110, 60),
		charged(30, "TCS", "buy", 5, 105, 15),
	})
	if openQty != 0 || len(warnings) != 0 || len(trips) != 2 {
		t.Fatalf("trips=%d openQty=%v warnings=%v", len(trips), openQty, warnings)
	}
	approx(t, "trip0 charges", trips[0].Charges, 70, 1e-9)
	approx(t, "trip0 net", trips[0].NetPnl, 30, 1e-9)
	approx(t, "trip1 charges", trips[1].Charges, 35, 1e-9)
	approx(t, "trip1 net", trips[1].NetPnl, -10, 1e-9)

	// Partial exit across two fills stays one round trip and sums all charges.
	trips, _, _ = RoundTrips([]Fill{
		charged(10, "INFY", "buy", 10, 100, 10),
		charged(20, "INFY", "sell", 4, 105, 4),
		charged(30, "INFY", "sell", 6, 110, 6),
	})
	if len(trips) != 1 {
		t.Fatalf("trips = %d, want 1", len(trips))
	}
	approx(t, "split trip charges", trips[0].Charges, 20, 1e-9)
	approx(t, "split trip gross", trips[0].GrossPnl, 80, 1e-9)
	approx(t, "split trip net", trips[0].NetPnl, 60, 1e-9)

	// Open position: charges stay out of round trips (there are none).
	trips, openQty, _ = RoundTrips([]Fill{
		charged(10, "NIFTY", "buy", 10, 100, 20),
		charged(20, "NIFTY", "sell", 4, 105, 8),
	})
	if len(trips) != 0 || openQty != 6 {
		t.Fatalf("trips=%d openQty=%v", len(trips), openQty)
	}

	// No charges: zero charges and net equals gross.
	trips, _, _ = RoundTrips([]Fill{fill(10, "X", "buy", 2, 10), fill(20, "X", "sell", 2, 12)})
	if trips[0].Charges != 0 || trips[0].NetPnl != trips[0].GrossPnl {
		t.Fatalf("unCharged trip = %+v", trips[0])
	}
}

func TestReconcileComparesChargesAndNet(t *testing.T) {
	expected := []engine.Trade{
		{EntryTs: 100, EntryPrice: 100, ExitTs: 200, ExitPrice: 105, Qty: 10, GrossPnl: 50, Costs: 20, NetPnl: 30},
		{EntryTs: 300, EntryPrice: 200, ExitTs: 400, ExitPrice: 190, Qty: 5, GrossPnl: -50, Costs: 12, NetPnl: -62},
	}
	chg := func(b, s, e, st, se, g float64) *ChargeBreakdown {
		return &ChargeBreakdown{Brokerage: b, STT: s, ExchangeTxn: e, StampDuty: st, SEBIFee: se, GST: g, Total: b + s + e + st + se + g}
	}
	fills := []Fill{
		{Ts: 110, Symbol: "RELIANCE", Side: "buy", Qty: 10, Price: 101, Charges: chg(5, 0, 2, 1, 0.1, 1.26)},
		{Ts: 205, Symbol: "RELIANCE", Side: "sell", Qty: 10, Price: 105.5, Charges: chg(5, 7, 2, 0, 0.1, 1.26)},
		{Ts: 310, Symbol: "RELIANCE", Side: "buy", Qty: 5, Price: 200, Charges: chg(5, 0, 1, 0.5, 0.05, 0.63)},
		{Ts: 410, Symbol: "RELIANCE", Side: "sell", Qty: 5, Price: 188, Charges: chg(5, 3, 1, 0, 0.05, 0.63)},
		// Another symbol's charges must not leak into the comparison.
		{Ts: 500, Symbol: "TCS", Side: "buy", Qty: 1, Price: 50, Charges: chg(9, 9, 9, 9, 9, 9)},
	}
	imp := Import{ImportID: "tb-20260427T160000Z-11223344", Fills: fills, ChargesIncluded: true}
	runBreakdown := engine.CostBreakdown{Brokerage: 10, STT: 10, ExchangeTxn: 6, StampDuty: 1.5, SEBIFee: 0.3, GST: 3.78}
	rep, err := Reconcile("run-1", "RELIANCE", Expected{Trades: expected, CostBreakdown: runBreakdown}, imp)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if !rep.ChargesIncluded || rep.FillsWithCharges != 4 {
		t.Fatalf("charges flags = included %t fills %d", rep.ChargesIncluded, rep.FillsWithCharges)
	}

	// Trip 0: charges 9.36 + 15.36 = 24.72, gross 45, net 20.28.
	// Trip 1: charges 7.18 + 9.68 = 16.86, gross -60, net -76.86.
	p0, p1 := rep.Pairs[0], rep.Pairs[1]
	approx(t, "p0 actual charges", p0.ActualCharges, 24.72, 1e-9)
	approx(t, "p0 actual net", p0.ActualNetPnl, 20.28, 1e-9)
	approx(t, "p0 costs diff", p0.CostsDiff, 4.72, 1e-9)
	approx(t, "p0 net diff", p0.NetDiff, -9.72, 1e-9)
	approx(t, "p0 trip net", p0.Actual.NetPnl, 20.28, 1e-9)
	approx(t, "p1 actual charges", p1.ActualCharges, 16.86, 1e-9)
	approx(t, "p1 actual net", p1.ActualNetPnl, -76.86, 1e-9)
	approx(t, "p1 costs diff", p1.CostsDiff, 4.86, 1e-9)
	approx(t, "p1 net diff", p1.NetDiff, -14.86, 1e-9)

	approx(t, "total expected costs", rep.TotalExpectedCosts, 32, 1e-9)
	approx(t, "total expected net", rep.TotalExpectedNet, -32, 1e-9)
	approx(t, "total actual charges", rep.TotalActualCharges, 41.58, 1e-9)
	approx(t, "total actual net", rep.TotalActualNet, -56.58, 1e-9)
	approx(t, "total net diff", rep.TotalNetDiff, -24.58, 1e-9)
	approx(t, "matched expected costs", rep.MatchedExpectedCosts, 32, 1e-9)
	approx(t, "matched expected net", rep.MatchedExpectedNet, -32, 1e-9)
	approx(t, "matched actual charges", rep.MatchedActualCharges, 41.58, 1e-9)
	approx(t, "matched actual net", rep.MatchedActualNet, -56.58, 1e-9)
	approx(t, "matched costs diff", rep.MatchedCostsDiff, 9.58, 1e-9)
	approx(t, "matched net diff", rep.MatchedNetDiff, -24.58, 1e-9)

	approx(t, "actual fill charges", rep.ActualFillCharges, 41.58, 1e-9)
	approx(t, "total charges diff", rep.TotalChargesDiff, 9.58, 1e-9)
	if rep.ActualChargeBreakdown == nil {
		t.Fatal("actual charge breakdown missing")
	}
	ab := *rep.ActualChargeBreakdown
	approx(t, "actual brokerage", ab.Brokerage, 20, 1e-9)
	approx(t, "actual stt", ab.STT, 10, 1e-9)
	approx(t, "actual exchange", ab.ExchangeTxn, 6, 1e-9)
	approx(t, "actual stamp", ab.StampDuty, 1.5, 1e-9)
	approx(t, "actual sebi", ab.SEBIFee, 0.3, 1e-9)
	approx(t, "actual gst", ab.GST, 3.78, 1e-9)
	approx(t, "actual total", ab.Total, 41.58, 1e-9)
	if rep.RunCostBreakdown == nil || *rep.RunCostBreakdown != runBreakdown {
		t.Fatalf("run cost breakdown = %+v", rep.RunCostBreakdown)
	}

	joined := strings.Join(rep.Warnings, "\n")
	if strings.Contains(joined, "no charges on") || strings.Contains(joined, "have no charges") || strings.Contains(joined, "charge comparison covers all") {
		t.Fatalf("unexpected charge warnings: %v", rep.Warnings)
	}
	if !strings.Contains(joined, "ignored 1 fill(s) for other symbols") {
		t.Fatalf("warnings = %v", rep.Warnings)
	}

	// Partial charges: missing fill charges are treated as zero and warned about.
	partial := imp
	partial.Fills = append([]Fill(nil), imp.Fills...)
	partial.Fills[3].Charges = nil
	rep, err = Reconcile("run-1", "RELIANCE", Expected{Trades: expected, CostBreakdown: runBreakdown}, partial)
	if err != nil {
		t.Fatalf("reconcile partial: %v", err)
	}
	if rep.FillsWithCharges != 3 {
		t.Fatalf("fills with charges = %d, want 3", rep.FillsWithCharges)
	}
	if !strings.Contains(strings.Join(rep.Warnings, "\n"), "1 of 4 RELIANCE fill(s) have no charges; missing charges are treated as zero") {
		t.Fatalf("warnings = %v", rep.Warnings)
	}
	approx(t, "partial actual charges", rep.TotalActualCharges, 9.36+15.36+7.18, 1e-9)

	// Unmatched trades warn that the charge comparison scopes differ.
	rep, err = Reconcile("run-1", "RELIANCE", Expected{Trades: expected[:1], CostBreakdown: runBreakdown}, imp)
	if err != nil {
		t.Fatalf("reconcile unmatched: %v", err)
	}
	if !strings.Contains(strings.Join(rep.Warnings, "\n"), "charge comparison covers all fills and trades, not only matched pairs") {
		t.Fatalf("warnings = %v", rep.Warnings)
	}
}

func TestReconcileWithoutChargesWarns(t *testing.T) {
	expected := []engine.Trade{{EntryTs: 100, EntryPrice: 100, ExitTs: 200, ExitPrice: 105, Qty: 10, GrossPnl: 50, Costs: 20, NetPnl: 30}}
	imp := Import{ImportID: "tb-20260427T160000Z-11223344", Fills: []Fill{
		fill(110, "RELIANCE", "buy", 10, 101),
		fill(205, "RELIANCE", "sell", 10, 105.5),
	}}
	rep, err := Reconcile("run-1", "RELIANCE", Expected{Trades: expected, CostBreakdown: engine.CostBreakdown{Brokerage: 10, STT: 5, GST: 5}}, imp)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if rep.ChargesIncluded || rep.FillsWithCharges != 0 || rep.ActualChargeBreakdown != nil || rep.RunCostBreakdown != nil {
		t.Fatalf("charges state = %+v", rep)
	}
	if !strings.Contains(strings.Join(rep.Warnings, "\n"), "no charges on RELIANCE fills in import tb-20260427T160000Z-11223344; actual charges and net P&L comparison are unavailable") {
		t.Fatalf("warnings = %v", rep.Warnings)
	}
	// Without charges, actual net equals gross and charge totals stay zero.
	if rep.TotalActualCharges != 0 || rep.TotalActualNet != rep.TotalActualGross || rep.TotalChargesDiff != 0 {
		t.Fatalf("charges totals = %+v", rep)
	}
	approx(t, "p0 net diff", rep.Pairs[0].NetDiff, 45-30, 1e-9)
}

// TestIndependentPartialFlipAndChargeFixture checks RoundTrips and Reconcile
// against values hand-calculated from the fills below (not derived from the
// implementation): two entry buys, two partial exits, a short flip, a cover
// that leaves an open long, and pro-rata charge allocation with open charges
// excluded.
func TestIndependentPartialFlipAndChargeFixture(t *testing.T) {
	fs := []Fill{
		charged(10, "RELIANCE", "buy", 10, 100, 10),
		charged(20, "RELIANCE", "buy", 5, 110, 5),
		charged(30, "RELIANCE", "sell", 7, 120, 7),
		charged(40, "RELIANCE", "sell", 10, 118, 10),
		charged(50, "RELIANCE", "buy", 5, 112, 5),
	}
	// Cycle 1: long 15 @ weighted 1550/15 = 103.3333..., closed by sells 7
	// and 8 (the second sell splits 8/10 to the long, 2/10 to a new short).
	// Exit avg = (7*120 + 8*118)/15 = 1784/15 = 118.9333...; gross = 234.
	// Charges = 10 + 5 + 7 + 8 = 30; net = 204.
	// Cycle 2: short 2 @ 118 closed by a 2/5 slice of the buy @ 112:
	// gross = (118-112)*2 = 12; charges = 2 (entry slice) + 2 (exit slice)
	// = 4; net = 8. The remaining long 3 @ 112 with 3 charge units stays open.
	// All fill charges = 37; allocated to trips = 34; open charges = 3.
	trips, openQty, warnings := RoundTrips(fs)
	if len(trips) != 2 || len(warnings) != 1 || openQty != 3 {
		t.Fatalf("trips=%d openQty=%v warnings=%v", len(trips), openQty, warnings)
	}
	if !strings.Contains(warnings[0], "open long position") || !strings.Contains(warnings[0], "RELIANCE") {
		t.Fatalf("open warning = %v", warnings)
	}
	t0, t1 := trips[0], trips[1]
	approx(t, "t0 entry", t0.EntryPrice, 103.33333333333333, 1e-12)
	approx(t, "t0 exit", t0.ExitPrice, 118.93333333333334, 1e-12)
	approx(t, "t0 gross", t0.GrossPnl, 234, 1e-9)
	approx(t, "t0 charges", t0.Charges, 30, 1e-9)
	approx(t, "t0 net", t0.NetPnl, 204, 1e-9)
	if t0.Side != "long" || t0.Qty != 15 || t0.EntryTs != 10 || t0.ExitTs != 40 || t0.EntryFills != 2 || t0.ExitFills != 2 {
		t.Fatalf("t0 = %+v", t0)
	}
	approx(t, "t1 gross", t1.GrossPnl, 12, 1e-9)
	approx(t, "t1 charges", t1.Charges, 4, 1e-9)
	approx(t, "t1 net", t1.NetPnl, 8, 1e-9)
	if t1.Side != "short" || t1.Qty != 2 || t1.EntryTs != 40 || t1.ExitTs != 50 || t1.EntryFills != 1 || t1.ExitFills != 1 {
		t.Fatalf("t1 = %+v", t1)
	}

	expected := []engine.Trade{
		{EntryTs: 10, EntryPrice: 103, ExitTs: 40, ExitPrice: 119, Qty: 15, GrossPnl: 240, Costs: 20, NetPnl: 220},
		{EntryTs: 40, EntryPrice: 118, ExitTs: 50, ExitPrice: 112, Qty: 2, GrossPnl: 12, Costs: 3, NetPnl: 9},
	}
	runBreakdown := engine.CostBreakdown{Brokerage: 15, STT: 5, GST: 3}
	imp := Import{ImportID: "tb-20260427T160000Z-11223344", Fills: fs, ChargesIncluded: true}
	rep, err := Reconcile("run-1", "RELIANCE", Expected{Trades: expected, CostBreakdown: runBreakdown}, imp)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if rep.Matched != 2 || rep.UnmatchedExpected != 0 || rep.UnmatchedActual != 0 || rep.OpenQty != 3 {
		t.Fatalf("match/open = %+v", rep)
	}
	if !rep.ChargesIncluded || rep.FillsWithCharges != 5 {
		t.Fatalf("charges flags = %+v", rep)
	}
	p0, p1 := rep.Pairs[0], rep.Pairs[1]
	approx(t, "p0 entry diff", p0.EntryDiff, 0.3333333333333286, 1e-12)
	approx(t, "p0 exit diff", p0.ExitDiff, -0.06666666666666288, 1e-12)
	approx(t, "p0 entry bps", p0.EntryDiffBps, 32.36245954692511, 1e-9)
	approx(t, "p0 exit bps", p0.ExitDiffBps, -5.602240896358225, 1e-9)
	approx(t, "p0 gross diff", p0.GrossDiff, -6, 1e-9)
	approx(t, "p0 actual charges", p0.ActualCharges, 30, 1e-9)
	approx(t, "p0 costs diff", p0.CostsDiff, 10, 1e-9)
	approx(t, "p0 net diff", p0.NetDiff, -16, 1e-9)
	approx(t, "p1 gross diff", p1.GrossDiff, 0, 1e-9)
	approx(t, "p1 actual charges", p1.ActualCharges, 4, 1e-9)
	approx(t, "p1 costs diff", p1.CostsDiff, 1, 1e-9)
	approx(t, "p1 net diff", p1.NetDiff, -1, 1e-9)

	// Quantity-weighted bps over matched pairs with weights 15 and 2.
	approx(t, "avg entry bps", rep.AvgEntryDiffBps, 28.55511136493392, 1e-9)
	approx(t, "avg exit bps", rep.AvgExitDiffBps, -4.943153732080787, 1e-9)

	// Totals: expected gross 252 / costs 23 / net 229; actual gross 246 /
	// allocated charges 34 / net 212; raw fill charges 37 (includes open 3).
	approx(t, "total expected gross", rep.TotalExpectedGross, 252, 1e-9)
	approx(t, "total actual gross", rep.TotalActualGross, 246, 1e-9)
	approx(t, "total gross diff", rep.TotalGrossDiff, -6, 1e-9)
	approx(t, "total expected costs", rep.TotalExpectedCosts, 23, 1e-9)
	approx(t, "total expected net", rep.TotalExpectedNet, 229, 1e-9)
	approx(t, "total actual charges", rep.TotalActualCharges, 34, 1e-9)
	approx(t, "total actual net", rep.TotalActualNet, 212, 1e-9)
	approx(t, "total net diff", rep.TotalNetDiff, -17, 1e-9)
	approx(t, "actual fill charges", rep.ActualFillCharges, 37, 1e-9)
	approx(t, "total charges diff", rep.TotalChargesDiff, 14, 1e-9)
	if rep.ActualChargeBreakdown == nil || rep.ActualChargeBreakdown.Total != 37 {
		t.Fatalf("actual breakdown = %+v", rep.ActualChargeBreakdown)
	}
}

func TestRoundTripsProcessesSubEpsilonQuantity(t *testing.T) {
	qty := 1e-12
	trips, openQty, warnings := RoundTrips([]Fill{
		charged(10, "X", "buy", qty, 10, qty),
		charged(20, "X", "sell", qty, 11, qty),
	})
	if len(trips) != 1 || openQty != 0 || len(warnings) != 0 {
		t.Fatalf("trips=%d openQty=%v warnings=%v", len(trips), openQty, warnings)
	}
	tr := trips[0]
	if tr.Qty != qty || tr.EntryFills != 1 || tr.ExitFills != 1 {
		t.Fatalf("tiny trip = %+v", tr)
	}
	approx(t, "tiny entry", tr.EntryPrice, 10, 1e-9)
	approx(t, "tiny exit", tr.ExitPrice, 11, 1e-9)
	approx(t, "tiny gross", tr.GrossPnl, qty, 1e-24)
	approx(t, "tiny charges", tr.Charges, 2*qty, 1e-24)
}

func TestRoundTripsTinyPartialFlipPreservesResidual(t *testing.T) {
	const residual = 0.0000000005 // 5e-10, below the old fixed 1e-9 epsilon
	// Long 1.0 closed by a sell of 1.0 + residual: the excess must open a
	// genuine short position rather than being discarded.
	trips, openQty, warnings := RoundTrips([]Fill{
		charged(10, "X", "buy", 1, 100, 2),
		charged(20, "X", "sell", 1+residual, 110, 2+2*residual),
	})
	if len(trips) != 1 || len(warnings) != 1 {
		t.Fatalf("trips=%d openQty=%v warnings=%v", len(trips), openQty, warnings)
	}
	if !strings.Contains(warnings[0], "open short position") || !strings.Contains(warnings[0], "X") {
		t.Fatalf("open warning = %v", warnings)
	}
	approx(t, "open short residual", openQty, residual, 1e-15)
	tr := trips[0]
	if tr.Side != "long" || tr.Qty != 1 {
		t.Fatalf("completed trip = %+v", tr)
	}
	approx(t, "long gross", tr.GrossPnl, 10, 1e-9)
	approx(t, "long charges", tr.Charges, 2+2.0/1.0, 1e-9) // entry 2 + exit slice 2 (unit charge 2)
	// The residual sell charge is allocated at the fill's unit charge (2), so
	// it is not part of the closed trip; Reconcile tracks raw fill charges.
	if tr.Charges < 4 || tr.Charges > 4.00000001 {
		t.Fatalf("charges = %v", tr.Charges)
	}
}

func TestRoundTripsTinyPartialFlipReverseDirection(t *testing.T) {
	const residual = 0.0000000005
	trips, openQty, warnings := RoundTrips([]Fill{
		charged(10, "X", "sell", 1, 100, 0),
		charged(20, "X", "buy", 1+residual, 90, 0),
	})
	if len(trips) != 1 || len(warnings) != 1 {
		t.Fatalf("trips=%d openQty=%v warnings=%v", len(trips), openQty, warnings)
	}
	if !strings.Contains(warnings[0], "open long position") {
		t.Fatalf("open warning = %v", warnings)
	}
	approx(t, "open long residual", openQty, residual, 1e-15)
	if trips[0].Side != "short" || trips[0].Qty != 1 {
		t.Fatalf("completed trip = %+v", trips[0])
	}
	approx(t, "short gross", trips[0].GrossPnl, 10, 1e-9)
}

func TestRoundTripsTinyQuantitiesAndBoundaries(t *testing.T) {
	t.Run("tiny partial flip", func(t *testing.T) {
		const entry, exit = 1e-12, 1.5e-12
		trips, openQty, warnings := RoundTrips([]Fill{
			charged(10, "X", "buy", entry, 10, 1e-24),
			charged(20, "X", "sell", exit, 11, 1.5e-24),
		})
		if len(trips) != 1 || len(warnings) != 1 {
			t.Fatalf("trips=%d openQty=%v warnings=%v", len(trips), openQty, warnings)
		}
		approx(t, "open short", openQty, exit-entry, 1e-26)
		approx(t, "entry", trips[0].EntryPrice, 10, 1e-9)
		approx(t, "gross", trips[0].GrossPnl, 1e-12, 1e-24)
	})
	t.Run("tiny opening position", func(t *testing.T) {
		qty := 5e-13
		trips, openQty, warnings := RoundTrips([]Fill{charged(10, "X", "buy", qty, 100, 0)})
		if len(trips) != 0 || len(warnings) != 1 {
			t.Fatalf("trips=%d openQty=%v warnings=%v", len(trips), openQty, warnings)
		}
		approx(t, "open qty", openQty, qty, 1e-26)
	})
	t.Run("fractional cancellation closes cleanly", func(t *testing.T) {
		trips, openQty, warnings := RoundTrips([]Fill{
			charged(10, "X", "buy", 0.1, 100, 0),
			charged(20, "X", "buy", 0.2, 100, 0),
			charged(30, "X", "sell", 0.3, 101, 0),
		})
		if len(trips) != 1 || openQty != 0 || len(warnings) != 0 {
			t.Fatalf("trips=%d openQty=%v warnings=%v", len(trips), openQty, warnings)
		}
		approx(t, "qty", trips[0].Qty, 0.3, 1e-15)
		approx(t, "gross", trips[0].GrossPnl, 0.3, 1e-12)
	})
	t.Run("old epsilon boundaries survive", func(t *testing.T) {
		for _, residual := range []float64{0.999e-9, 1e-9, 1.001e-9} {
			trips, openQty, warnings := RoundTrips([]Fill{
				charged(10, "X", "buy", 1, 100, 0),
				charged(20, "X", "sell", 1+residual, 110, 0),
			})
			if len(trips) != 1 || len(warnings) != 1 {
				t.Fatalf("residual %g: trips=%d openQty=%v warnings=%v", residual, len(trips), openQty, warnings)
			}
			approx(t, "residual", openQty, residual, 1e-15)
		}
	})
	t.Run("charges allocated to tiny residual", func(t *testing.T) {
		const residual = 5e-10
		fs := []Fill{
			charged(10, "X", "buy", 1, 100, 1),
			charged(20, "X", "sell", 1+residual, 110, 2),
		}
		trips, openQty, warnings := RoundTrips(fs)
		if len(trips) != 1 || len(warnings) != 1 {
			t.Fatalf("trips=%d openQty=%v warnings=%v", len(trips), openQty, warnings)
		}
		approx(t, "open", openQty, residual, 1e-15)
		// Unit charge on the sell is 2/(1+residual); the closed trip gets 1
		// unit of that charge and the residual gets residual*unit.
		unit := 2.0 / (1 + residual)
		approx(t, "trip charges", trips[0].Charges, 1+unit, 1e-9)
		rep, err := Reconcile("run", "X", Expected{}, Import{ImportID: "tb-20260427T160000Z-11223344", Fills: fs, ChargesIncluded: true})
		if err != nil {
			t.Fatalf("reconcile: %v", err)
		}
		approx(t, "raw fill charges", rep.ActualFillCharges, 3, 1e-9)
		approx(t, "allocated trip charges", rep.TotalActualCharges, 1+unit, 1e-9)
	})
}
