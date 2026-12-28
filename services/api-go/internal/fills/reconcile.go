package fills

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

// RoundTrip is one flat-to-flat position built from actual fills. Entry and
// exit prices are quantity-weighted averages of the fills that built and
// closed the position. Charges are the fill charges allocated to the round
// trip (pro-rata by quantity when a fill is split); NetPnl is GrossPnl minus
// Charges. When the import carries no charge columns, Charges is zero and
// NetPnl equals GrossPnl.
type RoundTrip struct {
	Symbol     string  `json:"symbol"`
	Side       string  `json:"side"` // long | short
	EntryTs    int64   `json:"entry_ts"`
	ExitTs     int64   `json:"exit_ts"`
	Qty        float64 `json:"qty"`
	EntryPrice float64 `json:"entry_price"`
	ExitPrice  float64 `json:"exit_price"`
	GrossPnl   float64 `json:"gross_pnl"`
	Charges    float64 `json:"charges"`
	NetPnl     float64 `json:"net_pnl"`
	EntryFills int     `json:"entry_fills"`
	ExitFills  int     `json:"exit_fills"`
}

type cycle struct {
	side          string
	entryTs       int64
	entryQty      float64
	entryNotional float64
	entryCharges  float64
	entryFills    int
	exitTs        int64
	exitQty       float64
	exitNotional  float64
	exitCharges   float64
	exitFills     int
}

func newCycle(f Fill, qty, charge float64) *cycle {
	side := "long"
	if f.Side == "sell" {
		side = "short"
	}
	return &cycle{
		side:          side,
		entryTs:       f.Ts,
		entryQty:      qty,
		entryNotional: qty * f.Price,
		entryCharges:  charge,
		entryFills:    1,
		exitTs:        f.Ts,
	}
}

func (c *cycle) finish(symbol string) RoundTrip {
	entryPrice := c.entryNotional / c.entryQty
	exitPrice := c.exitNotional / c.exitQty
	gross := (exitPrice - entryPrice) * c.entryQty
	if c.side == "short" {
		gross = (entryPrice - exitPrice) * c.entryQty
	}
	charges := c.entryCharges + c.exitCharges
	return RoundTrip{
		Symbol:     symbol,
		Side:       c.side,
		EntryTs:    c.entryTs,
		ExitTs:     c.exitTs,
		Qty:        c.entryQty,
		EntryPrice: entryPrice,
		ExitPrice:  exitPrice,
		GrossPnl:   gross,
		Charges:    charges,
		NetPnl:     gross - charges,
		EntryFills: c.entryFills,
		ExitFills:  c.exitFills,
	}
}

// quantityTolerance returns a magnitude-relative tolerance for comparing
// quantities after subtraction/summation. It scales with the operands instead
// of using a fixed absolute epsilon, so genuine tiny fills and partial flips
// (for example a 5e-10 remainder from a 1.0 position) are preserved while
// binary floating-point cancellation noise is ignored.
func quantityTolerance(a, b float64) float64 {
	scale := math.Max(math.Abs(a), math.Abs(b))
	if scale == 0 {
		return 0
	}
	// A conservative handful of ulps covers accumulated weighted-average and
	// split-fill arithmetic without erasing economic quantities.
	return 64 * (math.Nextafter(scale, math.Inf(1)) - scale)
}

// fillChargeUnit returns the charge per unit quantity of one fill (0 when the
// fill carries no charges).
func fillChargeUnit(f Fill) float64 {
	if f.Charges == nil || f.Qty <= 0 {
		return 0
	}
	return f.Charges.Total / f.Qty
}

// RoundTrips nets fills into flat-to-flat round trips per symbol in timestamp
// order. Any position left open at the end of the fills is reported through
// openQty and warnings rather than as a round trip. An opposite-side fill that
// exceeds the open quantity closes the position and flips the remainder into a
// new one at the same timestamp and price. Fill charges are allocated to the
// round trips pro-rata by quantity.
func RoundTrips(fills []Fill) (trips []RoundTrip, openQty float64, warnings []string) {
	trips = []RoundTrip{}
	warnings = []string{}

	bySym := map[string][]Fill{}
	var symbols []string
	for _, f := range fills {
		if _, ok := bySym[f.Symbol]; !ok {
			symbols = append(symbols, f.Symbol)
		}
		bySym[f.Symbol] = append(bySym[f.Symbol], f)
	}
	sort.Strings(symbols)

	for _, sym := range symbols {
		fs := bySym[sym]
		sort.SliceStable(fs, func(i, j int) bool { return fs[i].Ts < fs[j].Ts })
		var cur *cycle
		for _, f := range fs {
			unitCharge := fillChargeUnit(f)
			qty := f.Qty
			for qty > 0 {
				if cur == nil {
					cur = newCycle(f, qty, unitCharge*qty)
					break
				}
				sameSide := (cur.side == "long" && f.Side == "buy") ||
					(cur.side == "short" && f.Side == "sell")
				if sameSide {
					cur.entryQty += qty
					cur.entryNotional += qty * f.Price
					cur.entryCharges += unitCharge * qty
					cur.entryFills++
					break
				}
				remaining := cur.entryQty - cur.exitQty
				take := qty
				if take > remaining {
					take = remaining
				}
				cur.exitQty += take
				cur.exitNotional += take * f.Price
				cur.exitCharges += unitCharge * take
				cur.exitFills++
				cur.exitTs = f.Ts
				qty -= take
				if qty <= quantityTolerance(f.Qty, take) {
					qty = 0 // discard floating-point residue from a split fill
				}
				if cur.entryQty-cur.exitQty <= quantityTolerance(cur.entryQty, cur.exitQty) {
					cur.exitQty = cur.entryQty
					trips = append(trips, cur.finish(sym))
					cur = nil
				}
			}
		}
		if cur != nil {
			if rem := cur.entryQty - cur.exitQty; rem > quantityTolerance(cur.entryQty, cur.exitQty) {
				openQty += rem
				warnings = append(warnings, fmt.Sprintf("open %s position left at end of fills: %g units of %s ignored", cur.side, rem, sym))
			}
		}
	}

	sort.SliceStable(trips, func(i, j int) bool {
		if trips[i].EntryTs != trips[j].EntryTs {
			return trips[i].EntryTs < trips[j].EntryTs
		}
		if trips[i].ExitTs != trips[j].ExitTs {
			return trips[i].ExitTs < trips[j].ExitTs
		}
		return trips[i].Symbol < trips[j].Symbol
	})
	return trips, openQty, warnings
}

// Pair matches one expected backtest trade with one actual round trip.
// Differences are actual minus expected.
type Pair struct {
	Index        int          `json:"index"`
	Expected     engine.Trade `json:"expected"`
	Actual       RoundTrip    `json:"actual"`
	EntryDiff    float64      `json:"entry_diff"`
	ExitDiff     float64      `json:"exit_diff"`
	EntryDiffBps float64      `json:"entry_diff_bps"`
	ExitDiffBps  float64      `json:"exit_diff_bps"`
	QtyDiff      float64      `json:"qty_diff"`
	GrossDiff    float64      `json:"gross_diff"`
	// ActualCharges is the round trip's allocated fill charges; ActualNetPnl
	// is its gross P&L minus those charges. CostsDiff and NetDiff compare the
	// actual side against the expected trade's modelled costs and net P&L.
	// Charges are zero when the import has no charge columns (see
	// Report.ChargesIncluded).
	ActualCharges float64 `json:"actual_charges"`
	ActualNetPnl  float64 `json:"actual_net_pnl"`
	CostsDiff     float64 `json:"costs_diff"`
	NetDiff       float64 `json:"net_diff"`
	EntryTsDiff   int64   `json:"entry_ts_diff"`
	ExitTsDiff    int64   `json:"exit_ts_diff"`
}

// Expected is the backtest side of a reconciliation: the run's trades and the
// modelled cost breakdown from the run report.
type Expected struct {
	Trades        []engine.Trade
	CostBreakdown engine.CostBreakdown
}

// Report is the deterministic outcome of reconciling a saved backtest run
// against an actual tradebook import.
type Report struct {
	Version                 string         `json:"version"`
	RunID                   string         `json:"run_id"`
	ImportID                string         `json:"import_id"`
	Symbol                  string         `json:"symbol"`
	ActualFills             int            `json:"actual_fills"`
	OtherSymbolFills        int            `json:"other_symbol_fills"`
	OtherSymbols            []string       `json:"other_symbols,omitempty"`
	ExpectedTrades          int            `json:"expected_trades"`
	ActualTrades            int            `json:"actual_trades"`
	Matched                 int            `json:"matched"`
	UnmatchedExpected       int            `json:"unmatched_expected"`
	UnmatchedActual         int            `json:"unmatched_actual"`
	OpenQty                 float64        `json:"open_qty"`
	Pairs                   []Pair         `json:"pairs"`
	UnmatchedExpectedTrades []engine.Trade `json:"unmatched_expected_trades"`
	UnmatchedActualTrips    []RoundTrip    `json:"unmatched_actual_trips"`

	TotalExpectedGross   float64 `json:"total_expected_gross"`
	TotalActualGross     float64 `json:"total_actual_gross"`
	TotalGrossDiff       float64 `json:"total_gross_diff"`
	MatchedExpectedGross float64 `json:"matched_expected_gross"`
	MatchedActualGross   float64 `json:"matched_actual_gross"`
	MatchedGrossDiff     float64 `json:"matched_gross_diff"`
	AvgEntryDiffBps      float64 `json:"avg_entry_diff_bps"`
	AvgExitDiffBps       float64 `json:"avg_exit_diff_bps"`

	// ChargesIncluded reports whether any fill of the reconciled symbol
	// carried actual charges. When false, actual charges are zero everywhere
	// and the net/cost comparisons equal the gross comparison minus modelled
	// costs; read them as unavailable, not as a zero-charge result.
	ChargesIncluded       bool                  `json:"charges_included"`
	FillsWithCharges      int                   `json:"fills_with_charges"`
	ActualFillCharges     float64               `json:"actual_fill_charges"`
	ActualChargeBreakdown *ChargeBreakdown      `json:"actual_charge_breakdown,omitempty"`
	TotalExpectedCosts    float64               `json:"total_expected_costs"`
	TotalChargesDiff      float64               `json:"total_charges_diff"`
	RunCostBreakdown      *engine.CostBreakdown `json:"run_cost_breakdown,omitempty"`
	TotalExpectedNet      float64               `json:"total_expected_net"`
	TotalActualCharges    float64               `json:"total_actual_charges"`
	TotalActualNet        float64               `json:"total_actual_net"`
	TotalNetDiff          float64               `json:"total_net_diff"`
	MatchedExpectedCosts  float64               `json:"matched_expected_costs"`
	MatchedExpectedNet    float64               `json:"matched_expected_net"`
	MatchedActualCharges  float64               `json:"matched_actual_charges"`
	MatchedActualNet      float64               `json:"matched_actual_net"`
	MatchedCostsDiff      float64               `json:"matched_costs_diff"`
	MatchedNetDiff        float64               `json:"matched_net_diff"`

	Warnings    []string `json:"warnings"`
	Assumptions []string `json:"assumptions"`
}

const ReconcileVersion = "reconcile-v2"

var reconcileAssumptions = []string{
	"Actual fills for the symbol are netted flat-to-flat in timestamp order; entry and exit prices are quantity-weighted averages of the fills that built and closed each position.",
	"Actual round trips are paired with backtest trades in chronological order by index.",
	"Differences are actual minus expected: a positive entry diff means a higher buy price, a positive exit diff means a higher sell price.",
	"Gross P&L comparison is (exit - entry) x qty; net P&L comparison uses actual fill charges when the import carries charge columns (see charges_included).",
	"Actual fill charges: a total charges column is authoritative when present; otherwise the total is the sum of the brokerage, STT/CTT, exchange transaction, stamp duty, SEBI fee and GST components.",
	"Round-trip charges allocate each fill's charges pro-rata by quantity when a fill is split across round trips; charges on fills left in an open position are excluded from round trips.",
	"Actual net P&L = gross P&L - allocated charges; costs diff = actual charges - expected costs; net diff = actual net P&L - expected net P&L. Without charge columns actual charges are treated as zero, so net comparison is unavailable.",
	"total_charges_diff = actual fill charges (all fills of the symbol) - total expected costs (all run trades); component comparison measures actual fill charges against the run's modelled cost breakdown and is only meaningful when the compared fill and trade sets match.",
	"bps = diff / expected price x 10,000; averages are quantity-weighted over matched pairs.",
}

// Reconcile compares the expected trades and modelled costs of a backtest run
// for symbol with the actual fills in imp.
func Reconcile(runID, symbol string, exp Expected, imp Import) (Report, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return Report{}, fmt.Errorf("%w: run_id is required", ErrInvalid)
	}
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if symbol == "" {
		return Report{}, fmt.Errorf("%w: run has no symbol to reconcile against", ErrInvalid)
	}
	expected := exp.Trades

	var (
		filtered   []Fill
		otherSym   = map[string]bool{}
		otherFills int
	)
	for _, f := range imp.Fills {
		if strings.EqualFold(f.Symbol, symbol) {
			filtered = append(filtered, f)
			continue
		}
		otherFills++
		otherSym[f.Symbol] = true
	}
	otherSymbols := make([]string, 0, len(otherSym))
	for s := range otherSym {
		otherSymbols = append(otherSymbols, s)
	}
	sort.Strings(otherSymbols)

	var (
		fillsWithCharges  int
		actualFillCharges float64
		actualBreakdown   ChargeBreakdown
	)
	for _, f := range filtered {
		if f.Charges == nil {
			continue
		}
		fillsWithCharges++
		actualFillCharges += f.Charges.Total
		actualBreakdown.Brokerage += f.Charges.Brokerage
		actualBreakdown.STT += f.Charges.STT
		actualBreakdown.ExchangeTxn += f.Charges.ExchangeTxn
		actualBreakdown.StampDuty += f.Charges.StampDuty
		actualBreakdown.SEBIFee += f.Charges.SEBIFee
		actualBreakdown.GST += f.Charges.GST
	}
	chargesIncluded := fillsWithCharges > 0

	trips, openQty, warnings := RoundTrips(filtered)
	if warnings == nil {
		warnings = []string{}
	}
	if otherFills > 0 {
		warnings = append(warnings, fmt.Sprintf("ignored %d fill(s) for other symbols in the import: %s", otherFills, strings.Join(otherSymbols, ", ")))
	}
	if len(filtered) == 0 {
		warnings = append(warnings, fmt.Sprintf("no fills for %s in import %s", symbol, imp.ImportID))
	}
	if len(expected) == 0 {
		warnings = append(warnings, "backtest run has no trades to reconcile")
	}
	switch {
	case !chargesIncluded:
		warnings = append(warnings, fmt.Sprintf("no charges on %s fills in import %s; actual charges and net P&L comparison are unavailable", symbol, imp.ImportID))
	case fillsWithCharges < len(filtered):
		warnings = append(warnings, fmt.Sprintf("%d of %d %s fill(s) have no charges; missing charges are treated as zero", len(filtered)-fillsWithCharges, len(filtered), symbol))
	}

	n := len(expected)
	if len(trips) < n {
		n = len(trips)
	}
	rep := Report{
		Version:                 ReconcileVersion,
		RunID:                   runID,
		ImportID:                imp.ImportID,
		Symbol:                  symbol,
		ActualFills:             len(filtered),
		OtherSymbolFills:        otherFills,
		OtherSymbols:            otherSymbols,
		ExpectedTrades:          len(expected),
		ActualTrades:            len(trips),
		Matched:                 n,
		UnmatchedExpected:       len(expected) - n,
		UnmatchedActual:         len(trips) - n,
		OpenQty:                 openQty,
		Pairs:                   make([]Pair, 0, n),
		UnmatchedExpectedTrades: []engine.Trade{},
		UnmatchedActualTrips:    []RoundTrip{},
		ChargesIncluded:         chargesIncluded,
		FillsWithCharges:        fillsWithCharges,
		Warnings:                warnings,
		Assumptions:             append([]string(nil), reconcileAssumptions...),
	}

	var (
		bpsWeight, entryBpsSum, exitBpsSum float64
	)
	for i := 0; i < n; i++ {
		e := expected[i]
		a := trips[i]
		p := Pair{
			Index:         i,
			Expected:      e,
			Actual:        a,
			EntryDiff:     a.EntryPrice - e.EntryPrice,
			ExitDiff:      a.ExitPrice - e.ExitPrice,
			QtyDiff:       a.Qty - e.Qty,
			GrossDiff:     a.GrossPnl - e.GrossPnl,
			ActualCharges: a.Charges,
			ActualNetPnl:  a.NetPnl,
			CostsDiff:     a.Charges - e.Costs,
			NetDiff:       a.NetPnl - e.NetPnl,
			EntryTsDiff:   a.EntryTs - e.EntryTs,
			ExitTsDiff:    a.ExitTs - e.ExitTs,
		}
		if e.EntryPrice > 0 {
			p.EntryDiffBps = p.EntryDiff / e.EntryPrice * 10000
		}
		if e.ExitPrice > 0 {
			p.ExitDiffBps = p.ExitDiff / e.ExitPrice * 10000
		}
		rep.Pairs = append(rep.Pairs, p)
		rep.MatchedExpectedGross += e.GrossPnl
		rep.MatchedActualGross += a.GrossPnl
		rep.MatchedExpectedCosts += e.Costs
		rep.MatchedExpectedNet += e.NetPnl
		rep.MatchedActualCharges += a.Charges
		rep.MatchedActualNet += a.NetPnl
		w := e.Qty
		if w <= 0 {
			w = a.Qty
		}
		if w > 0 {
			bpsWeight += w
			entryBpsSum += p.EntryDiffBps * w
			exitBpsSum += p.ExitDiffBps * w
		}
	}
	rep.MatchedGrossDiff = rep.MatchedActualGross - rep.MatchedExpectedGross
	rep.MatchedCostsDiff = rep.MatchedActualCharges - rep.MatchedExpectedCosts
	rep.MatchedNetDiff = rep.MatchedActualNet - rep.MatchedExpectedNet
	if bpsWeight > 0 {
		rep.AvgEntryDiffBps = entryBpsSum / bpsWeight
		rep.AvgExitDiffBps = exitBpsSum / bpsWeight
	}

	for _, e := range expected[n:] {
		rep.UnmatchedExpectedTrades = append(rep.UnmatchedExpectedTrades, e)
	}
	for _, a := range trips[n:] {
		rep.UnmatchedActualTrips = append(rep.UnmatchedActualTrips, a)
	}
	for _, e := range expected {
		rep.TotalExpectedGross += e.GrossPnl
		rep.TotalExpectedCosts += e.Costs
		rep.TotalExpectedNet += e.NetPnl
	}
	for _, a := range trips {
		rep.TotalActualGross += a.GrossPnl
		rep.TotalActualCharges += a.Charges
		rep.TotalActualNet += a.NetPnl
	}
	rep.TotalGrossDiff = rep.TotalActualGross - rep.TotalExpectedGross
	rep.TotalNetDiff = rep.TotalActualNet - rep.TotalExpectedNet

	if chargesIncluded {
		rep.ActualFillCharges = actualFillCharges
		actualBreakdown.Total = actualFillCharges
		rep.ActualChargeBreakdown = &actualBreakdown
		rb := exp.CostBreakdown
		rep.RunCostBreakdown = &rb
		rep.TotalChargesDiff = rep.ActualFillCharges - rep.TotalExpectedCosts
	}

	if rep.UnmatchedExpected > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d expected trade(s) have no actual round trip", rep.UnmatchedExpected))
	}
	if rep.UnmatchedActual > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d actual round trip(s) have no expected backtest trade", rep.UnmatchedActual))
	}
	if chargesIncluded && (rep.UnmatchedExpected > 0 || rep.UnmatchedActual > 0 || rep.OpenQty > 0) {
		rep.Warnings = append(rep.Warnings, "charge comparison covers all fills and trades, not only matched pairs (unmatched trades or open positions present)")
	}
	return rep, nil
}
