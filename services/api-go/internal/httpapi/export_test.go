package httpapi

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

func seedExportedRun(t *testing.T) (*Server, string) {
	t.Helper()
	fb := &fakeBacktester{report: &engine.Report{
		FinalEquity:    199992.78,
		TotalReturnPct: -0.00361,
		MaxDrawdownPct: 0.12,
		TotalCosts:     44.72,
		Trades: []engine.Trade{
			{EntryTs: 1766889000, EntryPrice: 100.5, ExitTs: 1766890800, ExitPrice: 102, Qty: 75, GrossPnl: 112.5, Costs: 22.36, NetPnl: 90.14},
			{EntryTs: 1766892600, EntryPrice: 102, ExitTs: 1766894400, ExitPrice: 101, Qty: 75, GrossPnl: -75, Costs: 22.36, NetPnl: -97.36},
		},
		EquityCurve: [][2]float64{
			{1766889000, 200000},
			{1766890800, 200090.14},
			{1766894400, 199992.78},
		},
	}}
	s, _ := serverWithBacktester(t, fb)
	rec := postJSON(t, s.Handler(), "/api/v1/backtests", validBacktestBody())
	if rec.Code != http.StatusOK {
		t.Fatalf("seed run: %d %s", rec.Code, rec.Body.String())
	}
	var resp backtestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.RunID == "" {
		t.Fatalf("seed run decode: %v %s", err, rec.Body.String())
	}
	return s, resp.RunID
}

func TestRunExportJSON(t *testing.T) {
	s, id := seedExportedRun(t)
	rec := do(t, s.Handler(), http.MethodGet, "/api/v1/backtests/"+id+"/export")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content-type = %q", ct)
	}
	wantDisp := `attachment; filename="marketpulse-run-` + id + `.json"`
	if got := rec.Header().Get("Content-Disposition"); got != wantDisp {
		t.Fatalf("disposition = %q, want %q", got, wantDisp)
	}
	var run struct {
		ID       string              `json:"id"`
		Symbol   string              `json:"symbol"`
		Bars     int                 `json:"bars"`
		Strategy engine.StrategySpec `json:"strategy"`
		Config   engine.ConfigSpec   `json:"config"`
		Report   *engine.Report      `json:"report"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil {
		t.Fatalf("decode export: %v", err)
	}
	if run.ID != id || run.Bars != 4 || run.Strategy.Type != "ema_cross" {
		t.Fatalf("run metadata wrong: %+v", run)
	}
	if run.Config.InitialEquity == nil || *run.Config.InitialEquity != 200000 {
		t.Fatalf("config not exported: %+v", run.Config)
	}
	if run.Report == nil || len(run.Report.Trades) != 2 || len(run.Report.EquityCurve) != 3 {
		t.Fatalf("report not exported: %+v", run.Report)
	}
}

func TestRunExportTradesCSV(t *testing.T) {
	s, id := seedExportedRun(t)
	rec := do(t, s.Handler(), http.MethodGet, "/api/v1/backtests/"+id+"/export?format=csv")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/csv; charset=utf-8" {
		t.Fatalf("content-type = %q", ct)
	}
	wantDisp := `attachment; filename="marketpulse-run-` + id + `-trades.csv"`
	if got := rec.Header().Get("Content-Disposition"); got != wantDisp {
		t.Fatalf("disposition = %q, want %q", got, wantDisp)
	}
	rows, err := csv.NewReader(bytes.NewReader(rec.Body.Bytes())).ReadAll()
	if err != nil {
		t.Fatalf("parse csv: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want header + 2 trades: %v", len(rows), rows)
	}
	wantHeader := []string{
		"trade_no", "entry_ts", "entry_time_ist", "entry_price",
		"exit_ts", "exit_time_ist", "exit_price", "qty",
		"gross_pnl", "costs", "net_pnl",
	}
	if strings.Join(rows[0], ",") != strings.Join(wantHeader, ",") {
		t.Fatalf("header = %v, want %v", rows[0], wantHeader)
	}
	wantRow1 := []string{
		"1", "1766889000", "2025-12-28 08:00:00", "100.5",
		"1766890800", "2025-12-28 08:30:00", "102", "75",
		"112.5", "22.36", "90.14",
	}
	if strings.Join(rows[1], ",") != strings.Join(wantRow1, ",") {
		t.Fatalf("row1 = %v, want %v", rows[1], wantRow1)
	}
	wantRow2 := []string{
		"2", "1766892600", "2025-12-28 09:00:00", "102",
		"1766894400", "2025-12-28 09:30:00", "101", "75",
		"-75", "22.36", "-97.36",
	}
	if strings.Join(rows[2], ",") != strings.Join(wantRow2, ",") {
		t.Fatalf("row2 = %v, want %v", rows[2], wantRow2)
	}
}

func TestRunExportEquityCSV(t *testing.T) {
	s, id := seedExportedRun(t)
	rec := do(t, s.Handler(), http.MethodGet, "/api/v1/backtests/"+id+"/export?format=equity")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	wantDisp := `attachment; filename="marketpulse-run-` + id + `-equity.csv"`
	if got := rec.Header().Get("Content-Disposition"); got != wantDisp {
		t.Fatalf("disposition = %q, want %q", got, wantDisp)
	}
	rows, err := csv.NewReader(bytes.NewReader(rec.Body.Bytes())).ReadAll()
	if err != nil {
		t.Fatalf("parse csv: %v", err)
	}
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want header + 3 points: %v", len(rows), rows)
	}
	if strings.Join(rows[0], ",") != "ts,time_ist,equity" {
		t.Fatalf("header = %v", rows[0])
	}
	if strings.Join(rows[1], ",") != "1766889000,2025-12-28 08:00:00,200000" {
		t.Fatalf("row1 = %v", rows[1])
	}
	if strings.Join(rows[3], ",") != "1766894400,2025-12-28 09:30:00,199992.78" {
		t.Fatalf("row3 = %v", rows[3])
	}
}

func TestRunExportErrors(t *testing.T) {
	s, id := seedExportedRun(t)
	h := s.Handler()

	rec := do(t, h, http.MethodGet, "/api/v1/backtests/"+id+"/export?format=xlsx")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "want json, csv or equity") {
		t.Fatalf("bad format: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(t, h, http.MethodGet, "/api/v1/backtests/does-not-exist/export"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing run: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(t, h, http.MethodGet, "/api/v1/backtests/-bad/export"); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid id: %d %s", rec.Code, rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/backtests/"+id+"/export", nil)
	postRec := httptest.NewRecorder()
	h.ServeHTTP(postRec, req)
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST export: %d, want 405", postRec.Code)
	}
}

func TestRunExportEmptyTradesCSVIsHeaderOnly(t *testing.T) {
	fb := &fakeBacktester{report: &engine.Report{
		FinalEquity: 200000,
		Trades:      []engine.Trade{},
		EquityCurve: [][2]float64{{1766889000, 200000}},
	}}
	s, _ := serverWithBacktester(t, fb)
	rec := postJSON(t, s.Handler(), "/api/v1/backtests", validBacktestBody())
	var resp backtestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.RunID == "" {
		t.Fatalf("seed decode: %v %s", err, rec.Body.String())
	}
	exp := do(t, s.Handler(), http.MethodGet, "/api/v1/backtests/"+resp.RunID+"/export?format=csv")
	if exp.Code != http.StatusOK {
		t.Fatalf("status = %d", exp.Code)
	}
	rows, err := csv.NewReader(bytes.NewReader(exp.Body.Bytes())).ReadAll()
	if err != nil {
		t.Fatalf("parse csv: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want header only: %v", len(rows), rows)
	}
}
