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
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/playbook"
)

type fakeRegimeEngine struct {
	fakeBacktester
	report *engine.RegimeReport
	err    error
	gotReq engine.RegimeRequest
	calls  int
}

func (f *fakeRegimeEngine) Regime(ctx context.Context, req engine.RegimeRequest) (*engine.RegimeReport, error) {
	f.calls++
	f.gotReq = req
	if f.err != nil {
		return nil, f.err
	}
	return f.report, nil
}

func regimeReport(trend, vol, part, event string) *engine.RegimeReport {
	return &engine.RegimeReport{
		Version: "regime-v1",
		AsOfTs:  400,
		Bars:    4,
		Snapshot: engine.RegimeSnapshot{
			Version:  "regime-v1",
			AsOfTs:   400,
			BarIndex: 3,
			Dimensions: []engine.RegimeDimension{
				{Name: "trend", State: trend, Confidence: 0.84, Evidence: []string{"gap=+0.30%"}},
				{Name: "volatility", State: vol, Confidence: 0.90, Evidence: []string{"percentile=0.50"}},
				{Name: "participation", State: part, Confidence: 0.80, Evidence: []string{"ratio=1.70x"}},
				{Name: "event", State: event, Confidence: 0.70, Evidence: []string{"next NSE weekly expiry"}},
			},
		},
		Timeline: []engine.RegimeTimelinePoint{
			{Ts: 100, Trend: "uncertain", Volatility: "uncertain", Participation: "uncertain", Event: "normal"},
			{Ts: 400, Trend: trend, Volatility: vol, Participation: part, Event: event},
		},
	}
}

func regimeBars() []map[string]any {
	return []map[string]any{
		{"ts": 100, "open": 100.0, "high": 101.0, "low": 99.0, "close": 100.5, "volume": 10.0},
		{"ts": 200, "open": 100.5, "high": 102.0, "low": 100.0, "close": 101.5, "volume": 12.0},
		{"ts": 300, "open": 101.5, "high": 103.0, "low": 101.0, "close": 102.0, "volume": 11.0},
		{"ts": 400, "open": 102.5, "high": 104.0, "low": 102.0, "close": 103.5, "volume": 15.0},
	}
}

type regimeResponse struct {
	Symbol   string               `json:"symbol"`
	Report   *engine.RegimeReport `json:"report"`
	Playbook *playbook.Selection  `json:"playbook"`
}

func TestRegimeNotConfiguredReturns503(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	rec := postJSON(t, s.Handler(), "/api/v1/regime", map[string]any{"bars": regimeBars()})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	// A backtest-only engine does not enable the regime endpoint either.
	s2, _ := serverWithBacktester(t, &fakeBacktester{})
	rec = postJSON(t, s2.Handler(), "/api/v1/regime", map[string]any{"bars": regimeBars()})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("backtest-only engine: status = %d, want 503", rec.Code)
	}
}

func TestRegimeHappyPathSelectsPlaybook(t *testing.T) {
	fb := &fakeRegimeEngine{report: regimeReport("trend-up", "normal", "heavy", "normal")}
	s, auditBuf := serverWithBacktester(t, fb)
	rec := postJSON(t, s.Handler(), "/api/v1/regime", map[string]any{
		"bars": regimeBars(),
		"config": map[string]any{
			"min_dwell_bars":       5,
			"confidence_threshold": 0.6,
			"exchange":             "bse",
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp regimeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Report == nil || resp.Report.Version != "regime-v1" || len(resp.Report.Snapshot.Dimensions) != 4 {
		t.Fatalf("unexpected report: %+v", resp.Report)
	}
	if resp.Playbook == nil || resp.Playbook.Playbook.ID != "momentum-breakout" {
		t.Fatalf("unexpected playbook: %+v", resp.Playbook)
	}
	if resp.Playbook.Fallback || resp.Playbook.Mode != playbook.ModePaperProposal {
		t.Fatalf("unexpected playbook selection: %+v", resp.Playbook)
	}
	if fb.calls != 1 || len(fb.gotReq.Bars) != 4 || fb.gotReq.Regime == nil {
		t.Fatalf("engine not called correctly: calls=%d req=%+v", fb.calls, fb.gotReq)
	}
	if fb.gotReq.Regime.Exchange != "bse" || fb.gotReq.Regime.MinDwellBars == nil || *fb.gotReq.Regime.MinDwellBars != 5 {
		t.Fatalf("config not forwarded: %+v", fb.gotReq.Regime)
	}
	if !strings.Contains(auditBuf.String(), `"action":"regime_evaluated"`) || !strings.Contains(auditBuf.String(), "momentum-breakout") {
		t.Fatalf("audit event missing: %s", auditBuf.String())
	}
}

func TestRegimeUncertainForcesDefensivePlaybook(t *testing.T) {
	fb := &fakeRegimeEngine{report: regimeReport("uncertain", "normal", "heavy", "normal")}
	s, _ := serverWithBacktester(t, fb)
	rec := postJSON(t, s.Handler(), "/api/v1/regime", map[string]any{"bars": regimeBars()})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp regimeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Playbook.Playbook.ID != "defensive-default" || !resp.Playbook.Fallback || resp.Playbook.Mode != playbook.ModeAlertOnly {
		t.Fatalf("expected defensive fallback, got %+v", resp.Playbook)
	}
}

func TestRegimeSymbolFlowLoadsStoredBars(t *testing.T) {
	fb := &fakeRegimeEngine{report: regimeReport("range", "low", "thin", "normal")}
	s, _ := serverWithBacktester(t, fb)
	csv := "time,open,high,low,close,volume\n2026-12-28 09:15,100,101,99,100.5,1000\n2026-12-28 09:20,100.5,102,100,101.5,1200\n"
	imp := httptest.NewRequest(http.MethodPost, "/api/v1/bars/import?symbol=REGIME-FUT", strings.NewReader(csv))
	impRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(impRec, imp)
	if impRec.Code != http.StatusOK {
		t.Fatalf("import status = %d body = %s", impRec.Code, impRec.Body.String())
	}

	rec := postJSON(t, s.Handler(), "/api/v1/regime", map[string]any{"symbol": "REGIME-FUT"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp regimeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Symbol != "REGIME-FUT" || resp.Playbook.Playbook.ID != "mean-reversion" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if len(fb.gotReq.Bars) != 2 || fb.gotReq.Symbol != "REGIME-FUT" {
		t.Fatalf("stored bars not forwarded: %+v", fb.gotReq)
	}

	// Unknown symbol → 400.
	rec = postJSON(t, s.Handler(), "/api/v1/regime", map[string]any{"symbol": "NOPE"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown symbol status = %d, want 400", rec.Code)
	}
}

func TestRegimeValidationErrors(t *testing.T) {
	badBars := regimeBars()
	badBars[1]["high"] = 1.0 // below low
	badTs := regimeBars()
	badTs[2]["ts"] = 200 // duplicate ts

	cases := []struct {
		name string
		body any
		want string
	}{
		{"both symbol and bars", map[string]any{"symbol": "X", "bars": regimeBars()}, "not both"},
		{"neither", map[string]any{}, "provide symbol or bars"},
		{"empty bars", map[string]any{"bars": []any{}}, "provide symbol or bars"},
		{"bad high/low", map[string]any{"bars": badBars}, "high/low"},
		{"non-increasing ts", map[string]any{"bars": badTs}, "strictly increasing"},
		{"negative volume", map[string]any{"bars": []map[string]any{{"ts": 1, "open": 100.0, "high": 101.0, "low": 99.0, "close": 100.0, "volume": -1.0}}}, "volume"},
		{"bad exchange", map[string]any{"bars": regimeBars(), "config": map[string]any{"exchange": "nyse"}}, "exchange"},
		{"bad dwell", map[string]any{"bars": regimeBars(), "config": map[string]any{"min_dwell_bars": 0}}, "min_dwell_bars"},
		{"bad threshold", map[string]any{"bars": regimeBars(), "config": map[string]any{"confidence_threshold": 1.5}}, "confidence_threshold"},
		{"unknown field", map[string]any{"bars": regimeBars(), "bogus": true}, "invalid request body"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fb := &fakeRegimeEngine{report: regimeReport("trend-up", "normal", "normal", "normal")}
			s, _ := serverWithBacktester(t, fb)
			rec := postJSON(t, s.Handler(), "/api/v1/regime", tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("body %q does not contain %q", rec.Body.String(), tc.want)
			}
			if fb.calls != 0 {
				t.Fatalf("engine must not be called on validation errors")
			}
		})
	}

	// Malformed JSON.
	fb := &fakeRegimeEngine{report: regimeReport("trend-up", "normal", "normal", "normal")}
	s, _ := serverWithBacktester(t, fb)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/regime", strings.NewReader("{not json"))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed JSON status = %d, want 400", rec.Code)
	}
}

func TestRegimeEngineErrorMapping(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{fmt.Errorf("%w: bad", engine.ErrRejected), http.StatusUnprocessableEntity},
		{fmt.Errorf("engine: %w", context.DeadlineExceeded), http.StatusGatewayTimeout},
		{errors.New("boom"), http.StatusBadGateway},
	}
	for _, tc := range cases {
		fb := &fakeRegimeEngine{err: tc.err}
		s, _ := serverWithBacktester(t, fb)
		rec := postJSON(t, s.Handler(), "/api/v1/regime", map[string]any{"bars": regimeBars()})
		if rec.Code != tc.want {
			t.Fatalf("err %v: status = %d, want %d", tc.err, rec.Code, tc.want)
		}
	}
}

func TestPlaybooksEndpointAndMeta(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	rec := do(t, s.Handler(), http.MethodGet, "/api/v1/playbooks")
	if rec.Code != http.StatusOK {
		t.Fatalf("playbooks status = %d", rec.Code)
	}
	var body struct {
		RegistryVersion string              `json:"registry_version"`
		Playbooks       []playbook.Playbook `json:"playbooks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.RegistryVersion != playbook.RegistryVersion || len(body.Playbooks) != 6 {
		t.Fatalf("unexpected registry: %s (%d playbooks)", body.RegistryVersion, len(body.Playbooks))
	}

	metaRec := do(t, s.Handler(), http.MethodGet, "/api/v1/meta")
	var meta map[string]any
	if err := json.Unmarshal(metaRec.Body.Bytes(), &meta); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	if meta["regime_enabled"] != false {
		t.Fatalf("regime_enabled should be false with nil engine, got %v", meta["regime_enabled"])
	}

	s2, _ := serverWithBacktester(t, &fakeRegimeEngine{report: regimeReport("range", "low", "thin", "normal")})
	metaRec = do(t, s2.Handler(), http.MethodGet, "/api/v1/meta")
	if err := json.Unmarshal(metaRec.Body.Bytes(), &meta); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	if meta["regime_enabled"] != true {
		t.Fatalf("regime_enabled should be true, got %v", meta["regime_enabled"])
	}
}
