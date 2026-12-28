// Package attribution joins a saved backtest run's trades with the market
// regime states that prevailed before each trade was opened. It reports
// per-state sample sizes, win rates and P&L with confidence intervals so that
// small buckets are visibly uncertain. It is explanatory only: observational
// associations, never a forecast, recommendation or probability-of-profit
// claim.
package attribution

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

// Version is the attribution report schema/algorithm version.
const Version = "attribution-v1"

// Sample-size thresholds (in trades). Buckets below InsufficientBelow are
// anecdotal; below SmallBelow they are small samples; at or above SmallBelow
// they are treated as adequate for descriptive summaries only.
const (
	InsufficientBelow = 10
	SmallBelow        = 30
)

// z95 is the two-sided 95% normal quantile (1.95996...).
const z95 = 1.959963984540054

// Input is everything Compute needs to attribute a run's trades.
type Input struct {
	RunID             string
	RunCreatedAt      string
	Symbol            string
	Strategy          string
	InputsFingerprint string
	// RunBars is the bar count recorded on the run; Bars is the stored series
	// actually used for attribution. A mismatch is surfaced as a warning.
	RunBars int
	Bars    []engine.Bar
	Dataset *bars.Meta

	RegimeVersion string
	RegimeAsOfTs  int64
	Timeline      []engine.RegimeTimelinePoint
	CurrentStates States
	Trades        []engine.Trade
}

// States is the latest known regime vector.
type States struct {
	Trend         string `json:"trend"`
	Volatility    string `json:"volatility"`
	Participation string `json:"participation"`
	Event         string `json:"event"`
}

// Interval is a two-sided confidence interval for a bucket estimate.
type Interval struct {
	Low        float64 `json:"low"`
	High       float64 `json:"high"`
	Confidence float64 `json:"confidence"`
	Method     string  `json:"method"`
}

// Bucket summarises the trades opened in one regime state of one dimension.
type Bucket struct {
	State      string    `json:"state"`
	Trades     int       `json:"trades"`
	Wins       int       `json:"wins"`
	Losses     int       `json:"losses"`
	Breakeven  int       `json:"breakeven"`
	WinRate    float64   `json:"win_rate"`
	WinRateCI  *Interval `json:"win_rate_ci,omitempty"`
	GrossPnl   float64   `json:"gross_pnl"`
	NetPnl     float64   `json:"net_pnl"`
	Costs      float64   `json:"costs"`
	AvgNetPnl  float64   `json:"avg_net_pnl"`
	NetPnlCI   *Interval `json:"net_pnl_ci,omitempty"`
	Share      float64   `json:"share"`
	SampleTier string    `json:"sample_tier"`
}

// Dimension groups buckets for one regime axis (trend, volatility,
// participation or event).
type Dimension struct {
	Name    string   `json:"name"`
	Buckets []Bucket `json:"buckets"`
}

// TradeAttribution is one trade with the regime states used to attribute it.
type TradeAttribution struct {
	Index         int     `json:"index"`
	EntryTs       int64   `json:"entry_ts"`
	ExitTs        int64   `json:"exit_ts"`
	Qty           float64 `json:"qty"`
	GrossPnl      float64 `json:"gross_pnl"`
	Costs         float64 `json:"costs"`
	NetPnl        float64 `json:"net_pnl"`
	Win           bool    `json:"win"`
	Attributed    bool    `json:"attributed"`
	RegimeTs      int64   `json:"regime_ts"`
	Trend         string  `json:"trend"`
	Volatility    string  `json:"volatility"`
	Participation string  `json:"participation"`
	Event         string  `json:"event"`
}

// Thresholds documents the sample-size and confidence conventions used.
type Thresholds struct {
	InsufficientBelow int     `json:"insufficient_below"`
	SmallBelow        int     `json:"small_below"`
	ConfidenceLevel   float64 `json:"confidence_level"`
}

// Report is the deterministic attribution and review output for one run.
type Report struct {
	Version           string             `json:"version"`
	RunID             string             `json:"run_id"`
	RunCreatedAt      string             `json:"run_created_at,omitempty"`
	Symbol            string             `json:"symbol"`
	Strategy          string             `json:"strategy"`
	InputsFingerprint string             `json:"inputs_fingerprint,omitempty"`
	Trades            int                `json:"trades"`
	Attributed        int                `json:"attributed"`
	Wins              int                `json:"wins"`
	Losses            int                `json:"losses"`
	Breakeven         int                `json:"breakeven"`
	WinRate           float64            `json:"win_rate"`
	WinRateCI         *Interval          `json:"win_rate_ci,omitempty"`
	GrossPnl          float64            `json:"gross_pnl"`
	NetPnl            float64            `json:"net_pnl"`
	Costs             float64            `json:"costs"`
	AvgNetPnl         float64            `json:"avg_net_pnl"`
	NetPnlCI          *Interval          `json:"net_pnl_ci,omitempty"`
	Bars              int                `json:"bars"`
	BarsFirstTs       int64              `json:"bars_first_ts"`
	BarsLastTs        int64              `json:"bars_last_ts"`
	Dataset           *bars.Meta         `json:"dataset,omitempty"`
	RegimeVersion     string             `json:"regime_version"`
	RegimeAsOfTs      int64              `json:"regime_as_of_ts"`
	CurrentStates     States             `json:"current_states"`
	Dimensions        []Dimension        `json:"dimensions"`
	TradeAttribution  []TradeAttribution `json:"trade_attribution"`
	Thresholds        Thresholds         `json:"thresholds"`
	Warnings          []string           `json:"warnings"`
	Assumptions       []string           `json:"assumptions"`
	Limitations       []string           `json:"limitations"`
}

var assumptions = []string{
	"Each trade is attributed to the most recent stabilized regime timeline point from a bar strictly before its entry timestamp, so the context was known before the fill (backtest orders fill at the next bar's open).",
	"Wins are trades with net P&L > 0; break-even trades count as break-even (not wins). win_rate = wins / trades.",
	"Win-rate intervals are two-sided 95% Wilson score intervals; mean net P&L intervals are mean +/- 1.96 standard errors using the sample standard deviation.",
	"Sample tiers: fewer than 10 trades is insufficient, 10 to 29 is small, 30 or more is adequate. Tiers describe precision only, never tradability.",
	"Attribution is observational: a regime state describes the market context before entry and does not imply that the state caused the outcome.",
}

var limitations = []string{
	"Regime states come from the deterministic engine-rs classifier version recorded in regime_version; replaying with a different engine version or bar dataset can move trades between buckets.",
	"Only the run symbol's stored bars are used; no market-wide context (volatility index, breadth, scheduled events or expiry proximity beyond bar timestamps) is included.",
	"Small buckets show wide intervals on purpose; do not infer a pattern from a handful of trades or turn these splits into expectations about future returns.",
	"P&L and costs are the backtest's modelled values, not broker-executed results; reconcile actual fills with a tradebook import for execution review.",
}

// Compute attributes the trades of a run to the supplied regime timeline.
func Compute(in Input) (Report, error) {
	runID := strings.TrimSpace(in.RunID)
	if runID == "" {
		return Report{}, fmt.Errorf("attribution: run id is required")
	}
	symbol := strings.ToUpper(strings.TrimSpace(in.Symbol))
	if symbol == "" {
		return Report{}, fmt.Errorf("attribution: run has no symbol to attribute")
	}
	strategy := strings.TrimSpace(in.Strategy)
	if strategy == "" {
		strategy = "ema_cross"
	}

	timeline := make([]engine.RegimeTimelinePoint, len(in.Timeline))
	copy(timeline, in.Timeline)
	sort.SliceStable(timeline, func(i, j int) bool { return timeline[i].Ts < timeline[j].Ts })
	ts := make([]int64, len(timeline))
	for i, p := range timeline {
		ts[i] = p.Ts
	}

	warnings := []string{}
	if len(in.Trades) == 0 {
		warnings = append(warnings, "backtest run has no trades to attribute")
	}
	if len(in.Bars) != 0 && in.RunBars != 0 && len(in.Bars) != in.RunBars {
		warnings = append(warnings, fmt.Sprintf(
			"stored bars (%d) differ from the run's bar count (%d); attribution used the current stored series",
			len(in.Bars), in.RunBars))
	}

	rows := make([]TradeAttribution, 0, len(in.Trades))
	var beforeFirst int
	for i, t := range in.Trades {
		row := TradeAttribution{
			Index:         i,
			EntryTs:       t.EntryTs,
			ExitTs:        t.ExitTs,
			Qty:           t.Qty,
			GrossPnl:      t.GrossPnl,
			Costs:         t.Costs,
			NetPnl:        t.NetPnl,
			Win:           t.NetPnl > 0,
			Trend:         "unknown",
			Volatility:    "unknown",
			Participation: "unknown",
			Event:         "unknown",
		}
		// Latest timeline point strictly before the entry timestamp. Entries
		// after the last point still use it: it closed before the fill.
		pos := sort.Search(len(ts), func(k int) bool { return ts[k] >= t.EntryTs }) - 1
		switch {
		case len(ts) == 0:
			// Empty timeline: reported once in warnings, nothing to attribute.
		case t.EntryTs <= ts[0]:
			beforeFirst++
		case pos >= 0 && timeline[pos].Ts < t.EntryTs:
			p := timeline[pos]
			row.Attributed = true
			row.RegimeTs = p.Ts
			row.Trend = p.Trend
			row.Volatility = p.Volatility
			row.Participation = p.Participation
			row.Event = p.Event
		default:
			beforeFirst++
		}
		rows = append(rows, row)
	}
	if len(ts) == 0 && len(in.Trades) > 0 {
		warnings = append(warnings, "regime timeline is empty; no trade could be attributed to a regime state")
	}
	if beforeFirst > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"%d trade(s) opened before the first regime bar and have no regime context", beforeFirst))
	}

	rep := Report{
		Version:           Version,
		RunID:             runID,
		RunCreatedAt:      in.RunCreatedAt,
		Symbol:            symbol,
		Strategy:          strategy,
		InputsFingerprint: in.InputsFingerprint,
		Bars:              len(in.Bars),
		Dataset:           in.Dataset,
		RegimeVersion:     in.RegimeVersion,
		RegimeAsOfTs:      in.RegimeAsOfTs,
		CurrentStates:     in.CurrentStates,
		TradeAttribution:  rows,
		Thresholds: Thresholds{
			InsufficientBelow: InsufficientBelow,
			SmallBelow:        SmallBelow,
			ConfidenceLevel:   0.95,
		},
		Warnings:    warnings,
		Assumptions: append([]string(nil), assumptions...),
		Limitations: append([]string(nil), limitations...),
	}
	if len(in.Bars) > 0 {
		rep.BarsFirstTs = in.Bars[0].Ts
		rep.BarsLastTs = in.Bars[len(in.Bars)-1].Ts
	}

	var (
		wins, losses, breakeven int
		gross, net, costs       float64
		netVals                 []float64
		attributed              int
	)
	for _, r := range rows {
		rep.Trades++
		gross += r.GrossPnl
		net += r.NetPnl
		costs += r.Costs
		netVals = append(netVals, r.NetPnl)
		switch {
		case r.NetPnl > 0:
			wins++
		case r.NetPnl < 0:
			losses++
		default:
			breakeven++
		}
		if r.Attributed {
			attributed++
		}
	}
	rep.Wins, rep.Losses, rep.Breakeven = wins, losses, breakeven
	rep.Attributed = attributed
	rep.GrossPnl, rep.NetPnl, rep.Costs = gross, net, costs
	if rep.Trades > 0 {
		rep.WinRate = float64(wins) / float64(rep.Trades)
		rep.AvgNetPnl = net / float64(rep.Trades)
	}
	rep.WinRateCI = wilsonInterval(wins, rep.Trades)
	rep.NetPnlCI = meanInterval(netVals)

	rep.Dimensions = buildDimensions(rows)

	small, insufficient := 0, 0
	var bucketCount int
	for _, d := range rep.Dimensions {
		for _, b := range d.Buckets {
			bucketCount++
			switch b.SampleTier {
			case "insufficient":
				insufficient++
			case "small":
				small++
			}
		}
	}
	if insufficient > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"%d of %d regime buckets have fewer than %d trades (insufficient sample); treat them as anecdotal",
			insufficient, bucketCount, InsufficientBelow))
	}
	if small > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"%d of %d regime buckets have fewer than %d trades (small sample); interpret intervals cautiously",
			small, bucketCount, SmallBelow))
	}
	rep.Warnings = warnings
	// Attributed trades are the denominator for bucket shares.
	for di := range rep.Dimensions {
		for bi := range rep.Dimensions[di].Buckets {
			b := &rep.Dimensions[di].Buckets[bi]
			if attributed > 0 {
				b.Share = float64(b.Trades) / float64(attributed)
			}
		}
	}
	return rep, nil
}

type dimensionDef struct {
	name string
	get  func(TradeAttribution) string
}

var dimensionDefs = []dimensionDef{
	{"trend", func(r TradeAttribution) string { return r.Trend }},
	{"volatility", func(r TradeAttribution) string { return r.Volatility }},
	{"participation", func(r TradeAttribution) string { return r.Participation }},
	{"event", func(r TradeAttribution) string { return r.Event }},
}

func buildDimensions(rows []TradeAttribution) []Dimension {
	dims := make([]Dimension, 0, len(dimensionDefs))
	for _, def := range dimensionDefs {
		byState := map[string][]TradeAttribution{}
		for _, r := range rows {
			if !r.Attributed {
				continue
			}
			state := def.get(r)
			byState[state] = append(byState[state], r)
		}
		states := make([]string, 0, len(byState))
		for s := range byState {
			states = append(states, s)
		}
		sort.Strings(states)
		buckets := make([]Bucket, 0, len(states))
		for _, s := range states {
			buckets = append(buckets, buildBucket(s, byState[s]))
		}
		dims = append(dims, Dimension{Name: def.name, Buckets: buckets})
	}
	return dims
}

func buildBucket(state string, rows []TradeAttribution) Bucket {
	b := Bucket{State: state, Trades: len(rows)}
	var (
		netVals []float64
		net     float64
		gross   float64
		costs   float64
	)
	for _, r := range rows {
		netVals = append(netVals, r.NetPnl)
		net += r.NetPnl
		gross += r.GrossPnl
		costs += r.Costs
		switch {
		case r.NetPnl > 0:
			b.Wins++
		case r.NetPnl < 0:
			b.Losses++
		default:
			b.Breakeven++
		}
	}
	b.GrossPnl = gross
	b.NetPnl = net
	b.Costs = costs
	if b.Trades > 0 {
		b.WinRate = float64(b.Wins) / float64(b.Trades)
		b.AvgNetPnl = net / float64(b.Trades)
	}
	b.WinRateCI = wilsonInterval(b.Wins, b.Trades)
	b.NetPnlCI = meanInterval(netVals)
	switch {
	case b.Trades < InsufficientBelow:
		b.SampleTier = "insufficient"
	case b.Trades < SmallBelow:
		b.SampleTier = "small"
	default:
		b.SampleTier = "adequate"
	}
	return b
}

func wilsonInterval(wins, n int) *Interval {
	if n <= 0 {
		return nil
	}
	nf := float64(n)
	p := float64(wins) / nf
	z2 := z95 * z95
	denom := 1 + z2/nf
	center := (p + z2/(2*nf)) / denom
	half := (z95 / denom) * math.Sqrt(p*(1-p)/nf+z2/(4*nf*nf))
	lo, hi := center-half, center+half
	if lo < 0 {
		lo = 0
	}
	if hi > 1 {
		hi = 1
	}
	return &Interval{Low: lo, High: hi, Confidence: 0.95, Method: "wilson"}
}

func meanInterval(vals []float64) *Interval {
	n := len(vals)
	if n < 2 {
		return nil
	}
	var sum float64
	for _, v := range vals {
		sum += v
	}
	mean := sum / float64(n)
	var ss float64
	for _, v := range vals {
		d := v - mean
		ss += d * d
	}
	sd := math.Sqrt(ss / float64(n-1))
	se := sd / math.Sqrt(float64(n))
	return &Interval{Low: mean - z95*se, High: mean + z95*se, Confidence: 0.95, Method: "normal"}
}
