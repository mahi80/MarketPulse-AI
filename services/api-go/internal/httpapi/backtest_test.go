package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

type fakeBacktester struct {
	gotReq engine.BacktestRequest
	report *engine.Report
	err    error
	calls  int
}

func (f *fakeBacktester) Backtest(ctx context.Context, req engine.BacktestRequest) (*engine.Report, error) {
	f.calls++
	f.gotReq = req
	if f.err != nil {
		return nil, f.err
	}
	return f.report, nil
}

func serverWithBacktester(bt Backtester) (*Server, *bytes.Buffer) {
	cfg := config.Config{Env: "test", Version: "test"}
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	auditBuf := &bytes.Buffer{}
	return New(cfg, log, audit.New(auditBuf), bt), auditBuf
}

// validBacktestBody is a minimal 4-bar request with an ema_cross(1,2) strategy
// (fast=1 allowed by validation; slow=2 <= 4 bars).
func validBacktestBody() map[string]any {
	var one = 1.0
	return map[string]any{
		"bars": []map[string]any{
			{"ts": 100, "open": 100.0, "high": 101.0, "low": 99.0, "close": 100.5, "volume": 10.0},
			{"ts": 200, "open": 100.5, "high": 102.0, "low": 100.0, "close": 101.5, "volume": 12.0},
			{"ts": 300, "open": 101.5, "high": 103.0, "low": 101.0, "close": 102.0, "volume": 11.0},
			{"ts": 400, "open": 102.5, "high": 104.0, "low": 102.0, "close": 103.5, "volume": 15.0},
		},
		"strategy": map[string]any{"type": "ema_cross", "fast": 1, "slow": 2, "qty": 75.0},
		"config":   map[string]any{"initial_equity": 200000.0, "slippage_bps": one, "segment": "futures"},
	}
}

func postJSON(t *testing.T, h http.Handler, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(body); err != nil {
		t.Fatalf("encode body: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestBacktestNotConfiguredReturns503(t *testing.T) {
	s, _ := serverWithBacktester(nil)
	rec := postJSON(t, s.Handler(), "/api/v1/backtests", validBacktestBody())
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestBacktestHappyPath(t *testing.T) {
	fb := &fakeBacktester{report: &engine.Report{
		FinalEquity: 201234.5,
		Trades:      []engine.Trade{{EntryTs: 200, ExitTs: 400, Qty: 75, NetPnl: 1234.5}},
		EquityCurve: [][2]float64{{100, 200000}, {200, 200100}},
	}}
	s, auditBuf := serverWithBacktester(fb)
	rec := postJSON(t, s.Handler(), "/api/v1/backtests", validBacktestBody())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var rep engine.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if rep.FinalEquity != 201234.5 || len(rep.Trades) != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if fb.calls != 1 || len(fb.gotReq.Bars) != 4 || fb.gotReq.Strategy.Type != "ema_cross" {
		t.Fatalf("engine not called correctly: calls=%d req=%+v", fb.calls, fb.gotReq)
	}
	if fb.gotReq.Config.InitialEquity == nil || *fb.gotReq.Config.InitialEquity != 200000.0 {
		t.Fatalf("config not forwarded: %+v", fb.gotReq.Config)
	}
	if !strings.Contains(auditBuf.String(), `"action":"backtest_run"`) {
		t.Fatalf("audit event missing: %s", auditBuf.String())
	}
}

func TestBacktestValidationErrors(t *testing.T) {
	fb := &fakeBacktester{report: &engine.Report{}}
	s, _ := serverWithBacktester(fb)

	cases := map[string]func(m map[string]any){
		"one bar":        func(m map[string]any) { m["bars"] = m["bars"].([]map[string]any)[:1] },
		"negative price": func(m map[string]any) { m["bars"].([]map[string]any)[0]["close"] = -1.0 },
		"bad high/low":   func(m map[string]any) { m["bars"].([]map[string]any)[1]["high"] = 1.0 },
		"negative vol":   func(m map[string]any) { m["bars"].([]map[string]any)[0]["volume"] = -5.0 },
		"ts not rising":  func(m map[string]any) { m["bars"].([]map[string]any)[2]["ts"] = 200 },
		"slow<=fast":     func(m map[string]any) { m["strategy"].(map[string]any)["slow"] = 1 },
		"slow>bars":      func(m map[string]any) { m["strategy"].(map[string]any)["slow"] = 50 },
		"zero qty":       func(m map[string]any) { m["strategy"].(map[string]any)["qty"] = 0.0 },
		"bad strategy":   func(m map[string]any) { m["strategy"].(map[string]any)["type"] = "macd" },
		"bad segment":    func(m map[string]any) { m["config"].(map[string]any)["segment"] = "equity" },
		"bad slippage":   func(m map[string]any) { m["config"].(map[string]any)["slippage_bps"] = 5000.0 },
		"bad equity":     func(m map[string]any) { m["config"].(map[string]any)["initial_equity"] = -10.0 },
		"unknown field":  func(m map[string]any) { m["stategy"] = m["strategy"] },
	}
	for name, mutate := range cases {
		body := validBacktestBody()
		mutate(body)
		rec := postJSON(t, s.Handler(), "/api/v1/backtests", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400 (body=%s)", name, rec.Code, rec.Body.String())
		}
	}
	if fb.calls != 0 {
		t.Fatalf("engine must not be called on validation failures, got %d calls", fb.calls)
	}
}

func TestBacktestMalformedJSON(t *testing.T) {
	s, _ := serverWithBacktester(&fakeBacktester{})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/backtests", strings.NewReader("{not json"))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestBacktestEngineErrorMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"rejected", fmt.Errorf("%w: bad strategy", engine.ErrRejected), http.StatusUnprocessableEntity},
		{"timeout", fmt.Errorf("engine: %w", context.DeadlineExceeded), http.StatusGatewayTimeout},
		{"transport", errors.New("exec: not found"), http.StatusBadGateway},
	}
	for _, tc := range cases {
		s, _ := serverWithBacktester(&fakeBacktester{err: tc.err})
		rec := postJSON(t, s.Handler(), "/api/v1/backtests", validBacktestBody())
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d (body=%s)", tc.name, rec.Code, tc.want, rec.Body.String())
		}
	}
}

func TestBacktestMethodNotAllowed(t *testing.T) {
	s, _ := serverWithBacktester(&fakeBacktester{})
	rec := do(t, s.Handler(), http.MethodGet, "/api/v1/backtests")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

func TestMetaReportsBacktestEnabled(t *testing.T) {
	s, _ := serverWithBacktester(&fakeBacktester{})
	rec := do(t, s.Handler(), http.MethodGet, "/api/v1/meta")
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["backtest_enabled"] != true {
		t.Fatalf("backtest_enabled = %v", body["backtest_enabled"])
	}
}
