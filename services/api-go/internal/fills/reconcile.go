package fills

import (
	"fmt"
	"sort"
	"strings"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

// RoundTrip is one flat-to-flat position built from actual fills. Entry and
// exit prices are quantity-weighted averages of the fills that built and
// closed the position.
type RoundTrip struct {
	Symbol     string  `json:"symbol"`
	Side       string  `json:"side"` // long | short
	EntryTs    int64   `json:"entry_ts"`
	ExitTs     int64   `json:"exit_ts"`
	Qty        float64 `json:"qty"`
	EntryPrice float64 `json:"entry_price"`
	ExitPrice  float64 `json:"exit_price"`
	GrossPnl   float64 `json:"gross_pnl"`
	EntryFills int     `json:"entry_fills"`
	ExitFills  int     `json:"exit_fills"`
}

type cycle struct {
	side          string
	entryTs       int64
	entryQty      float64
	entryNotional float64
	entryFills    int
	exitTs        int64
	exitQty       float64
	exitNotional  float64
	exitFills     int
}

func newCycle(f Fill, qty float64) *cycle {
	side := "long"
	if f.Side == "sell" {
		side = "short"
	}
	return &cycle{
		side:          side,
		entryTs:       f.Ts,
		entryQty:      qty,
		entryNotional: qty * f.Price,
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
	return RoundTrip{
		Symbol:     symbol,
		Side:       c.side,
		EntryTs:    c.entryTs,
		ExitTs:     c.exitTs,
		Qty:        c.entryQty,
		EntryPrice: entryPrice,
		ExitPrice:  exitPrice,
		GrossPnl:   gross,
		EntryFills: c.entryFills,
		ExitFills:  c.exitFills,
	}
}

// RoundTrips nets fills into flat-to-flat round trips per symbol in timestamp
// order. Any position left open at the end of the fills is reported through
// openQty and warnings rather than as a round trip. An opposite-side fill that
// exceeds the open quantity closes the position and flips the remainder into a
// new one at the same timestamp and price.
func RoundTrips(fills []Fill) (trips []RoundTrip, openQty float64, warnings []string) {
	trips = []RoundTrip{}
	warnings = []string{}
	const eps = 1e-9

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
			qty := f.Qty
			for qty > eps {
				if cur == nil {
					cur = newCycle(f, qty)
					break
				}
				sameSide := (cur.side == "long" && f.Side == "buy") ||
					(cur.side == "short" && f.Side == "sell")
				if sameSide {
					cur.entryQty += qty
					cur.entryNotional += qty * f.Price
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
				cur.exitFills++
				cur.exitTs = f.Ts
				qty -= take
				if cur.entryQty-cur.exitQty <= eps {
					trips = append(trips, cur.finish(sym))
					cur = nil
				}
			}
		}
		if cur != nil {
			if rem := cur.entryQty - cur.exitQty; rem > eps {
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
	EntryTsDiff  int64        `json:"entry_ts_diff"`
	ExitTsDiff   int64        `json:"exit_ts_diff"`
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

	Warnings    []string `json:"warnings"`
	Assumptions []string `json:"assumptions"`
}

const ReconcileVersion = "reconcile-v1"

var reconcileAssumptions = []string{
	"Actual fills for the symbol are netted flat-to-flat in timestamp order; entry and exit prices are quantity-weighted averages of the fills that built and closed each position.",
	"Actual round trips are paired with backtest trades in chronological order by index.",
	"Differences are actual minus expected: a positive entry diff means a higher buy price, a positive exit diff means a higher sell price.",
	"P&L comparison is gross (exit - entry) x qty; broker charges are not part of the actual side, so net_pnl is not compared.",
	"bps = diff / expected price x 10,000; averages are quantity-weighted over matched pairs.",
}

// Reconcile compares the expected trades of a backtest run for symbol with the
// actual fills in imp.
func Reconcile(runID, symbol string, expected []engine.Trade, imp Import) (Report, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return Report{}, fmt.Errorf("%w: run_id is required", ErrInvalid)
	}
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if symbol == "" {
		return Report{}, fmt.Errorf("%w: run has no symbol to reconcile against", ErrInvalid)
	}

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
			Index:       i,
			Expected:    e,
			Actual:      a,
			EntryDiff:   a.EntryPrice - e.EntryPrice,
			ExitDiff:    a.ExitPrice - e.ExitPrice,
			QtyDiff:     a.Qty - e.Qty,
			GrossDiff:   a.GrossPnl - e.GrossPnl,
			EntryTsDiff: a.EntryTs - e.EntryTs,
			ExitTsDiff:  a.ExitTs - e.ExitTs,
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
	if bpsWeight > 0 {
		rep.AvgEntryDiffBps = entryBpsSum / bpsWeight
		rep.AvgExitDiffBps = exitBpsSum / bpsWeight
	}

	for _, e := range expected[n:] {
		rep.TotalExpectedGross += e.GrossPnl
		rep.UnmatchedExpectedTrades = append(rep.UnmatchedExpectedTrades, e)
	}
	for _, a := range trips[n:] {
		rep.TotalActualGross += a.GrossPnl
		rep.UnmatchedActualTrips = append(rep.UnmatchedActualTrips, a)
	}
	rep.TotalExpectedGross += rep.MatchedExpectedGross
	rep.TotalActualGross += rep.MatchedActualGross
	rep.TotalGrossDiff = rep.TotalActualGross - rep.TotalExpectedGross

	if rep.UnmatchedExpected > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d expected trade(s) have no actual round trip", rep.UnmatchedExpected))
	}
	if rep.UnmatchedActual > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d actual round trip(s) have no expected backtest trade", rep.UnmatchedActual))
	}
	return rep, nil
}
