package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/attribution"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/runs"
)

const attributionBarsCSV = "ts,open,high,low,close,volume\n" +
	"100,100,101,99,100.5,10\n" +
	"200,100.5,102,100,101.5,12\n" +
	"300,101.5,103,101,102,11\n" +
	"400,102.5,104,102,103.5,15\n"

// seedAttributionRun creates a server whose engine answers both Backtest and
// Regime, imports 4 bars for RELIANCE and persists a symbol-based run with two
// trades (entries at 250 and 450).
func seedAttributionRun(t *testing.T) (*fakeRegimeEngine, *Server, string, *bytes.Buffer) {
	t.Helper()
	fb := &fakeRegimeEngine{report: regimeReport("trend-up", "normal", "heavy", "normal")}
	fb.fakeBacktester.report = &engine.Report{
		FinalEquity:    200000,
		TotalReturnPct: 0,
		TotalCosts:     44.72,
		Trades: []engine.Trade{
			{EntryTs: 250, EntryPrice: 100, ExitTs: 300, ExitPrice: 102, Qty: 1, GrossPnl: 112.5, Costs: 22.36, NetPnl: 90.14},
			{EntryTs: 450, EntryPrice: 102, ExitTs: 500, ExitPrice: 101, Qty: 1, GrossPnl: -75, Costs: 22.36, NetPnl: -97.36},
		},
		EquityCurve: [][2]float64{{250, 200000}, {500, 199992.78}},
	}
	s, auditBuf := serverWithBacktester(t, fb)
	if rec := importCSV(t, s.Handler(), "RELIANCE", attributionBarsCSV); rec.Code != http.StatusOK {
		t.Fatalf("import bars: %d %s", rec.Code, rec.Body.String())
	}
	rec := postJSON(t, s.Handler(), "/api/v1/backtests", map[string]any{
		"symbol":   "RELIANCE",
		"strategy": map[string]any{"type": "ema_cross", "fast": 1, "slow": 2, "qty": 75.0},
		"config":   map[string]any{"initial_equity": 200000.0},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("seed run: %d %s", rec.Code, rec.Body.String())
	}
	var resp backtestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.RunID == "" {
		t.Fatalf("seed decode: %v %s", err, rec.Body.String())
	}
	return fb, s, resp.RunID, auditBuf
}

func TestBacktestAttributionOK(t *testing.T) {
	fb, s, runID, auditBuf := seedAttributionRun(t)
	if fb.fakeBacktester.calls != 1 {
		t.Fatalf("backtest calls = %d", fb.fakeBacktester.calls)
	}
	rec := do(t, s.Handler(), http.MethodGet, "/api/v1/backtests/"+runID+"/attribution")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content-type = %q", ct)
	}
	var rep attribution.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if rep.Version != attribution.Version || rep.RunID != runID || rep.Symbol != "RELIANCE" || rep.Strategy != "ema_cross" {
		t.Fatalf("header fields wrong: %+v", rep)
	}
	if rep.InputsFingerprint == "" || rep.RunCreatedAt == "" {
		t.Errorf("fingerprint/created_at missing: %q %q", rep.InputsFingerprint, rep.RunCreatedAt)
	}
	if rep.Trades != 2 || rep.Attributed != 2 || rep.Wins != 1 || rep.Losses != 1 || rep.Breakeven != 0 {
		t.Errorf("counts = trades %d attributed %d wins %d losses %d", rep.Trades, rep.Attributed, rep.Wins, rep.Losses)
	}
	if rep.WinRate != 0.5 || math.Abs(rep.NetPnl-(-7.22)) > 1e-9 || math.Abs(rep.Costs-44.72) > 1e-9 || math.Abs(rep.GrossPnl-37.5) > 1e-9 {
		t.Errorf("aggregates = win_rate %v net %v costs %v gross %v", rep.WinRate, rep.NetPnl, rep.Costs, rep.GrossPnl)
	}
	if rep.WinRateCI == nil || rep.NetPnlCI == nil {
		t.Errorf("intervals missing: %+v %+v", rep.WinRateCI, rep.NetPnlCI)
	}
	// Regime engine was re-run on the stored series.
	if fb.calls != 1 || fb.gotReq.Symbol != "RELIANCE" || len(fb.gotReq.Bars) != 4 {
		t.Errorf("regime call = %d req = %+v", fb.calls, fb.gotReq)
	}
	if rep.RegimeVersion != "regime-v1" || rep.RegimeAsOfTs != 400 {
		t.Errorf("regime = %q as_of %d", rep.RegimeVersion, rep.RegimeAsOfTs)
	}
	// Latest timeline point at ts 400 carries trend-up/normal/heavy/normal.
	if rep.CurrentStates.Trend != "trend-up" || rep.CurrentStates.Volatility != "normal" ||
		rep.CurrentStates.Participation != "heavy" || rep.CurrentStates.Event != "normal" {
		t.Errorf("current states = %+v", rep.CurrentStates)
	}
	// Provenance from the imported series.
	if rep.Bars != 4 || rep.BarsFirstTs != 100 || rep.BarsLastTs != 400 {
		t.Errorf("bars = %d (%d..%d)", rep.Bars, rep.BarsFirstTs, rep.BarsLastTs)
	}
	if rep.Dataset == nil || rep.Dataset.Symbol != "RELIANCE" || rep.Dataset.Bars != 4 {
		t.Errorf("dataset = %+v", rep.Dataset)
	}
	// Trade 0 (entry 250) -> timeline point 100 (uncertain), trade 1 (entry
	// 450) -> timeline point 400 (trend-up). No look-ahead at ts 400.
	if len(rep.TradeAttribution) != 2 {
		t.Fatalf("trade_attribution len = %d", len(rep.TradeAttribution))
	}
	r0, r1 := rep.TradeAttribution[0], rep.TradeAttribution[1]
	if !r0.Attributed || r0.RegimeTs != 100 || r0.Trend != "uncertain" || r0.Event != "normal" || !r0.Win {
		t.Errorf("row0 = %+v", r0)
	}
	if !r1.Attributed || r1.RegimeTs != 400 || r1.Trend != "trend-up" || r1.Participation != "heavy" || r1.Win {
		t.Errorf("row1 = %+v", r1)
	}
	// Dimensions: 4 axes in fixed order; trend has buckets uncertain=1, trend-up=1.
	if len(rep.Dimensions) != 4 {
		t.Fatalf("dimensions = %d", len(rep.Dimensions))
	}
	order := []string{"trend", "volatility", "participation", "event"}
	for i, d := range rep.Dimensions {
		if d.Name != order[i] {
			t.Errorf("dimension[%d] = %q, want %q", i, d.Name, order[i])
		}
	}
	trend := rep.Dimensions[0]
	if len(trend.Buckets) != 2 || trend.Buckets[0].State != "trend-up" || trend.Buckets[1].State != "uncertain" {
		t.Fatalf("trend buckets = %+v", trend.Buckets)
	}
	if trend.Buckets[0].Trades != 1 || trend.Buckets[0].Wins != 0 || trend.Buckets[0].Losses != 1 || trend.Buckets[0].SampleTier != "insufficient" {
		t.Errorf("trend-up bucket = %+v", trend.Buckets[0])
	}
	if trend.Buckets[1].Trades != 1 || trend.Buckets[1].Wins != 1 || trend.Buckets[1].Losses != 0 || trend.Buckets[1].SampleTier != "insufficient" {
		t.Errorf("uncertain bucket = %+v", trend.Buckets[1])
	}
	if rep.Thresholds.InsufficientBelow != 10 || rep.Thresholds.SmallBelow != 30 || rep.Thresholds.ConfidenceLevel != 0.95 {
		t.Errorf("thresholds = %+v", rep.Thresholds)
	}
	if len(rep.Assumptions) != 5 || len(rep.Limitations) != 4 {
		t.Errorf("assumptions %d limitations %d", len(rep.Assumptions), len(rep.Limitations))
	}
	joined := strings.Join(rep.Warnings, "\n")
	// trend 2 + volatility 2 + participation 2 + event 1 = 7 buckets, all < 10 trades.
	if !strings.Contains(joined, "7 of 7 regime buckets have fewer than 10 trades (insufficient sample)") {
		t.Errorf("missing insufficient-sample warning: %q", joined)
	}
	audit := auditBuf.String()
	if !strings.Contains(audit, `"action":"attribution_evaluated"`) || !strings.Contains(audit, runID) ||
		!strings.Contains(audit, "trades=2 attributed=2 buckets=7") {
		t.Errorf("audit missing event: %s", audit)
	}
}

func TestBacktestAttributionStoredBarsMismatchWarns(t *testing.T) {
	_, s, runID, _ := seedAttributionRun(t)
	// A 5th bar arrives after the run was recorded (run.Bars == 4).
	extra := attributionBarsCSV + "500,103.5,105,103,104.5,9\n"
	if rec := importCSV(t, s.Handler(), "RELIANCE", extra); rec.Code != http.StatusOK {
		t.Fatalf("import extra bar: %d %s", rec.Code, rec.Body.String())
	}
	rec := do(t, s.Handler(), http.MethodGet, "/api/v1/backtests/"+runID+"/attribution")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var rep attribution.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if rep.Bars != 5 || rep.BarsLastTs != 500 {
		t.Errorf("bars = %d last = %d", rep.Bars, rep.BarsLastTs)
	}
	if !strings.Contains(strings.Join(rep.Warnings, "\n"), "stored bars (5) differ from the run's bar count (4)") {
		t.Errorf("missing mismatch warning: %v", rep.Warnings)
	}
}

func TestBacktestAttributionUnavailableWithoutRegimeEngine(t *testing.T) {
	fb := &fakeBacktester{report: &engine.Report{FinalEquity: 200000, Trades: []engine.Trade{}, EquityCurve: [][2]float64{{100, 200000}}}}
	s, _ := serverWithBacktester(t, fb)
	rec := postJSON(t, s.Handler(), "/api/v1/backtests", validBacktestBody())
	var resp backtestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.RunID == "" {
		t.Fatalf("seed decode: %v %s", err, rec.Body.String())
	}
	got := do(t, s.Handler(), http.MethodGet, "/api/v1/backtests/"+resp.RunID+"/attribution")
	if got.Code != http.StatusServiceUnavailable || !strings.Contains(got.Body.String(), "regime engine not configured") {
		t.Fatalf("status = %d body = %s", got.Code, got.Body.String())
	}
}

func TestBacktestAttributionErrors(t *testing.T) {
	fb, s, runID, _ := seedAttributionRun(t)
	h := s.Handler()

	if rec := do(t, h, http.MethodGet, "/api/v1/backtests/-bad/attribution"); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid id: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(t, h, http.MethodGet, "/api/v1/backtests/does-not-exist/attribution"); rec.Code != http.StatusNotFound {
		t.Errorf("missing run: %d %s", rec.Code, rec.Body.String())
	}

	// Inline-bars run has no symbol to attribute.
	rec := postJSON(t, h, "/api/v1/backtests", validBacktestBody())
	var inline backtestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &inline); err != nil || inline.RunID == "" {
		t.Fatalf("inline seed: %v %s", err, rec.Body.String())
	}
	got := do(t, h, http.MethodGet, "/api/v1/backtests/"+inline.RunID+"/attribution")
	if got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), "run has no symbol to attribute") {
		t.Errorf("inline run: %d %s", got.Code, got.Body.String())
	}

	// Symbol-based run whose stored series has been removed.
	orphan := &runs.Run{Symbol: "TCS", Bars: 2, Report: &engine.Report{Trades: []engine.Trade{}}}
	if err := s.runs.Save(orphan); err != nil {
		t.Fatalf("save orphan run: %v", err)
	}
	got = do(t, h, http.MethodGet, "/api/v1/backtests/"+orphan.ID+"/attribution")
	if got.Code != http.StatusNotFound || !strings.Contains(got.Body.String(), "no stored bars for symbol") || !strings.Contains(got.Body.String(), "TCS") {
		t.Errorf("missing bars: %d %s", got.Code, got.Body.String())
	}

	// Engine failure mapping.
	cases := []struct {
		err  error
		code int
		body string
	}{
		{engine.ErrRejected, http.StatusUnprocessableEntity, "rejected"},
		{context.DeadlineExceeded, http.StatusGatewayTimeout, "engine timeout"},
		{fmt.Errorf("connection refused"), http.StatusBadGateway, "engine failure"},
	}
	for _, c := range cases {
		fb.err = c.err
		got := do(t, h, http.MethodGet, "/api/v1/backtests/"+runID+"/attribution")
		if got.Code != c.code || !strings.Contains(strings.ToLower(got.Body.String()), c.body) {
			t.Errorf("engine err %v: %d %s (want %d %q)", c.err, got.Code, got.Body.String(), c.code, c.body)
		}
	}
}

func TestCurrentStatesSnapshotFallback(t *testing.T) {
	rep := regimeReport("trend-down", "high", "light", "event")
	rep.Timeline = nil
	st := currentStates(rep)
	if st.Trend != "trend-down" || st.Volatility != "high" || st.Participation != "light" || st.Event != "event" {
		t.Errorf("snapshot fallback = %+v", st)
	}
	// With a timeline, the point with the greatest ts wins even if unsorted.
	rep.Timeline = []engine.RegimeTimelinePoint{
		{Ts: 500, Trend: "trend-up", Volatility: "normal", Participation: "heavy", Event: "normal"},
		{Ts: 100, Trend: "range", Volatility: "low", Participation: "light", Event: "normal"},
	}
	st = currentStates(rep)
	if st.Trend != "trend-up" || st.Volatility != "normal" {
		t.Errorf("latest timeline point = %+v", st)
	}
}
