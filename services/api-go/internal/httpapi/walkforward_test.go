package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

type fakeWalkForwardEngine struct {
	fakeBacktester
	report *engine.WalkForwardReport
	err    error
	gotReq engine.WalkForwardRequest
	calls  int
}

func (f *fakeWalkForwardEngine) WalkForward(ctx context.Context, req engine.WalkForwardRequest) (*engine.WalkForwardReport, error) {
	f.calls++
	f.gotReq = req
	if f.err != nil {
		return nil, f.err
	}
	return f.report, nil
}

func wfBars(n int) []map[string]any {
	out := make([]map[string]any, 0, n)
	for i := 0; i < n; i++ {
		base := 100.0 + float64(i)
		out = append(out, map[string]any{
			"ts":     100 + i*100,
			"open":   base,
			"high":   base + 1.0,
			"low":    base - 1.0,
			"close":  base + 0.5,
			"volume": 100.0,
		})
	}
	return out
}

func wfReport() *engine.WalkForwardReport {
	wr := 0.5
	pf := 1.25
	return &engine.WalkForwardReport{
		Version: "walkforward-v2",
		Windows: []engine.WalkForwardWindow{
			{
				Index: 0, TrainStartTs: 100, TrainEndTs: 600, TestStartTs: 700, TestEndTs: 800,
				TrainBars: 6, TestBars: 2, Fast: 2, Slow: 3,
				Train: engine.Metrics{Trades: 2, FinalEquity: 101000, TotalReturnPct: 0.5, MaxDrawdownPct: 0.3, TotalCosts: 120, WinRate: &wr},
				Test:  engine.Metrics{Trades: 1, FinalEquity: 100800, TotalReturnPct: 0.8, MaxDrawdownPct: 0.1, TotalCosts: 60, WinRate: &wr},
			},
		},
		OOS:                 engine.Metrics{Trades: 1, FinalEquity: 100800, TotalReturnPct: 0.8, MaxDrawdownPct: 0.1, TotalCosts: 60, WinRate: &wr, ProfitFactor: &pf},
		OOSEquityCurve:      [][2]float64{{700, 100100}, {800, 100800}},
		Benchmark:           engine.Metrics{Trades: 1, FinalEquity: 102000, TotalReturnPct: 2.0, TotalCosts: 55, WinRate: &wr},
		OOSBars:             2,
		TotalBars:           12,
		CandidatesPerWindow: 2,
	}
}

func validWalkForwardBody() map[string]any {
	return map[string]any{
		"bars":   wfBars(12),
		"config": map[string]any{"qty": 75.0, "initial_equity": 200000.0, "slippage_bps": 1.0, "segment": "futures"},
		"walkforward": map[string]any{
			"train_bars": 6, "test_bars": 2,
			"fast_grid": []int{1, 2}, "slow_grid": []int{3},
		},
	}
}

func TestWalkForwardNotConfiguredReturns503(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	rec := postJSON(t, s.Handler(), "/api/v1/walkforward", validWalkForwardBody())
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	s2, _ := serverWithBacktester(t, &fakeBacktester{})
	rec = postJSON(t, s2.Handler(), "/api/v1/walkforward", validWalkForwardBody())
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("backtest-only engine: status = %d, want 503", rec.Code)
	}
}

func TestWalkForwardHappyPath(t *testing.T) {
	fb := &fakeWalkForwardEngine{report: wfReport()}
	s, auditBuf := serverWithBacktester(t, fb)
	rec := postJSON(t, s.Handler(), "/api/v1/walkforward", validWalkForwardBody())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Symbol string                    `json:"symbol"`
		Report *engine.WalkForwardReport `json:"report"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Report == nil || resp.Report.Version != "walkforward-v2" || len(resp.Report.Windows) != 1 {
		t.Fatalf("unexpected report: %+v", resp.Report)
	}
	if resp.Report.OOS.ProfitFactor == nil || *resp.Report.OOS.ProfitFactor != 1.25 {
		t.Fatalf("unexpected oos metrics: %+v", resp.Report.OOS)
	}
	if fb.calls != 1 || len(fb.gotReq.Bars) != 12 || fb.gotReq.WalkForward == nil {
		t.Fatalf("engine not called correctly: calls=%d req=%+v", fb.calls, fb.gotReq)
	}
	wf := fb.gotReq.WalkForward
	if wf.TrainBars != 6 || wf.TestBars != 2 || len(wf.FastGrid) != 2 || len(wf.SlowGrid) != 1 {
		t.Fatalf("walkforward spec not forwarded: %+v", wf)
	}
	if fb.gotReq.Config.Qty == nil || *fb.gotReq.Config.Qty != 75.0 || fb.gotReq.Config.Segment != "futures" {
		t.Fatalf("config not forwarded: %+v", fb.gotReq.Config)
	}
	if !strings.Contains(auditBuf.String(), `"action":"walkforward_run"`) {
		t.Fatalf("audit event missing: %s", auditBuf.String())
	}
}

func TestWalkForwardDefaultGridsAreFilled(t *testing.T) {
	fb := &fakeWalkForwardEngine{report: wfReport()}
	s, _ := serverWithBacktester(t, fb)
	body := map[string]any{
		"bars":        wfBars(40),
		"config":      map[string]any{"qty": 10.0},
		"walkforward": map[string]any{"train_bars": 30, "test_bars": 5},
	}
	rec := postJSON(t, s.Handler(), "/api/v1/walkforward", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	wf := fb.gotReq.WalkForward
	if wf == nil || fmt.Sprint(wf.FastGrid) != "[3 5 8 13]" || fmt.Sprint(wf.SlowGrid) != "[13 21 34]" {
		t.Fatalf("default grids not filled: %+v", wf)
	}
}

func TestWalkForwardSymbolFlowLoadsStoredBars(t *testing.T) {
	fb := &fakeWalkForwardEngine{report: wfReport()}
	s, _ := serverWithBacktester(t, fb)
	h := s.Handler()

	var b strings.Builder
	b.WriteString("ts,open,high,low,close,volume\n")
	for i := 0; i < 12; i++ {
		base := 100 + i
		fmt.Fprintf(&b, "%d,%d,%d,%d,%d.5,100\n", 100+i*100, base, base+1, base-1, base)
	}
	impReq := httptest.NewRequest(http.MethodPost, "/api/v1/bars/import?symbol=WF-FUT", strings.NewReader(b.String()))
	impRec := httptest.NewRecorder()
	h.ServeHTTP(impRec, impReq)
	if impRec.Code != http.StatusOK {
		t.Fatalf("import status = %d, body = %s", impRec.Code, impRec.Body.String())
	}

	rec := postJSON(t, h, "/api/v1/walkforward", map[string]any{
		"symbol":      "WF-FUT",
		"config":      map[string]any{"qty": 10.0},
		"walkforward": map[string]any{"train_bars": 6, "test_bars": 2, "fast_grid": []int{1}, "slow_grid": []int{3}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Symbol string `json:"symbol"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Symbol != "WF-FUT" {
		t.Fatalf("symbol not echoed: %s", rec.Body.String())
	}
	if fb.calls != 1 || len(fb.gotReq.Bars) != 12 || fb.gotReq.Bars[0].Ts != 100 {
		t.Fatalf("stored bars not passed to engine: calls=%d bars=%d", fb.calls, len(fb.gotReq.Bars))
	}

	// Unknown symbol → 400 before the engine is called.
	callsBefore := fb.calls
	rec = postJSON(t, h, "/api/v1/walkforward", map[string]any{
		"symbol":      "NOPE",
		"config":      map[string]any{"qty": 10.0},
		"walkforward": map[string]any{"train_bars": 6, "test_bars": 2, "fast_grid": []int{1}, "slow_grid": []int{3}},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown symbol status = %d, want 400", rec.Code)
	}
	// Both symbol and bars → 400.
	body := validWalkForwardBody()
	body["symbol"] = "WF-FUT"
	rec = postJSON(t, h, "/api/v1/walkforward", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("both symbol+bars status = %d, want 400", rec.Code)
	}
	if fb.calls != callsBefore {
		t.Fatalf("engine must not be called for invalid symbol requests")
	}
}

func TestWalkForwardValidationErrors(t *testing.T) {
	fb := &fakeWalkForwardEngine{report: wfReport()}
	s, _ := serverWithBacktester(t, fb)

	cases := map[string]func(m map[string]any){
		"missing walkforward": func(m map[string]any) { delete(m, "walkforward") },
		"train<2":             func(m map[string]any) { m["walkforward"].(map[string]any)["train_bars"] = 1 },
		"test<2":              func(m map[string]any) { m["walkforward"].(map[string]any)["test_bars"] = 1 },
		"bars too short": func(m map[string]any) {
			m["walkforward"].(map[string]any)["train_bars"] = 10
			m["walkforward"].(map[string]any)["test_bars"] = 5
		},
		"missing qty": func(m map[string]any) { m["config"].(map[string]any)["qty"] = 0.0 },
		"zero fast":   func(m map[string]any) { m["walkforward"].(map[string]any)["fast_grid"] = []int{0, 2} },
		"zero slow":   func(m map[string]any) { m["walkforward"].(map[string]any)["slow_grid"] = []int{0, 3} },
		"no valid candidate": func(m map[string]any) {
			m["walkforward"].(map[string]any)["fast_grid"] = []int{5}
			m["walkforward"].(map[string]any)["slow_grid"] = []int{2}
		},
		"bad segment":  func(m map[string]any) { m["config"].(map[string]any)["segment"] = "commodities" },
		"bad slippage": func(m map[string]any) { m["config"].(map[string]any)["slippage_bps"] = 5000.0 },
		"bad equity":   func(m map[string]any) { m["config"].(map[string]any)["initial_equity"] = -1.0 },
		"bad cost schedule": func(m map[string]any) {
			m["config"].(map[string]any)["cost_schedule"] = "nse-fno-1999"
		},
		"bad participation": func(m map[string]any) {
			m["config"].(map[string]any)["max_participation_pct"] = 150.0
		},
		"bad override": func(m map[string]any) {
			m["config"].(map[string]any)["cost_overrides"] = map[string]any{"stt_futures_sell": -0.1}
		},
		"contract not supported": func(m map[string]any) {
			m["config"].(map[string]any)["contract"] = map[string]any{
				"expiry": "2026-04-28", "lots": 1, "lot_size": 50.0,
			}
		},
		"bad bar":       func(m map[string]any) { m["bars"].([]map[string]any)[0]["high"] = 1.0 },
		"unknown field": func(m map[string]any) { m["walkforwrad"] = m["walkforward"] },
		"one bar":       func(m map[string]any) { m["bars"] = m["bars"].([]map[string]any)[:1] },
		"bad exchange":  func(m map[string]any) { m["config"].(map[string]any)["exchange"] = "NYSE" },
		"commodity_class on nse": func(m map[string]any) {
			cfg := m["config"].(map[string]any)
			cfg["exchange"] = "NSE"
			cfg["commodity_class"] = "agri"
		},
		"unknown commodity class": func(m map[string]any) {
			cfg := m["config"].(map[string]any)
			cfg["exchange"] = "MCX"
			cfg["commodity_class"] = "energy"
		},
		"nse schedule on mcx": func(m map[string]any) {
			cfg := m["config"].(map[string]any)
			cfg["exchange"] = "MCX"
			cfg["cost_schedule"] = "nse-fno-2026-04"
		},
		"mcx schedule on nse": func(m map[string]any) {
			m["config"].(map[string]any)["cost_schedule"] = "mcx-com-2026-04"
		},
		"agri schedule on non-agri": func(m map[string]any) {
			cfg := m["config"].(map[string]any)
			cfg["exchange"] = "MCX"
			cfg["cost_schedule"] = "mcx-com-agri-2026-04"
		},
		"non-agri schedule on agri": func(m map[string]any) {
			cfg := m["config"].(map[string]any)
			cfg["exchange"] = "MCX"
			cfg["commodity_class"] = "agri"
			cfg["cost_schedule"] = "mcx-com-2026-04"
		},
	}
	for name, mutate := range cases {
		body := validWalkForwardBody()
		mutate(body)
		rec := postJSON(t, s.Handler(), "/api/v1/walkforward", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400 (body=%s)", name, rec.Code, rec.Body.String())
		}
	}

	// Candidate explosion is rejected.
	body := validWalkForwardBody()
	fast := make([]int, 60)
	slow := make([]int, 60)
	for i := range fast {
		fast[i] = i + 1
		slow[i] = i + 1
	}
	body["walkforward"] = map[string]any{"train_bars": 6, "test_bars": 2, "fast_grid": fast, "slow_grid": slow}
	rec := postJSON(t, s.Handler(), "/api/v1/walkforward", body)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "candidate") {
		t.Errorf("too many candidates: status = %d body = %s", rec.Code, rec.Body.String())
	}

	// Workload guard: 5000 bars, train 1000, test 2 → 2000 windows × 25 candidates.
	bigBody := map[string]any{
		"bars":        wfBars(5000),
		"config":      map[string]any{"qty": 10.0},
		"walkforward": map[string]any{"train_bars": 1000, "test_bars": 2, "fast_grid": []int{1, 2, 3, 4, 5}, "slow_grid": []int{10, 100, 300, 600, 1000}},
	}
	rec = postJSON(t, s.Handler(), "/api/v1/walkforward", bigBody)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "workload") {
		t.Errorf("workload guard: status = %d body = %s", rec.Code, rec.Body.String())
	}

	// Malformed JSON.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/walkforward", strings.NewReader("{not json"))
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("malformed JSON: status = %d, want 400", rec.Code)
	}

	if fb.calls != 0 {
		t.Fatalf("engine must not be called on validation failures, got %d calls", fb.calls)
	}
}

func TestWalkForwardEngineErrorMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"rejected", fmt.Errorf("%w: bad grid", engine.ErrRejected), http.StatusUnprocessableEntity},
		{"timeout", fmt.Errorf("engine: %w", context.DeadlineExceeded), http.StatusGatewayTimeout},
		{"transport", errors.New("exec: not found"), http.StatusBadGateway},
	}
	for _, tc := range cases {
		s, _ := serverWithBacktester(t, &fakeWalkForwardEngine{err: tc.err})
		rec := postJSON(t, s.Handler(), "/api/v1/walkforward", validWalkForwardBody())
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d (body=%s)", tc.name, rec.Code, tc.want, rec.Body.String())
		}
	}
}

func TestWalkForwardMethodNotAllowed(t *testing.T) {
	s, _ := serverWithBacktester(t, &fakeWalkForwardEngine{})
	rec := do(t, s.Handler(), http.MethodGet, "/api/v1/walkforward")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

func TestMetaReportsWalkForwardEnabled(t *testing.T) {
	s, _ := serverWithBacktester(t, &fakeWalkForwardEngine{})
	rec := do(t, s.Handler(), http.MethodGet, "/api/v1/meta")
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["walkforward_enabled"] != true {
		t.Fatalf("walkforward_enabled = %v", body["walkforward_enabled"])
	}
	s2, _ := serverWithBacktester(t, &fakeBacktester{})
	rec = do(t, s2.Handler(), http.MethodGet, "/api/v1/meta")
	body = map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["walkforward_enabled"] != false {
		t.Fatalf("backtest-only: walkforward_enabled = %v", body["walkforward_enabled"])
	}
}

func TestWalkForwardForwardsCostAndLiquidityConfig(t *testing.T) {
	fb := &fakeWalkForwardEngine{report: wfReport()}
	s, _ := serverWithBacktester(t, fb)
	body := validWalkForwardBody()
	cfg := body["config"].(map[string]any)
	cfg["cost_schedule"] = "NSE-FNO-2026-03"
	cfg["cost_overrides"] = map[string]any{"brokerage_per_order": 0.0}
	cfg["max_participation_pct"] = 2.5

	rec := postJSON(t, s.Handler(), "/api/v1/walkforward", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := fb.gotReq.Config
	if got.CostSchedule != "nse-fno-2026-03" {
		t.Fatalf("cost_schedule = %q", got.CostSchedule)
	}
	if got.CostOverrides == nil || got.CostOverrides.BrokeragePerOrder == nil || *got.CostOverrides.BrokeragePerOrder != 0 {
		t.Fatalf("cost_overrides not forwarded: %+v", got.CostOverrides)
	}
	if got.MaxParticipationPct == nil || *got.MaxParticipationPct != 2.5 {
		t.Fatalf("max_participation_pct not forwarded: %+v", got.MaxParticipationPct)
	}
	if got.Contract != nil {
		t.Fatalf("contract must not be forwarded: %+v", got.Contract)
	}
}

func TestWalkForwardForwardsMCXMarketConfig(t *testing.T) {
	fb := &fakeWalkForwardEngine{report: wfReport()}
	s, _ := serverWithBacktester(t, fb)
	body := validWalkForwardBody()
	cfg := body["config"].(map[string]any)
	cfg["exchange"] = " mcx "
	cfg["commodity_class"] = "AGRI"
	cfg["cost_schedule"] = "MCX-COM-AGRI-2026-04"

	rec := postJSON(t, s.Handler(), "/api/v1/walkforward", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := fb.gotReq.Config
	if got.Exchange != "MCX" || got.CommodityClass != "agri" || got.CostSchedule != "mcx-com-agri-2026-04" {
		t.Fatalf("mcx config not normalised/forwarded: exchange=%q class=%q schedule=%q", got.Exchange, got.CommodityClass, got.CostSchedule)
	}
}
