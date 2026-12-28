package attribution

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

func tr(entryTs int64, net float64) engine.Trade {
	const costs = 5.0
	return engine.Trade{
		EntryTs:  entryTs,
		ExitTs:   entryTs + 50,
		Qty:      1,
		GrossPnl: net + costs,
		Costs:    costs,
		NetPnl:   net,
	}
}

func pt(ts int64, trend, vol, part, event string) engine.RegimeTimelinePoint {
	return engine.RegimeTimelinePoint{Ts: ts, Trend: trend, Volatility: vol, Participation: part, Event: event}
}

func baseInput(trades []engine.Trade, timeline []engine.RegimeTimelinePoint) Input {
	return Input{
		RunID:             "20261228T090000-abc12345",
		RunCreatedAt:      "2026-12-28T03:30:00Z",
		Symbol:            "RELIANCE",
		Strategy:          "ema_cross",
		InputsFingerprint: "sha256:abc",
		RunBars:           4,
		Bars:              []engine.Bar{{Ts: 100}, {Ts: 200}, {Ts: 300}, {Ts: 400}},
		RegimeVersion:     "regime-v1",
		RegimeAsOfTs:      500,
		Timeline:          timeline,
		CurrentStates:     States{Trend: "trend-up", Volatility: "normal", Participation: "heavy", Event: "normal"},
		Trades:            trades,
	}
}

func findDim(t *testing.T, rep Report, name string) Dimension {
	t.Helper()
	for _, d := range rep.Dimensions {
		if d.Name == name {
			return d
		}
	}
	t.Fatalf("dimension %q not found", name)
	return Dimension{}
}

func findBucket(t *testing.T, d Dimension, state string) Bucket {
	t.Helper()
	for _, b := range d.Buckets {
		if b.State == state {
			return b
		}
	}
	t.Fatalf("bucket %q not found in dimension %q", state, d.Name)
	return Bucket{}
}

// Trading at the same timestamp as a timeline point must use the point before
// it, never the point itself: the fill happened at that bar's open, before the
// bar closed and the regime classifier observed it. Entries after the last
// point still use the last point (it closed before the fill).
func TestComputeStrictBeforeAttribution(t *testing.T) {
	tl := []engine.RegimeTimelinePoint{
		pt(100, "range", "low", "light", "normal"),
		pt(300, "trend-up", "normal", "heavy", "normal"),
		pt(500, "trend-down", "high", "heavy", "event"),
	}
	trades := []engine.Trade{
		tr(50, 10),  // before first point -> unattributed
		tr(100, 10), // equal to first point -> unattributed (no strictly prior point)
		tr(101, 10), // -> point 100
		tr(300, 10), // equal to point 300 -> point 100
		tr(301, 10), // -> point 300
		tr(500, 10), // equal to point 500 -> point 300
		tr(501, 10), // -> point 500
		tr(600, 10), // after last point -> point 500
	}
	rep, err := Compute(baseInput(trades, tl))
	if err != nil {
		t.Fatalf("Compute: %v", err)
	}
	if rep.Version != Version || rep.Trades != 8 || rep.Attributed != 6 {
		t.Fatalf("version/trades/attributed = %q/%d/%d", rep.Version, rep.Trades, rep.Attributed)
	}
	want := []struct {
		attributed bool
		regimeTs   int64
		trend      string
	}{
		{false, 0, "unknown"},
		{false, 0, "unknown"},
		{true, 100, "range"},
		{true, 100, "range"},
		{true, 300, "trend-up"},
		{true, 300, "trend-up"},
		{true, 500, "trend-down"},
		{true, 500, "trend-down"},
	}
	if len(rep.TradeAttribution) != len(want) {
		t.Fatalf("trade_attribution len = %d", len(rep.TradeAttribution))
	}
	for i, w := range want {
		row := rep.TradeAttribution[i]
		if row.Index != i || row.Attributed != w.attributed || row.RegimeTs != w.regimeTs || row.Trend != w.trend {
			t.Errorf("row[%d] = %+v, want attributed=%t regime_ts=%d trend=%q", i, row, w.attributed, w.regimeTs, w.trend)
		}
	}
	joined := strings.Join(rep.Warnings, "\n")
	if !strings.Contains(joined, "2 trade(s) opened before the first regime bar") {
		t.Errorf("want before-first warning, got %q", joined)
	}

	// Trades attributed to point 100: entries 101 and 300.
	trend := findDim(t, rep, "trend")
	rangeBucket := findBucket(t, trend, "range")
	if rangeBucket.Trades != 2 {
		t.Errorf("range bucket trades = %d, want 2", rangeBucket.Trades)
	}
	// 2 of 6 attributed.
	if math.Abs(rangeBucket.Share-2.0/6.0) > 1e-9 {
		t.Errorf("range share = %v, want 0.333...", rangeBucket.Share)
	}
}

func TestComputeSortsTimelineAndOverallStats(t *testing.T) {
	// Timeline deliberately out of order.
	tl := []engine.RegimeTimelinePoint{
		pt(400, "trend-up", "normal", "heavy", "normal"),
		pt(100, "range", "low", "light", "normal"),
	}
	trades := []engine.Trade{
		tr(200, 100), // win, attributed to 100
		tr(300, -40), // loss, attributed to 100
		tr(500, 0),   // breakeven, attributed to 400
		tr(600, -10), // loss, attributed to 400
	}
	in := baseInput(trades, tl)
	in.Dataset = &bars.Meta{Symbol: "RELIANCE", Source: "csv", Licence: "own", Entitlement: "own", Bars: 4}
	rep, err := Compute(in)
	if err != nil {
		t.Fatalf("Compute: %v", err)
	}
	if rep.RunID != in.RunID || rep.Symbol != "RELIANCE" || rep.Strategy != "ema_cross" || rep.RegimeVersion != "regime-v1" {
		t.Errorf("metadata wrong: %+v", rep)
	}
	if rep.Trades != 4 || rep.Attributed != 4 || rep.Wins != 1 || rep.Losses != 2 || rep.Breakeven != 1 {
		t.Errorf("counts = trades %d attributed %d wins %d losses %d breakeven %d", rep.Trades, rep.Attributed, rep.Wins, rep.Losses, rep.Breakeven)
	}
	if rep.WinRate != 0.25 {
		t.Errorf("win_rate = %v, want 0.25", rep.WinRate)
	}
	// Gross = sum(net+5) = 105-35+5-5 = 70; net = 50; costs = 20; avg = 12.5.
	if rep.GrossPnl != 70 || rep.NetPnl != 50 || rep.Costs != 20 || rep.AvgNetPnl != 12.5 {
		t.Errorf("pnl = gross %v net %v costs %v avg %v", rep.GrossPnl, rep.NetPnl, rep.Costs, rep.AvgNetPnl)
	}
	if rep.WinRateCI == nil || rep.WinRateCI.Method != "wilson" || rep.WinRateCI.Confidence != 0.95 {
		t.Fatalf("win_rate_ci = %+v", rep.WinRateCI)
	}
	if rep.WinRateCI.Low <= 0 || rep.WinRateCI.High < 0.25 || rep.WinRateCI.High > 1 {
		t.Errorf("win_rate_ci out of range: %+v", rep.WinRateCI)
	}
	if rep.NetPnlCI == nil || rep.NetPnlCI.Method != "normal" || rep.NetPnlCI.Low >= rep.AvgNetPnl || rep.NetPnlCI.High <= rep.AvgNetPnl {
		t.Fatalf("net_pnl_ci = %+v (avg %v)", rep.NetPnlCI, rep.AvgNetPnl)
	}
	if rep.Thresholds.InsufficientBelow != 10 || rep.Thresholds.SmallBelow != 30 || rep.Thresholds.ConfidenceLevel != 0.95 {
		t.Errorf("thresholds = %+v", rep.Thresholds)
	}
	if len(rep.Assumptions) != 5 || len(rep.Limitations) != 4 {
		t.Errorf("assumptions %d limitations %d", len(rep.Assumptions), len(rep.Limitations))
	}
	if rep.Bars != 4 || rep.BarsFirstTs != 100 || rep.BarsLastTs != 400 {
		t.Errorf("bars = %d (%d..%d)", rep.Bars, rep.BarsFirstTs, rep.BarsLastTs)
	}
	if rep.Dataset == nil || rep.Dataset.Symbol != "RELIANCE" {
		t.Errorf("dataset provenance missing: %+v", rep.Dataset)
	}
	if rep.CurrentStates.Trend != "trend-up" || rep.RegimeAsOfTs != 500 {
		t.Errorf("current states = %+v as_of %d", rep.CurrentStates, rep.RegimeAsOfTs)
	}
	if joined := strings.Join(rep.Warnings, "\n"); strings.Contains(joined, "opened before") || strings.Contains(joined, "opened after") {
		t.Errorf("unexpected attribution warnings: %v", rep.Warnings)
	}

	// Dimensions are emitted in fixed order with sorted state buckets.
	names := make([]string, len(rep.Dimensions))
	for i, d := range rep.Dimensions {
		names[i] = d.Name
	}
	if strings.Join(names, ",") != "trend,volatility,participation,event" {
		t.Errorf("dimension order = %v", names)
	}
	trend := rep.Dimensions[0]
	if len(trend.Buckets) != 2 || trend.Buckets[0].State != "range" || trend.Buckets[1].State != "trend-up" {
		t.Fatalf("trend buckets = %+v", trend.Buckets)
	}
	// range: trades 200 (+100) and 300 (-40).
	rb := trend.Buckets[0]
	if rb.Trades != 2 || rb.Wins != 1 || rb.Losses != 1 || rb.AvgNetPnl != 30 {
		t.Errorf("range bucket = %+v", rb)
	}
	if rb.WinRateCI == nil || rb.NetPnlCI == nil {
		t.Errorf("2-trade bucket should still carry intervals: %+v", rb)
	}
	// trend-up: trades 500 (breakeven) and 600 (-10).
	ub := trend.Buckets[1]
	if ub.Trades != 2 || ub.Wins != 0 || ub.Losses != 1 || ub.Breakeven != 1 || ub.NetPnl != -10 || ub.Costs != 10 || ub.GrossPnl != 0 {
		t.Errorf("trend-up bucket = %+v", ub)
	}

	// JSON shape: snake_case keys used by the API/web clients.
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"version":"attribution-v1"`, `"run_id"`, `"inputs_fingerprint"`, `"win_rate_ci"`,
		`"net_pnl_ci"`, `"trade_attribution"`, `"sample_tier"`, `"current_states"`,
		`"insufficient_below":10`, `"small_below":30`, `"confidence_level":0.95`,
		`"regime_version":"regime-v1"`, `"limitations"`, `"assumptions"`,
	} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("json missing %s", key)
		}
	}
}

func TestComputeBucketTiersSharesAndWarnings(t *testing.T) {
	var trades []engine.Trade
	// Timeline states: ts 100 -> trend-up, ts 1000 -> range, ts 2000 ->
	// trend-down in every dimension. 45 trades in trend-up (adequate: >= 30),
	// 15 in range (small: 10..29), 5 in trend-down (insufficient: < 10).
	tl := []engine.RegimeTimelinePoint{
		{Ts: 100, Trend: "trend-up", Volatility: "trend-up", Participation: "trend-up", Event: "trend-up"},
		{Ts: 1000, Trend: "range", Volatility: "range", Participation: "range", Event: "range"},
		{Ts: 2000, Trend: "trend-down", Volatility: "trend-down", Participation: "trend-down", Event: "trend-down"},
	}
	nextTs := int64(200)
	runGroup := func(n, wins int) {
		for i := 0; i < n; i++ {
			net := -5.0
			if i < wins {
				net = 10
			}
			trades = append(trades, tr(nextTs, net))
			nextTs++
		}
	}
	runGroup(45, 30) // attributed to ts 100
	nextTs = 1001
	runGroup(15, 8) // attributed to ts 1000
	nextTs = 2001
	runGroup(5, 2) // attributed to ts 2000
	rep, err := Compute(baseInput(trades, tl))
	if err != nil {
		t.Fatalf("Compute: %v", err)
	}
	if rep.Trades != 65 || rep.Attributed != 65 {
		t.Fatalf("trades = %d attributed = %d", rep.Trades, rep.Attributed)
	}
	trend := findDim(t, rep, "trend")
	if len(trend.Buckets) != 3 {
		t.Fatalf("trend buckets = %d: %+v", len(trend.Buckets), trend.Buckets)
	}
	up := findBucket(t, trend, "trend-up")
	if up.Trades != 45 || up.Wins != 30 || up.Losses != 15 || up.SampleTier != "adequate" {
		t.Errorf("trend-up = %+v", up)
	}
	if math.Abs(up.WinRate-30.0/45.0) > 1e-12 {
		t.Errorf("trend-up win_rate = %v", up.WinRate)
	}
	if math.Abs(up.Share-45.0/65.0) > 1e-12 {
		t.Errorf("trend-up share = %v", up.Share)
	}
	if up.WinRateCI == nil || up.NetPnlCI == nil {
		t.Errorf("trend-up intervals missing: %+v", up)
	}
	rng := findBucket(t, trend, "range")
	if rng.Trades != 15 || rng.Wins != 8 || rng.SampleTier != "small" {
		t.Errorf("range = %+v", rng)
	}
	if math.Abs(rng.Share-15.0/65.0) > 1e-12 {
		t.Errorf("range share = %v", rng.Share)
	}
	down := findBucket(t, trend, "trend-down")
	if down.Trades != 5 || down.Wins != 2 || down.SampleTier != "insufficient" {
		t.Errorf("trend-down = %+v", down)
	}
	if math.Abs(down.Share-5.0/65.0) > 1e-12 {
		t.Errorf("trend-down share = %v", down.Share)
	}
	// Single-trade buckets have a win-rate interval (with n=1) but no mean CI.
	single := buildBucket("x", []TradeAttribution{{NetPnl: 10, GrossPnl: 15, Costs: 5}})
	if single.WinRateCI == nil {
		t.Errorf("single-trade bucket should carry a Wilson interval")
	}
	if single.NetPnlCI != nil {
		t.Errorf("single-trade bucket should not carry a normal interval: %+v", single.NetPnlCI)
	}
	if single.SampleTier != "insufficient" {
		t.Errorf("single-trade tier = %q", single.SampleTier)
	}

	// All four dimensions carry the same 3 buckets: 4 insufficient, 4 small.
	joined := strings.Join(rep.Warnings, "\n")
	if !strings.Contains(joined, "4 of 12 regime buckets have fewer than 10 trades (insufficient sample); treat them as anecdotal") {
		t.Errorf("missing insufficient warning: %q", joined)
	}
	if !strings.Contains(joined, "4 of 12 regime buckets have fewer than 30 trades (small sample); interpret intervals cautiously") {
		t.Errorf("missing small warning: %q", joined)
	}
}

func TestComputeEmptyTimeline(t *testing.T) {
	rep, err := Compute(baseInput([]engine.Trade{tr(200, 10), tr(300, -10)}, nil))
	if err != nil {
		t.Fatalf("Compute: %v", err)
	}
	if rep.Attributed != 0 || rep.Trades != 2 {
		t.Errorf("attributed = %d trades = %d", rep.Attributed, rep.Trades)
	}
	if len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], "regime timeline is empty") {
		t.Errorf("warnings = %v", rep.Warnings)
	}
	if rep.TradeAttribution[0].Attributed || rep.TradeAttribution[0].Trend != "unknown" {
		t.Errorf("row = %+v", rep.TradeAttribution[0])
	}
	for _, d := range rep.Dimensions {
		if len(d.Buckets) != 0 {
			t.Errorf("dimension %q has buckets with empty timeline: %+v", d.Name, d.Buckets)
		}
	}
}

func TestComputeNoTrades(t *testing.T) {
	tl := []engine.RegimeTimelinePoint{pt(100, "trend-up", "normal", "heavy", "normal")}
	rep, err := Compute(baseInput(nil, tl))
	if err != nil {
		t.Fatalf("Compute: %v", err)
	}
	if rep.Trades != 0 || rep.Attributed != 0 || rep.WinRate != 0 || rep.AvgNetPnl != 0 {
		t.Errorf("empty run stats not zero: %+v", rep)
	}
	if rep.WinRateCI != nil || rep.NetPnlCI != nil {
		t.Errorf("empty run should have nil intervals: %+v %+v", rep.WinRateCI, rep.NetPnlCI)
	}
	if len(rep.Warnings) != 1 || rep.Warnings[0] != "backtest run has no trades to attribute" {
		t.Errorf("warnings = %v", rep.Warnings)
	}
	if rep.TradeAttribution == nil || len(rep.TradeAttribution) != 0 {
		t.Errorf("trade_attribution should be an empty array, got %#v", rep.TradeAttribution)
	}
}

func TestComputeBarsMismatchWarning(t *testing.T) {
	in := baseInput([]engine.Trade{tr(200, 10)}, []engine.RegimeTimelinePoint{pt(100, "range", "low", "light", "normal")})
	in.RunBars = 10 // run recorded 10 bars
	in.Bars = in.Bars[:3]
	rep, err := Compute(in)
	if err != nil {
		t.Fatalf("Compute: %v", err)
	}
	joined := strings.Join(rep.Warnings, "\n")
	if !strings.Contains(joined, "stored bars (3) differ from the run's bar count (10)") {
		t.Errorf("want mismatch warning, got %q", joined)
	}
	if rep.Bars != 3 || rep.BarsLastTs != 300 {
		t.Errorf("bars = %d last = %d", rep.Bars, rep.BarsLastTs)
	}
	// No bars at all: no mismatch warning, no bar bounds.
	in.Bars = nil
	in.RunBars = 0
	rep, err = Compute(in)
	if err != nil {
		t.Fatalf("Compute (no bars): %v", err)
	}
	if strings.Contains(strings.Join(rep.Warnings, "\n"), "differ") {
		t.Errorf("unexpected mismatch warning: %v", rep.Warnings)
	}
	if rep.Bars != 0 || rep.BarsFirstTs != 0 || rep.BarsLastTs != 0 {
		t.Errorf("bar bounds should be zero: %d %d %d", rep.Bars, rep.BarsFirstTs, rep.BarsLastTs)
	}
}

func TestComputeValidation(t *testing.T) {
	if _, err := Compute(Input{Symbol: "X"}); err == nil || !strings.Contains(err.Error(), "run id is required") {
		t.Errorf("missing run id err = %v", err)
	}
	if _, err := Compute(Input{RunID: "r1"}); err == nil || !strings.Contains(err.Error(), "no symbol") {
		t.Errorf("missing symbol err = %v", err)
	}
	// Lowercase symbol is normalised; empty strategy defaults to ema_cross.
	rep, err := Compute(Input{RunID: "r1", Symbol: " reliance "})
	if err != nil {
		t.Fatalf("defaults: %v", err)
	}
	if rep.Symbol != "RELIANCE" || rep.Strategy != "ema_cross" {
		t.Errorf("normalised = %q / %q", rep.Symbol, rep.Strategy)
	}
}

func TestWilsonInterval(t *testing.T) {
	if wilsonInterval(0, 0) != nil {
		t.Fatalf("n=0 should return nil")
	}
	iv := wilsonInterval(5, 10)
	if iv == nil || iv.Method != "wilson" || iv.Confidence != 0.95 {
		t.Fatalf("interval = %+v", iv)
	}
	// Reference value for 5/10: 0.2366 .. 0.7634.
	if math.Abs(iv.Low-0.2366) > 1e-3 || math.Abs(iv.High-0.7634) > 1e-3 {
		t.Errorf("5/10 interval = %.4f..%.4f", iv.Low, iv.High)
	}
	if math.Abs((iv.Low+iv.High)/2-0.5) > 1e-9 {
		t.Errorf("5/10 interval not centred on 0.5: %+v", iv)
	}
	// Clamped at 0 and 1 for degenerate proportions.
	if lo := wilsonInterval(0, 5); lo == nil || lo.Low != 0 || lo.High <= 0 || lo.High >= 1 {
		t.Errorf("0/5 interval = %+v", lo)
	}
	if hi := wilsonInterval(5, 5); hi == nil || hi.High != 1 || hi.Low <= 0 || hi.Low >= 1 {
		t.Errorf("5/5 interval = %+v", hi)
	}
	// Wider interval with fewer samples.
	small, large := wilsonInterval(30, 45), wilsonInterval(300, 450)
	if small == nil || large == nil || (small.High-small.Low) <= (large.High-large.Low) {
		t.Errorf("expected smaller bucket to have wider interval: small=%+v large=%+v", small, large)
	}
}

func TestMeanInterval(t *testing.T) {
	if meanInterval(nil) != nil || meanInterval([]float64{1}) != nil {
		t.Fatalf("fewer than 2 samples should return nil")
	}
	iv := meanInterval([]float64{10, 20, 30})
	if iv == nil || iv.Method != "normal" || iv.Confidence != 0.95 {
		t.Fatalf("interval = %+v", iv)
	}
	// mean 20, sample sd 10, se 10/sqrt(3), half = 1.95996*5.7735 = 11.3158.
	if math.Abs(iv.Low-(20-11.3158)) > 2e-3 || math.Abs(iv.High-(20+11.3158)) > 2e-3 {
		t.Errorf("10/20/30 interval = %.4f..%.4f", iv.Low, iv.High)
	}
	// {10,20}: sample sd sqrt(50), se 5, half 9.7998.
	two := meanInterval([]float64{10, 20})
	if two == nil || math.Abs(two.Low-(15-9.7998)) > 2e-3 || math.Abs(two.High-(15+9.7998)) > 2e-3 {
		t.Errorf("10/20 interval = %+v", two)
	}
	// All identical values: zero-width interval.
	flat := meanInterval([]float64{7, 7, 7})
	if flat == nil || flat.Low != 7 || flat.High != 7 {
		t.Errorf("flat interval = %+v", flat)
	}
}
