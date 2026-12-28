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

type fakePayoffEngine struct {
	fakeBacktester
	report *engine.PayoffReport
	err    error
	gotReq engine.PayoffRequest
	calls  int
}

func (f *fakePayoffEngine) Payoff(ctx context.Context, req engine.PayoffRequest) (*engine.PayoffReport, error) {
	f.calls++
	f.gotReq = req
	if f.err != nil {
		return nil, f.err
	}
	return f.report, nil
}

func payoffReport() *engine.PayoffReport {
	mp := 1.0
	ml := -4.0
	return &engine.PayoffReport{
		Version:    "payoff-v1",
		Spot:       100,
		NetPremium: 4,
		Expiry: []engine.PayoffPoint{
			{Spot: 90, Payoff: 0, Pnl: -4},
			{Spot: 110, Payoff: 5, Pnl: 1},
		},
		MaxProfit:   &mp,
		MaxLoss:     &ml,
		Breakevens:  []float64{104},
		Assumptions: []string{"European exercise", "Premiums are per unit"},
	}
}

func validPayoffBody() map[string]any {
	return map[string]any{
		"spot": 100.0,
		"legs": []map[string]any{
			{"action": "buy", "type": "call", "strike": 100.0, "premium": 6.0, "qty": 1.0},
			{"action": "sell", "type": "call", "strike": 105.0, "premium": 2.0, "qty": 1.0},
		},
	}
}

func TestPayoffNotConfiguredReturns503(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	rec := postJSON(t, s.Handler(), "/api/v1/payoff", validPayoffBody())
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	s2, _ := serverWithBacktester(t, &fakeBacktester{})
	rec = postJSON(t, s2.Handler(), "/api/v1/payoff", validPayoffBody())
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("backtest-only engine: status = %d, want 503", rec.Code)
	}
}

func TestPayoffHappyPathNormalisesAliasesAndAudits(t *testing.T) {
	fp := &fakePayoffEngine{report: payoffReport()}
	s, auditBuf := serverWithBacktester(t, fp)
	body := validPayoffBody()
	body["legs"] = []map[string]any{
		{"action": "Long", "type": "CE", "strike": 100.0, "premium": 6.0, "qty": 1.0, "iv": 0.15},
		{"action": "SHORT", "type": "pe", "strike": 95.0, "premium": 1.5, "qty": 2.0, "iv": 0.18},
	}
	body["days_to_expiry"] = 7.0
	body["days_passed"] = 1.0
	body["iv_shift_pct"] = 15.0
	body["rate"] = 0.065
	body["price_range_pct"] = 20.0
	body["price_steps"] = 11
	rec := postJSON(t, s.Handler(), "/api/v1/payoff", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Report *engine.PayoffReport `json:"report"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Report == nil || resp.Report.Version != "payoff-v1" || len(resp.Report.Breakevens) != 1 || resp.Report.Breakevens[0] != 104 {
		t.Fatalf("unexpected report: %+v", resp.Report)
	}
	if resp.Report.MaxProfit == nil || *resp.Report.MaxProfit != 1 || resp.Report.MaxLoss == nil || *resp.Report.MaxLoss != -4 {
		t.Fatalf("unexpected extrema: %+v", resp.Report)
	}
	if fp.calls != 1 || fp.gotReq.Payoff == nil {
		t.Fatalf("engine not called: calls=%d req=%+v", fp.calls, fp.gotReq)
	}
	spec := fp.gotReq.Payoff
	if spec.Spot != 100 || len(spec.Legs) != 2 {
		t.Fatalf("spec not forwarded: %+v", spec)
	}
	if spec.Legs[0].Action != "buy" || spec.Legs[0].Type != "call" || spec.Legs[1].Action != "sell" || spec.Legs[1].Type != "put" {
		t.Fatalf("leg aliases not normalised: %+v", spec.Legs)
	}
	if spec.Legs[0].IV == nil || *spec.Legs[0].IV != 0.15 || spec.Legs[1].IV == nil || *spec.Legs[1].IV != 0.18 {
		t.Fatalf("leg iv not forwarded: %+v", spec.Legs)
	}
	if spec.PriceSteps == nil || *spec.PriceSteps != 11 || spec.DaysToExpiry == nil || *spec.DaysToExpiry != 7 || spec.DaysPassed == nil || *spec.DaysPassed != 1 || spec.IVShiftPct == nil || *spec.IVShiftPct != 15 {
		t.Fatalf("optional knobs not forwarded: %+v", spec)
	}
	audit := auditBuf.String()
	if !strings.Contains(audit, `"action":"payoff_evaluated"`) || !strings.Contains(audit, "legs=2") || !strings.Contains(audit, "net_premium=4.00") {
		t.Fatalf("audit event missing: %s", audit)
	}
}

func TestPayoffValidationErrors(t *testing.T) {
	mutate := func(f func(body map[string]any)) map[string]any {
		b := validPayoffBody()
		f(b)
		return b
	}
	leg := func() map[string]any {
		return map[string]any{"action": "buy", "type": "call", "strike": 100.0, "premium": 5.0, "qty": 1.0}
	}
	cases := []struct {
		name string
		body any
		want string
	}{
		{"zero spot", mutate(func(b map[string]any) { b["spot"] = 0.0 }), "spot"},
		{"no legs", mutate(func(b map[string]any) { b["legs"] = []any{} }), "at least 1"},
		{"too many legs", mutate(func(b map[string]any) {
			legs := make([]map[string]any, 9)
			for i := range legs {
				legs[i] = leg()
			}
			b["legs"] = legs
		}), "at most 8"},
		{"bad action", mutate(func(b map[string]any) {
			b["legs"] = []map[string]any{{"action": "hold", "type": "call", "strike": 100.0, "premium": 5.0, "qty": 1.0}}
		}), "action"},
		{"bad type", mutate(func(b map[string]any) {
			b["legs"] = []map[string]any{{"action": "buy", "type": "straddle", "strike": 100.0, "premium": 5.0, "qty": 1.0}}
		}), "type"},
		{"zero strike", mutate(func(b map[string]any) {
			b["legs"] = []map[string]any{{"action": "buy", "type": "call", "strike": 0.0, "premium": 5.0, "qty": 1.0}}
		}), "strike"},
		{"negative premium", mutate(func(b map[string]any) {
			b["legs"] = []map[string]any{{"action": "buy", "type": "call", "strike": 100.0, "premium": -1.0, "qty": 1.0}}
		}), "premium"},
		{"zero qty", mutate(func(b map[string]any) {
			b["legs"] = []map[string]any{{"action": "buy", "type": "call", "strike": 100.0, "premium": 5.0, "qty": 0.0}}
		}), "qty"},
		{"bad iv", mutate(func(b map[string]any) {
			b["legs"] = []map[string]any{{"action": "buy", "type": "call", "strike": 100.0, "premium": 5.0, "qty": 1.0, "iv": 9.0}}
		}), "iv"},
		{"bad range", mutate(func(b map[string]any) { b["price_range_pct"] = 0.1 }), "price_range_pct"},
		{"bad steps", mutate(func(b map[string]any) { b["price_steps"] = 2 }), "price_steps"},
		{"bad days", mutate(func(b map[string]any) { b["days_to_expiry"] = 0.0 }), "days_to_expiry"},
		{"days passed without expiry", mutate(func(b map[string]any) { b["days_passed"] = 1.0 }), "requires days_to_expiry"},
		{"days passed beyond expiry", mutate(func(b map[string]any) {
			b["days_to_expiry"] = 5.0
			b["days_passed"] = 6.0
		}), "days_passed"},
		{"mixed iv", mutate(func(b map[string]any) {
			b["days_to_expiry"] = 7.0
			b["legs"] = []map[string]any{
				{"action": "buy", "type": "call", "strike": 100.0, "premium": 5.0, "qty": 1.0, "iv": 0.15},
				{"action": "sell", "type": "call", "strike": 105.0, "premium": 2.0, "qty": 1.0},
			}
		}), "every leg"},
		{"bad iv shift", mutate(func(b map[string]any) { b["iv_shift_pct"] = 150.0 }), "iv_shift_pct"},
		{"bad rate", mutate(func(b map[string]any) { b["rate"] = 0.5 }), "rate"},
		{"bad dividend", mutate(func(b map[string]any) { b["dividend_yield"] = -0.1 }), "dividend_yield"},
		{"unknown field", mutate(func(b map[string]any) { b["bogus"] = true }), "invalid request body"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fp := &fakePayoffEngine{report: payoffReport()}
			s, _ := serverWithBacktester(t, fp)
			rec := postJSON(t, s.Handler(), "/api/v1/payoff", tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("body %q does not contain %q", rec.Body.String(), tc.want)
			}
			if fp.calls != 0 {
				t.Fatalf("engine must not be called on validation errors")
			}
		})
	}

	// Malformed JSON.
	fp := &fakePayoffEngine{report: payoffReport()}
	s, _ := serverWithBacktester(t, fp)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/payoff", strings.NewReader("{not json"))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed JSON status = %d, want 400", rec.Code)
	}
}

func TestPayoffEngineErrorMapping(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{fmt.Errorf("%w: bad", engine.ErrRejected), http.StatusUnprocessableEntity},
		{fmt.Errorf("engine: %w", context.DeadlineExceeded), http.StatusGatewayTimeout},
		{errors.New("boom"), http.StatusBadGateway},
	}
	for _, tc := range cases {
		fp := &fakePayoffEngine{err: tc.err}
		s, _ := serverWithBacktester(t, fp)
		rec := postJSON(t, s.Handler(), "/api/v1/payoff", validPayoffBody())
		if rec.Code != tc.want {
			t.Fatalf("err %v: status = %d, want %d", tc.err, rec.Code, tc.want)
		}
	}
}

func TestPayoffMethodNotAllowedAndMeta(t *testing.T) {
	s, _ := serverWithBacktester(t, &fakePayoffEngine{report: payoffReport()})
	rec := do(t, s.Handler(), http.MethodGet, "/api/v1/payoff")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/v1/payoff status = %d, want 405", rec.Code)
	}

	for _, tc := range []struct {
		name string
		bt   Backtester
		want bool
	}{
		{"nil", nil, false},
		{"backtest only", &fakeBacktester{}, false},
		{"payoff", &fakePayoffEngine{report: payoffReport()}, true},
	} {
		srv, _ := serverWithBacktester(t, tc.bt)
		metaRec := do(t, srv.Handler(), http.MethodGet, "/api/v1/meta")
		var meta map[string]any
		if err := json.Unmarshal(metaRec.Body.Bytes(), &meta); err != nil {
			t.Fatalf("decode meta: %v", err)
		}
		if meta["payoff_enabled"] != tc.want {
			t.Fatalf("%s: payoff_enabled = %v, want %v", tc.name, meta["payoff_enabled"], tc.want)
		}
	}
}
