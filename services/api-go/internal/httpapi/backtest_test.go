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
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/marketcal"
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

func serverWithBacktester(t *testing.T, bt Backtester) (*Server, *bytes.Buffer) {
	t.Helper()
	cfg := config.Config{Env: "test", Version: "test", DataDir: t.TempDir()}
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	auditBuf := &bytes.Buffer{}
	s, err := New(cfg, log, audit.New(auditBuf), bt)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, auditBuf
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

type backtestResponse struct {
	RunID             string         `json:"run_id"`
	Report            *engine.Report `json:"report"`
	InputsFingerprint string         `json:"inputs_fingerprint"`
}

func TestBacktestNotConfiguredReturns503(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	rec := postJSON(t, s.Handler(), "/api/v1/backtests", validBacktestBody())
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestBacktestHappyPathPersistsRun(t *testing.T) {
	fb := &fakeBacktester{report: &engine.Report{
		FinalEquity: 201234.5,
		Trades:      []engine.Trade{{EntryTs: 200, ExitTs: 400, Qty: 75, NetPnl: 1234.5}},
		EquityCurve: [][2]float64{{100, 200000}, {200, 200100}},
	}}
	s, auditBuf := serverWithBacktester(t, fb)
	rec := postJSON(t, s.Handler(), "/api/v1/backtests", validBacktestBody())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp backtestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Report == nil || resp.Report.FinalEquity != 201234.5 || len(resp.Report.Trades) != 1 {
		t.Fatalf("unexpected report: %+v", resp.Report)
	}
	if resp.RunID == "" {
		t.Fatalf("expected run_id in response: %s", rec.Body.String())
	}
	if !strings.HasPrefix(resp.InputsFingerprint, "sha256:") || len(resp.InputsFingerprint) != len("sha256:")+64 {
		t.Fatalf("expected sha256 inputs_fingerprint, got %q", resp.InputsFingerprint)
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

	// The run is retrievable and listed.
	getRec := do(t, s.Handler(), http.MethodGet, "/api/v1/backtests/"+resp.RunID)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET run: status = %d, body = %s", getRec.Code, getRec.Body.String())
	}
	var run struct {
		ID               string            `json:"id"`
		Bars             int               `json:"bars"`
		Report           *engine.Report    `json:"report"`
		Config           engine.ConfigSpec `json:"config"`
		InputFingerprint string            `json:"inputs_fingerprint"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &run); err != nil {
		t.Fatalf("decode run: %v", err)
	}
	if run.ID != resp.RunID || run.Bars != 4 || run.Report == nil || run.Report.FinalEquity != 201234.5 {
		t.Fatalf("unexpected stored run: %+v", run)
	}
	if run.InputFingerprint != resp.InputsFingerprint {
		t.Fatalf("stored fingerprint %q != response %q", run.InputFingerprint, resp.InputsFingerprint)
	}

	listRec := do(t, s.Handler(), http.MethodGet, "/api/v1/backtests")
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET list: status = %d", listRec.Code)
	}
	var list struct {
		Runs []struct {
			ID          string  `json:"id"`
			Strategy    string  `json:"strategy"`
			Trades      int     `json:"trades"`
			FinalEquity float64 `json:"final_equity"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Runs) != 1 || list.Runs[0].ID != resp.RunID || list.Runs[0].Strategy != "ema_cross" || list.Runs[0].Trades != 1 {
		t.Fatalf("unexpected list: %+v", list.Runs)
	}
}

func TestBacktestBySymbolLoadsStoredBars(t *testing.T) {
	fb := &fakeBacktester{report: &engine.Report{FinalEquity: 100000}}
	s, _ := serverWithBacktester(t, fb)
	h := s.Handler()

	csv := "ts,open,high,low,close,volume\n100,10,11,9,10.5,100\n200,10.5,11.5,10,11,100\n300,11,12,10.5,11.5,100\n"
	impReq := httptest.NewRequest(http.MethodPost, "/api/v1/bars/import?symbol=NIFTY-FUT", strings.NewReader(csv))
	impRec := httptest.NewRecorder()
	h.ServeHTTP(impRec, impReq)
	if impRec.Code != http.StatusOK {
		t.Fatalf("import status = %d, body = %s", impRec.Code, impRec.Body.String())
	}

	rec := postJSON(t, h, "/api/v1/backtests", map[string]any{
		"symbol":   "NIFTY-FUT",
		"strategy": map[string]any{"type": "ema_cross", "fast": 1, "slow": 2, "qty": 75.0},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if fb.calls != 1 || len(fb.gotReq.Bars) != 3 || fb.gotReq.Bars[2].Close != 11.5 {
		t.Fatalf("stored bars not passed to engine: calls=%d bars=%+v", fb.calls, fb.gotReq.Bars)
	}

	// Unknown symbol → 400 before engine is called.
	fbBefore := fb.calls
	rec = postJSON(t, h, "/api/v1/backtests", map[string]any{
		"symbol":   "DOES-NOT-EXIST",
		"strategy": map[string]any{"type": "buy_and_hold", "qty": 10.0},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown symbol status = %d, want 400", rec.Code)
	}
	// Both symbol and bars → 400.
	body := validBacktestBody()
	body["symbol"] = "NIFTY-FUT"
	rec = postJSON(t, h, "/api/v1/backtests", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("both symbol+bars status = %d, want 400", rec.Code)
	}
	if fb.calls != fbBefore {
		t.Fatalf("engine must not be called for invalid symbol requests")
	}
}

func TestBacktestValidationErrors(t *testing.T) {
	fb := &fakeBacktester{report: &engine.Report{}}
	s, _ := serverWithBacktester(t, fb)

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
	s, _ := serverWithBacktester(t, &fakeBacktester{})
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
		s, _ := serverWithBacktester(t, &fakeBacktester{err: tc.err})
		rec := postJSON(t, s.Handler(), "/api/v1/backtests", validBacktestBody())
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d (body=%s)", tc.name, rec.Code, tc.want, rec.Body.String())
		}
	}
}

func TestBacktestGetMissingAndInvalidIDs(t *testing.T) {
	s, _ := serverWithBacktester(t, &fakeBacktester{})
	if rec := do(t, s.Handler(), http.MethodGet, "/api/v1/backtests/nope"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing run: status = %d, want 404", rec.Code)
	}
	if rec := do(t, s.Handler(), http.MethodGet, "/api/v1/backtests/bad%20id!"); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid run id: status = %d, want 400", rec.Code)
	}
}

func TestBacktestMethodNotAllowed(t *testing.T) {
	s, _ := serverWithBacktester(t, &fakeBacktester{})
	rec := do(t, s.Handler(), http.MethodDelete, "/api/v1/backtests")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

func TestMetaReportsBacktestEnabled(t *testing.T) {
	s, _ := serverWithBacktester(t, &fakeBacktester{})
	rec := do(t, s.Handler(), http.MethodGet, "/api/v1/meta")
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["backtest_enabled"] != true {
		t.Fatalf("backtest_enabled = %v", body["backtest_enabled"])
	}
}

// contractBacktestBody is a minimal buy_and_hold contract run: sizing comes
// from lots × lot_size (strategy.qty omitted).
func contractBacktestBody() map[string]any {
	return map[string]any{
		"bars": []map[string]any{
			{"ts": 100, "open": 100.0, "high": 101.0, "low": 99.0, "close": 100.5, "volume": 10.0},
			{"ts": 200, "open": 100.5, "high": 102.0, "low": 100.0, "close": 101.5, "volume": 12.0},
		},
		"strategy": map[string]any{"type": "buy_and_hold"},
		"config": map[string]any{
			"segment": "futures",
			"contract": map[string]any{
				"expiry":   "2026-04-28",
				"lots":     2,
				"lot_size": 50.0,
			},
		},
	}
}

func TestBacktestV2ConfigNormalizationAndForwarding(t *testing.T) {
	fb := &fakeBacktester{report: &engine.Report{Version: "backtest-v2", FinalEquity: 200000}}
	s, _ := serverWithBacktester(t, fb)
	body := contractBacktestBody()
	cfg := body["config"].(map[string]any)
	cfg["initial_equity"] = 200000.0
	cfg["cost_schedule"] = " NSE-FNO-2026-04 "
	cfg["cost_overrides"] = map[string]any{"brokerage_per_order": 0.0}
	cfg["max_participation_pct"] = 5.0
	cfg["contract"].(map[string]any)["lot_changes"] = []map[string]any{
		{"from": "2026-04-01", "lot_size": 75.0},
	}

	rec := postJSON(t, s.Handler(), "/api/v1/backtests", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if fb.calls != 1 {
		t.Fatalf("engine calls = %d, want 1", fb.calls)
	}
	got := fb.gotReq
	if got.Strategy.Qty != 0 {
		t.Fatalf("strategy.qty must be omitted with contract, got %v", got.Strategy.Qty)
	}
	if got.Config.CostSchedule != "nse-fno-2026-04" {
		t.Fatalf("cost_schedule = %q", got.Config.CostSchedule)
	}
	if got.Config.Exchange != "" || got.Config.CommodityClass != "" {
		t.Fatalf("default market fields must stay empty: exchange=%q class=%q", got.Config.Exchange, got.Config.CommodityClass)
	}
	if got.Config.CostOverrides == nil || got.Config.CostOverrides.BrokeragePerOrder == nil || *got.Config.CostOverrides.BrokeragePerOrder != 0 {
		t.Fatalf("cost_overrides not forwarded: %+v", got.Config.CostOverrides)
	}
	if got.Config.MaxParticipationPct == nil || *got.Config.MaxParticipationPct != 5.0 {
		t.Fatalf("max_participation_pct not forwarded: %+v", got.Config.MaxParticipationPct)
	}
	c := got.Config.Contract
	if c == nil {
		t.Fatalf("contract not forwarded")
	}
	wantExpiry := time.Date(2026, 4, 28, 15, 30, 0, 0, marketcal.IST).Unix()
	if c.Expiry != "" || c.ExpiryTs != wantExpiry {
		t.Fatalf("expiry not normalised: expiry=%q expiry_ts=%d (want %d)", c.Expiry, c.ExpiryTs, wantExpiry)
	}
	if c.Lots != 2 || c.LotSize != 50.0 {
		t.Fatalf("contract sizing not forwarded: %+v", c)
	}
	if len(c.LotChanges) != 1 {
		t.Fatalf("lot_changes not forwarded: %+v", c.LotChanges)
	}
	wantFrom := time.Date(2026, 4, 1, 0, 0, 0, 0, marketcal.IST).Unix()
	lc := c.LotChanges[0]
	if lc.From != "" || lc.FromTs != wantFrom || lc.LotSize != 75.0 {
		t.Fatalf("lot change not normalised: %+v (want from_ts %d)", lc, wantFrom)
	}

	// The persisted run stores the normalised config (dates resolved).
	var resp backtestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	getRec := do(t, s.Handler(), http.MethodGet, "/api/v1/backtests/"+resp.RunID)
	var run struct {
		Config engine.ConfigSpec `json:"config"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &run); err != nil {
		t.Fatalf("decode run: %v", err)
	}
	if run.Config.Contract == nil || run.Config.Contract.Expiry != "" || run.Config.Contract.ExpiryTs != wantExpiry {
		t.Fatalf("stored contract not normalised: %+v", run.Config.Contract)
	}
}

func TestBacktestV2ValidationErrors(t *testing.T) {
	fb := &fakeBacktester{report: &engine.Report{Version: "backtest-v2"}}
	s, _ := serverWithBacktester(t, fb)

	contractCfg := func(m map[string]any) (map[string]any, map[string]any) {
		cfg := m["config"].(map[string]any)
		return cfg, cfg["contract"].(map[string]any)
	}
	cases := map[string]func(m map[string]any){
		"bad cost_schedule": func(m map[string]any) {
			cfg, _ := contractCfg(m)
			cfg["cost_schedule"] = "nse-fno-1999"
		},
		"negative override": func(m map[string]any) {
			cfg, _ := contractCfg(m)
			cfg["cost_overrides"] = map[string]any{"brokerage_per_order": -1.0}
		},
		"override rate > 1": func(m map[string]any) {
			cfg, _ := contractCfg(m)
			cfg["cost_overrides"] = map[string]any{"gst": 1.5}
		},
		"participation zero": func(m map[string]any) {
			cfg, _ := contractCfg(m)
			cfg["max_participation_pct"] = 0.0
		},
		"participation > 100": func(m map[string]any) {
			cfg, _ := contractCfg(m)
			cfg["max_participation_pct"] = 101.0
		},
		"contract expiry both": func(m map[string]any) {
			_, c := contractCfg(m)
			c["expiry_ts"] = 1_800_000_000.0
		},
		"contract expiry neither": func(m map[string]any) {
			_, c := contractCfg(m)
			delete(c, "expiry")
		},
		"bad expiry date": func(m map[string]any) {
			_, c := contractCfg(m)
			c["expiry"] = "2026-13-40"
		},
		"zero lots": func(m map[string]any) {
			_, c := contractCfg(m)
			c["lots"] = 0
		},
		"too many lots": func(m map[string]any) {
			_, c := contractCfg(m)
			c["lots"] = 100001
		},
		"zero lot size": func(m map[string]any) {
			_, c := contractCfg(m)
			c["lot_size"] = 0.0
		},
		"lot change both": func(m map[string]any) {
			_, c := contractCfg(m)
			c["lot_changes"] = []map[string]any{{"from": "2026-04-01", "from_ts": 1_774_981_800.0, "lot_size": 75.0}}
		},
		"lot change unsorted": func(m map[string]any) {
			_, c := contractCfg(m)
			c["lot_changes"] = []map[string]any{
				{"from": "2026-04-10", "lot_size": 75.0},
				{"from": "2026-04-05", "lot_size": 60.0},
			}
		},
		"lot change after expiry": func(m map[string]any) {
			_, c := contractCfg(m)
			c["lot_changes"] = []map[string]any{{"from": "2026-05-01", "lot_size": 75.0}}
		},
		"lot change negative ts": func(m map[string]any) {
			_, c := contractCfg(m)
			c["lot_changes"] = []map[string]any{{"from_ts": -5.0, "lot_size": 75.0}}
		},
		"lot change zero size": func(m map[string]any) {
			_, c := contractCfg(m)
			c["lot_changes"] = []map[string]any{{"from": "2026-04-01", "lot_size": 0.0}}
		},
		"strategy qty with contract": func(m map[string]any) {
			m["strategy"].(map[string]any)["qty"] = 5.0
		},
		"config qty with contract": func(m map[string]any) {
			cfg, _ := contractCfg(m)
			cfg["qty"] = 5.0
		},
		"bars extend beyond expiry": func(m map[string]any) {
			_, c := contractCfg(m)
			delete(c, "expiry")
			c["expiry_ts"] = 150.0 // last bar ts is 200
		},
		"unknown exchange": func(m map[string]any) {
			cfg, _ := contractCfg(m)
			cfg["exchange"] = "NYSE"
		},
		"commodity_class on nse": func(m map[string]any) {
			cfg, _ := contractCfg(m)
			cfg["exchange"] = "NSE"
			cfg["commodity_class"] = "agri"
		},
		"commodity_class on bse": func(m map[string]any) {
			cfg, _ := contractCfg(m)
			cfg["exchange"] = "BSE"
			cfg["commodity_class"] = "non_agri"
		},
		"unknown commodity class": func(m map[string]any) {
			cfg, _ := contractCfg(m)
			cfg["exchange"] = "MCX"
			cfg["commodity_class"] = "energy"
		},
		"nse schedule on mcx": func(m map[string]any) {
			cfg, _ := contractCfg(m)
			cfg["exchange"] = "MCX"
			cfg["cost_schedule"] = "nse-fno-2026-04"
		},
		"mcx schedule on nse": func(m map[string]any) {
			cfg, _ := contractCfg(m)
			cfg["cost_schedule"] = "mcx-com-2026-04"
		},
		"mcx schedule on bse": func(m map[string]any) {
			cfg, _ := contractCfg(m)
			cfg["exchange"] = "BSE"
			cfg["cost_schedule"] = "mcx-com-agri-2026-04"
		},
		"agri schedule on non-agri": func(m map[string]any) {
			cfg, _ := contractCfg(m)
			cfg["exchange"] = "MCX"
			cfg["cost_schedule"] = "mcx-com-agri-2026-04"
		},
		"non-agri schedule on agri": func(m map[string]any) {
			cfg, _ := contractCfg(m)
			cfg["exchange"] = "MCX"
			cfg["commodity_class"] = "agri"
			cfg["cost_schedule"] = "mcx-com-2026-04"
		},
	}
	for name, mutate := range cases {
		body := contractBacktestBody()
		mutate(body)
		rec := postJSON(t, s.Handler(), "/api/v1/backtests", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400 (body=%s)", name, rec.Code, rec.Body.String())
		}
	}

	// Without a contract, strategy.qty is required.
	body := validBacktestBody()
	body["strategy"] = map[string]any{"type": "buy_and_hold"}
	if rec := postJSON(t, s.Handler(), "/api/v1/backtests", body); rec.Code != http.StatusBadRequest {
		t.Errorf("missing qty without contract: status = %d, want 400 (body=%s)", rec.Code, rec.Body.String())
	}
	if fb.calls != 0 {
		t.Fatalf("engine must not be called on validation failures, got %d calls", fb.calls)
	}
}

func TestBacktestMCXMarketConfigNormalizationAndForwarding(t *testing.T) {
	fb := &fakeBacktester{report: &engine.Report{Version: "backtest-v2", FinalEquity: 200000}}
	s, _ := serverWithBacktester(t, fb)

	// MCX non-agri is the default commodity class; expiry settles at 23:30 IST.
	body := contractBacktestBody()
	cfg := body["config"].(map[string]any)
	cfg["exchange"] = " mcx "
	cfg["cost_schedule"] = " MCX-COM-2026-04 "
	rec := postJSON(t, s.Handler(), "/api/v1/backtests", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("mcx non-agri: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := fb.gotReq.Config
	if got.Exchange != "MCX" || got.CommodityClass != "non_agri" || got.CostSchedule != "mcx-com-2026-04" {
		t.Fatalf("mcx non-agri config: exchange=%q class=%q schedule=%q", got.Exchange, got.CommodityClass, got.CostSchedule)
	}
	if got.Contract == nil || got.Contract.Expiry != "" {
		t.Fatalf("contract expiry not normalised: %+v", got.Contract)
	}
	wantNonAgri := time.Date(2026, 4, 28, 23, 30, 0, 0, marketcal.IST).Unix()
	if got.Contract.ExpiryTs != wantNonAgri {
		t.Fatalf("mcx non-agri expiry_ts = %d, want %d", got.Contract.ExpiryTs, wantNonAgri)
	}

	// MCX agri closes at 17:00 IST; "auto" schedule is accepted.
	body = contractBacktestBody()
	cfg = body["config"].(map[string]any)
	cfg["exchange"] = "MCX"
	cfg["commodity_class"] = " AGRI "
	cfg["cost_schedule"] = "auto"
	rec = postJSON(t, s.Handler(), "/api/v1/backtests", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("mcx agri: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got = fb.gotReq.Config
	if got.Exchange != "MCX" || got.CommodityClass != "agri" || got.CostSchedule != "auto" {
		t.Fatalf("mcx agri config: exchange=%q class=%q schedule=%q", got.Exchange, got.CommodityClass, got.CostSchedule)
	}
	wantAgri := time.Date(2026, 4, 28, 17, 0, 0, 0, marketcal.IST).Unix()
	if got.Contract == nil || got.Contract.ExpiryTs != wantAgri {
		t.Fatalf("mcx agri contract: %+v (want expiry_ts %d)", got.Contract, wantAgri)
	}

	// BSE debt/equity runs resolve to the equity+F&O market; fields normalised.
	body = contractBacktestBody()
	cfg = body["config"].(map[string]any)
	cfg["exchange"] = "bse"
	cfg["cost_schedule"] = "nse-fno-2026-04"
	rec = postJSON(t, s.Handler(), "/api/v1/backtests", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("bse: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got = fb.gotReq.Config
	if got.Exchange != "BSE" || got.CommodityClass != "" || got.CostSchedule != "nse-fno-2026-04" {
		t.Fatalf("bse config: exchange=%q class=%q schedule=%q", got.Exchange, got.CommodityClass, got.CostSchedule)
	}
	wantEquity := time.Date(2026, 4, 28, 15, 30, 0, 0, marketcal.IST).Unix()
	if got.Contract == nil || got.Contract.ExpiryTs != wantEquity {
		t.Fatalf("bse contract: %+v (want expiry_ts %d)", got.Contract, wantEquity)
	}
}

func TestBacktestMCXNonAgriExpiryAcceptsLateBars(t *testing.T) {
	// A bar at 22:00 IST on expiry day is inside the MCX non-agri session
	// (close 23:30) but after the NSE 15:30 close.
	fb := &fakeBacktester{report: &engine.Report{Version: "backtest-v2"}}
	s, _ := serverWithBacktester(t, fb)
	expiry := time.Date(2026, 4, 28, 0, 0, 0, 0, marketcal.IST)
	barTs := func(h, m int) int64 {
		return time.Date(expiry.Year(), expiry.Month(), expiry.Day(), h, m, 0, 0, marketcal.IST).Unix()
	}
	body := map[string]any{
		"bars": []map[string]any{
			{"ts": barTs(10, 0), "open": 6000.0, "high": 6010.0, "low": 5990.0, "close": 6005.0, "volume": 100.0},
			{"ts": barTs(22, 0), "open": 6005.0, "high": 6020.0, "low": 6000.0, "close": 6015.0, "volume": 120.0},
		},
		"strategy": map[string]any{"type": "buy_and_hold"},
		"config": map[string]any{
			"exchange": "MCX",
			"segment":  "futures",
			"contract": map[string]any{"expiry": "2026-04-28", "lots": 1, "lot_size": 100.0},
		},
	}
	rec := postJSON(t, s.Handler(), "/api/v1/backtests", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("mcx late bar: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	// The same bars on NSE are rejected: the 22:00 bar is past the 15:30 close.
	body["config"].(map[string]any)["exchange"] = "NSE"
	rec = postJSON(t, s.Handler(), "/api/v1/backtests", body)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "beyond contract expiry") {
		t.Fatalf("nse late bar: status = %d, body = %s (want 400 beyond contract expiry)", rec.Code, rec.Body.String())
	}
}
