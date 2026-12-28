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
	rep, err := Reconcile("run-1", "reliance", expected, imp)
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
	rep, err := Reconcile("run-2", "RELIANCE", expected, Import{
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
	rep, err = Reconcile("run-3", "RELIANCE", expected, Import{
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
	rep, err := Reconcile("run-4", "RELIANCE", nil, Import{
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
	if _, err := Reconcile("", "RELIANCE", nil, Import{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty run id error = %v", err)
	}
	if _, err := Reconcile("run-1", " ", nil, Import{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty symbol error = %v", err)
	}
}
