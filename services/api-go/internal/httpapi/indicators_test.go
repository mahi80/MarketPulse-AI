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

type fakeIndicatorEngine struct {
	fakeBacktester
	report *engine.IndicatorsReport
	err    error
	gotReq engine.IndicatorsRequest
	calls  int
}

func (f *fakeIndicatorEngine) Indicators(ctx context.Context, req engine.IndicatorsRequest) (*engine.IndicatorsReport, error) {
	f.calls++
	f.gotReq = req
	if f.err != nil {
		return nil, f.err
	}
	return f.report, nil
}

func f64(v float64) *float64 { return &v }

func indicatorReport() *engine.IndicatorsReport {
	return &engine.IndicatorsReport{
		Version: "indicators-v1",
		Bars:    4,
		Series: []engine.IndicatorSeries{
			{
				Type:   "sma",
				Params: map[string]any{"period": float64(2)},
				Lines: []engine.IndicatorLine{
					{Name: "value", Values: []*float64{nil, f64(101.0), f64(101.75), f64(102.75)}, Latest: f64(102.75)},
				},
			},
		},
	}
}

type indicatorsResponse struct {
	Symbol string                   `json:"symbol"`
	Report *engine.IndicatorsReport `json:"report"`
}

func TestIndicatorsNotConfiguredReturns503(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	rec := postJSON(t, s.Handler(), "/api/v1/indicators", map[string]any{
		"bars":       regimeBars(),
		"indicators": []map[string]any{{"type": "sma", "period": 2}},
	})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	// A backtest-only engine does not enable the indicators endpoint either.
	s2, _ := serverWithBacktester(t, &fakeBacktester{})
	rec = postJSON(t, s2.Handler(), "/api/v1/indicators", map[string]any{
		"bars":       regimeBars(),
		"indicators": []map[string]any{{"type": "sma", "period": 2}},
	})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("backtest-only engine: status = %d, want 503", rec.Code)
	}
}

func TestIndicatorsHappyPathNormalisesSpecs(t *testing.T) {
	fb := &fakeIndicatorEngine{report: indicatorReport()}
	s, auditBuf := serverWithBacktester(t, fb)
	rec := postJSON(t, s.Handler(), "/api/v1/indicators", map[string]any{
		"bars": regimeBars(),
		"indicators": []map[string]any{
			{"type": "SMA", "period": 2},
			{"type": "macd"},
			{"type": "bollinger", "period": 3, "stddev": 1.5},
			{"type": "vwap"},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp indicatorsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Symbol != "" || resp.Report == nil || resp.Report.Version != "indicators-v1" || len(resp.Report.Series) != 1 {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if resp.Report.Series[0].Lines[0].Latest == nil || *resp.Report.Series[0].Lines[0].Latest != 102.75 {
		t.Fatalf("latest not serialised: %+v", resp.Report.Series[0].Lines[0])
	}
	if fb.calls != 1 || len(fb.gotReq.Bars) != 4 || len(fb.gotReq.Indicators) != 4 {
		t.Fatalf("engine not called correctly: calls=%d req=%+v", fb.calls, fb.gotReq)
	}
	specs := fb.gotReq.Indicators
	if specs[0].Type != "sma" || specs[0].Period != 2 {
		t.Fatalf("sma spec not normalised: %+v", specs[0])
	}
	if specs[1].Type != "macd" || specs[1].Fast != 12 || specs[1].Slow != 26 || specs[1].Signal != 9 {
		t.Fatalf("macd defaults not applied: %+v", specs[1])
	}
	if specs[2].Type != "bollinger" || specs[2].StdDev == nil || *specs[2].StdDev != 1.5 {
		t.Fatalf("bollinger spec mangled: %+v", specs[2])
	}
	if specs[3].Type != "vwap" {
		t.Fatalf("vwap spec mangled: %+v", specs[3])
	}
	auditText := auditBuf.String()
	if !strings.Contains(auditText, `"action":"indicators_evaluated"`) ||
		!strings.Contains(auditText, `"subject":"inline"`) ||
		!strings.Contains(auditText, "bars=4") || !strings.Contains(auditText, "types=sma,macd,bollinger,vwap") {
		t.Fatalf("audit event missing: %s", auditText)
	}
}

func TestIndicatorsSymbolFlowLoadsStoredBars(t *testing.T) {
	fb := &fakeIndicatorEngine{report: indicatorReport()}
	s, auditBuf := serverWithBacktester(t, fb)
	csv := "time,open,high,low,close,volume\n2026-12-28 09:15,100,101,99,100.5,1000\n2026-12-28 09:20,100.5,102,100,101.5,1200\n"
	imp := httptest.NewRequest(http.MethodPost, "/api/v1/bars/import?symbol=IND-FUT", strings.NewReader(csv))
	impRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(impRec, imp)
	if impRec.Code != http.StatusOK {
		t.Fatalf("import status = %d body = %s", impRec.Code, impRec.Body.String())
	}

	rec := postJSON(t, s.Handler(), "/api/v1/indicators", map[string]any{
		"symbol":     "IND-FUT",
		"indicators": []map[string]any{{"type": "ema", "period": 2}, {"type": "atr", "period": 2}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp indicatorsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Symbol != "IND-FUT" || resp.Report == nil {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if len(fb.gotReq.Bars) != 2 || fb.gotReq.Symbol != "IND-FUT" || len(fb.gotReq.Indicators) != 2 {
		t.Fatalf("stored bars not forwarded: %+v", fb.gotReq)
	}
	auditText := auditBuf.String()
	if !strings.Contains(auditText, `"subject":"IND-FUT"`) || !strings.Contains(auditText, "types=ema,atr") {
		t.Fatalf("audit event missing symbol/types: %s", auditText)
	}

	// Unknown symbol → 400.
	rec = postJSON(t, s.Handler(), "/api/v1/indicators", map[string]any{
		"symbol":     "NOPE",
		"indicators": []map[string]any{{"type": "sma", "period": 2}},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown symbol status = %d, want 400", rec.Code)
	}
}

func TestIndicatorsValidationErrors(t *testing.T) {
	tooMany := make([]map[string]any, 0, 13)
	for i := 0; i < 13; i++ {
		tooMany = append(tooMany, map[string]any{"type": "sma", "period": 2})
	}
	badBars := regimeBars()
	badBars[1]["high"] = 1.0 // below low

	cases := []struct {
		name string
		body any
		want string
	}{
		{"both symbol and bars", map[string]any{"symbol": "X", "bars": regimeBars(), "indicators": []map[string]any{{"type": "vwap"}}}, "not both"},
		{"neither", map[string]any{"indicators": []map[string]any{{"type": "vwap"}}}, "provide symbol or bars"},
		{"missing indicators", map[string]any{"bars": regimeBars()}, "at least 1 indicator"},
		{"empty indicators", map[string]any{"bars": regimeBars(), "indicators": []any{}}, "at least 1 indicator"},
		{"too many indicators", map[string]any{"bars": regimeBars(), "indicators": tooMany}, "at most 12"},
		{"unknown type", map[string]any{"bars": regimeBars(), "indicators": []map[string]any{{"type": "wma", "period": 5}}}, "unknown"},
		{"sma period zero", map[string]any{"bars": regimeBars(), "indicators": []map[string]any{{"type": "sma", "period": 0}}}, "period"},
		{"ema period too big", map[string]any{"bars": regimeBars(), "indicators": []map[string]any{{"type": "ema", "period": 501}}}, "period"},
		{"bollinger stddev zero", map[string]any{"bars": regimeBars(), "indicators": []map[string]any{{"type": "bollinger", "period": 3, "stddev": 0.0}}}, "stddev"},
		{"bollinger stddev too big", map[string]any{"bars": regimeBars(), "indicators": []map[string]any{{"type": "bollinger", "period": 3, "stddev": 10.5}}}, "stddev"},
		{"macd fast not below slow", map[string]any{"bars": regimeBars(), "indicators": []map[string]any{{"type": "macd", "fast": 26, "slow": 12}}}, "slow must be greater than fast"},
		{"macd signal too big", map[string]any{"bars": regimeBars(), "indicators": []map[string]any{{"type": "macd", "signal": 501}}}, "signal"},
		{"bad high/low", map[string]any{"bars": badBars, "indicators": []map[string]any{{"type": "sma", "period": 2}}}, "high/low"},
		{"unknown field", map[string]any{"bars": regimeBars(), "indicators": []map[string]any{{"type": "sma", "period": 2}}, "bogus": true}, "invalid request body"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fb := &fakeIndicatorEngine{report: indicatorReport()}
			s, _ := serverWithBacktester(t, fb)
			rec := postJSON(t, s.Handler(), "/api/v1/indicators", tc.body)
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
	fb := &fakeIndicatorEngine{report: indicatorReport()}
	s, _ := serverWithBacktester(t, fb)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/indicators", strings.NewReader("{not json"))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed JSON status = %d, want 400", rec.Code)
	}
	if fb.calls != 0 {
		t.Fatalf("engine must not be called on malformed JSON")
	}
}

func TestIndicatorsEngineErrorMapping(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{fmt.Errorf("%w: bad", engine.ErrRejected), http.StatusUnprocessableEntity},
		{fmt.Errorf("engine: %w", context.DeadlineExceeded), http.StatusGatewayTimeout},
		{errors.New("boom"), http.StatusBadGateway},
	}
	for _, tc := range cases {
		fb := &fakeIndicatorEngine{err: tc.err}
		s, _ := serverWithBacktester(t, fb)
		rec := postJSON(t, s.Handler(), "/api/v1/indicators", map[string]any{
			"bars":       regimeBars(),
			"indicators": []map[string]any{{"type": "sma", "period": 2}},
		})
		if rec.Code != tc.want {
			t.Fatalf("err %v: status = %d, want %d", tc.err, rec.Code, tc.want)
		}
	}
}

func TestIndicatorsMetaFlag(t *testing.T) {
	s, _ := serverWithBacktester(t, &fakeIndicatorEngine{report: indicatorReport()})
	rec := do(t, s.Handler(), http.MethodGet, "/api/v1/meta")
	var meta map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	if meta["indicators_enabled"] != true {
		t.Fatalf("meta indicators_enabled = %v, want true", meta["indicators_enabled"])
	}
}
