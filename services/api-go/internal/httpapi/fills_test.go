package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/fills"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/runs"
)

const tradebookCSV = `symbol,trade_type,quantity,price,trade_id,order_id,order_execution_time
RELIANCE,buy,10,101,T1,O1,2026-04-27 09:20:05
RELIANCE,sell,10,105.5,T2,O2,2026-04-27 15:20:05
`

func postCSV(t *testing.T, h http.Handler, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "text/csv")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestTradebookImportListGetAndReconcile(t *testing.T) {
	s, auditBuf := serverWithBacktester(t, nil)
	h := s.Handler()
	ist := time.FixedZone("IST", 19800)
	entryTs := time.Date(2026, 4, 27, 9, 20, 5, 0, ist).Unix()
	exitTs := time.Date(2026, 4, 27, 15, 20, 5, 0, ist).Unix()

	rec := postCSV(t, h, "/api/v1/tradebooks?source=zerodha&file_name=tradebook.csv", tradebookCSV)
	if rec.Code != http.StatusOK {
		t.Fatalf("import status = %d body %s", rec.Code, rec.Body.String())
	}
	var imp fills.Import
	if err := json.Unmarshal(rec.Body.Bytes(), &imp); err != nil {
		t.Fatalf("decode import: %v", err)
	}
	if !strings.HasPrefix(imp.ImportID, "tb-") || imp.Accepted != 2 || imp.Rows != 2 || imp.Duplicates != 0 {
		t.Fatalf("import = %+v", imp)
	}
	if imp.Source != "zerodha" || imp.FileName != "tradebook.csv" || len(imp.Fills) != 2 {
		t.Fatalf("import provenance/fills = %+v", imp)
	}
	if imp.Fills[0].Ts != entryTs || imp.Fills[1].Ts != exitTs {
		t.Fatalf("fill timestamps = %d/%d, want %d/%d", imp.Fills[0].Ts, imp.Fills[1].Ts, entryTs, exitTs)
	}

	// List returns summaries without fills.
	listRec := do(t, h, http.MethodGet, "/api/v1/tradebooks")
	if listRec.Code != http.StatusOK {
		t.Fatalf("list status = %d", listRec.Code)
	}
	var listed struct {
		Imports []fills.ImportSummary `json:"imports"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listed.Imports) != 1 || listed.Imports[0].ImportID != imp.ImportID || listed.Imports[0].Accepted != 2 {
		t.Fatalf("listed = %+v", listed.Imports)
	}

	// Detail returns the stored import with fills.
	getRec := do(t, h, http.MethodGet, "/api/v1/tradebooks/"+imp.ImportID)
	if getRec.Code != http.StatusOK {
		t.Fatalf("get status = %d body %s", getRec.Code, getRec.Body.String())
	}
	var got fills.Import
	if err := json.Unmarshal(getRec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if len(got.Fills) != 2 || got.Fills[0].Price != 101 || got.Source != "zerodha" {
		t.Fatalf("detail = %+v", got)
	}

	// Invalid and missing ids, invalid CSV.
	if rec := do(t, h, http.MethodGet, "/api/v1/tradebooks/not-an-id"); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid id status = %d", rec.Code)
	}
	if rec := do(t, h, http.MethodGet, "/api/v1/tradebooks/tb-20260427T160000Z-00000000"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing id status = %d", rec.Code)
	}
	if rec := postCSV(t, h, "/api/v1/tradebooks", "symbol,side\nX,buy\n"); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid tradebook") {
		t.Fatalf("bad csv status = %d body %s", rec.Code, rec.Body.String())
	}

	// Seed a backtest run with one expected trade for the same symbol.
	if err := s.runs.Save(&runs.Run{
		ID:       "run-rec-1",
		Symbol:   "RELIANCE",
		Bars:     8,
		Strategy: engine.StrategySpec{Type: "buy_and_hold"},
		Report: &engine.Report{
			Trades: []engine.Trade{{
				EntryTs: entryTs, EntryPrice: 100, ExitTs: exitTs, ExitPrice: 105,
				Qty: 10, GrossPnl: 50, NetPnl: 40,
			}},
		},
	}); err != nil {
		t.Fatalf("seed run: %v", err)
	}

	rec = sendJSON(t, h, http.MethodPost, "/api/v1/reconcile", map[string]any{
		"run_id": "run-rec-1", "import_id": imp.ImportID,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("reconcile status = %d body %s", rec.Code, rec.Body.String())
	}
	var rep fills.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if rep.Version != fills.ReconcileVersion || rep.Symbol != "RELIANCE" || rep.Matched != 1 ||
		rep.ExpectedTrades != 1 || rep.ActualTrades != 1 || rep.ActualFills != 2 {
		t.Fatalf("report = %+v", rep)
	}
	if len(rep.Pairs) != 1 || rep.Pairs[0].EntryDiff != 1 || rep.Pairs[0].ExitDiff != 0.5 {
		t.Fatalf("pairs = %+v", rep.Pairs)
	}
	if rep.Pairs[0].EntryTsDiff != 0 || rep.Pairs[0].ExitTsDiff != 0 {
		t.Fatalf("ts diffs = %+v", rep.Pairs[0])
	}
	if rep.TotalExpectedGross != 50 || rep.TotalActualGross != 45 || rep.TotalGrossDiff != -5 {
		t.Fatalf("totals = %+v", rep)
	}

	auditText := auditBuf.String()
	if !strings.Contains(auditText, `"action":"tradebook_imported"`) || !strings.Contains(auditText, `"action":"fills_reconciled"`) {
		t.Fatalf("audit log missing events: %s", auditText)
	}

	// Reconcile error paths.
	if rec := sendJSON(t, h, http.MethodPost, "/api/v1/reconcile", map[string]any{"run_id": "run-rec-1"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing import_id status = %d", rec.Code)
	}
	if rec := sendJSON(t, h, http.MethodPost, "/api/v1/reconcile", map[string]any{
		"run_id": "run-rec-1", "import_id": imp.ImportID, "extra": true,
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field status = %d", rec.Code)
	}
	if rec := sendJSON(t, h, http.MethodPost, "/api/v1/reconcile", map[string]any{
		"run_id": "run-missing", "import_id": imp.ImportID,
	}); rec.Code != http.StatusNotFound {
		t.Fatalf("missing run status = %d", rec.Code)
	}
	if rec := sendJSON(t, h, http.MethodPost, "/api/v1/reconcile", map[string]any{
		"run_id": "run-rec-1", "import_id": "tb-20260427T160000Z-00000000",
	}); rec.Code != http.StatusNotFound {
		t.Fatalf("missing import status = %d", rec.Code)
	}

	// A run without a symbol cannot be reconciled.
	if err := s.runs.Save(&runs.Run{
		ID:       "run-nosym",
		Bars:     4,
		Strategy: engine.StrategySpec{Type: "buy_and_hold"},
		Report:   &engine.Report{},
	}); err != nil {
		t.Fatalf("seed run: %v", err)
	}
	rec = sendJSON(t, h, http.MethodPost, "/api/v1/reconcile", map[string]any{
		"run_id": "run-nosym", "import_id": imp.ImportID,
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "no symbol") {
		t.Fatalf("no-symbol run status = %d body %s", rec.Code, rec.Body.String())
	}
}

func TestTradebookImportTooLarge(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	h := s.Handler()
	big := strings.Repeat("x", maxTradebookBodyBytes+16)
	rec := postCSV(t, h, "/api/v1/tradebooks", big)
	if rec.Code != http.StatusRequestEntityTooLarge && rec.Code != http.StatusBadRequest {
		t.Fatalf("oversized body status = %d", rec.Code)
	}
}

func TestReconcileWithChargeColumns(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	h := s.Handler()
	ist := time.FixedZone("IST", 19800)
	entryTs := time.Date(2026, 4, 27, 9, 20, 5, 0, ist).Unix()
	exitTs := time.Date(2026, 4, 27, 15, 20, 5, 0, ist).Unix()

	csv := "symbol,trade_type,quantity,price,trade_id,order_execution_time,brokerage,stt,exchange_charges,stamp_duty,sebi_fee,gst,total_charges\n" +
		"RELIANCE,buy,10,101,T1,2026-04-27 09:20:05,5,0,2,1,0.1,1.26,9.36\n" +
		"RELIANCE,sell,10,105.5,T2,2026-04-27 15:20:05,5,7,2,0,0.1,1.26,15.36\n"
	rec := postCSV(t, h, "/api/v1/tradebooks?source=zerodha", csv)
	if rec.Code != http.StatusOK {
		t.Fatalf("import status = %d body %s", rec.Code, rec.Body.String())
	}
	var imp fills.Import
	if err := json.Unmarshal(rec.Body.Bytes(), &imp); err != nil {
		t.Fatalf("decode import: %v", err)
	}
	if !imp.ChargesIncluded || imp.TotalCharges != 24.72 || imp.Fills[0].Charges == nil || imp.Fills[0].Charges.Total != 9.36 {
		t.Fatalf("import charges = %+v", imp)
	}

	if err := s.runs.Save(&runs.Run{
		ID:       "run-rec-charges",
		Symbol:   "RELIANCE",
		Bars:     8,
		Strategy: engine.StrategySpec{Type: "buy_and_hold"},
		Report: &engine.Report{
			TotalCosts:    20,
			CostBreakdown: engine.CostBreakdown{Brokerage: 10, STT: 5, ExchangeTxn: 4, StampDuty: 1, SEBIFee: 0.2, GST: 2.8},
			Trades: []engine.Trade{{
				EntryTs: entryTs, EntryPrice: 100, ExitTs: exitTs, ExitPrice: 105,
				Qty: 10, GrossPnl: 50, Costs: 20, EntryCost: 9, ExitCost: 11, NetPnl: 30,
			}},
		},
	}); err != nil {
		t.Fatalf("seed run: %v", err)
	}

	rec = sendJSON(t, h, http.MethodPost, "/api/v1/reconcile", map[string]any{
		"run_id": "run-rec-charges", "import_id": imp.ImportID,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("reconcile status = %d body %s", rec.Code, rec.Body.String())
	}
	// Check the JSON wire shape, not just the Go struct.
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	if raw["version"] != "reconcile-v2" || raw["charges_included"] != true {
		t.Fatalf("raw header = %v / %v", raw["version"], raw["charges_included"])
	}
	var rep fills.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	p := rep.Pairs[0]
	closeTo := func(got, want float64) bool {
		d := got - want
		return d < 1e-9 && d > -1e-9
	}
	if !closeTo(p.ActualCharges, 24.72) || !closeTo(p.ActualNetPnl, 20.28) || !closeTo(p.CostsDiff, 4.72) || !closeTo(p.NetDiff, -9.72) {
		t.Fatalf("pair charges = %+v", p)
	}
	if !closeTo(rep.TotalExpectedCosts, 20) || !closeTo(rep.TotalExpectedNet, 30) || !closeTo(rep.TotalActualCharges, 24.72) || !closeTo(rep.TotalActualNet, 20.28) ||
		!closeTo(rep.TotalNetDiff, -9.72) || !closeTo(rep.MatchedCostsDiff, 4.72) || !closeTo(rep.MatchedNetDiff, -9.72) || !closeTo(rep.TotalChargesDiff, 4.72) {
		t.Fatalf("charge totals = %+v", rep)
	}
	if rep.FillsWithCharges != 2 || !closeTo(rep.ActualFillCharges, 24.72) || rep.ActualChargeBreakdown == nil || rep.RunCostBreakdown == nil {
		t.Fatalf("charge breakdowns = %+v", rep)
	}
	if !closeTo(rep.ActualChargeBreakdown.Brokerage, 10) || !closeTo(rep.ActualChargeBreakdown.STT, 7) || !closeTo(rep.ActualChargeBreakdown.Total, 24.72) {
		t.Fatalf("actual breakdown = %+v", rep.ActualChargeBreakdown)
	}
	if !closeTo(rep.RunCostBreakdown.Brokerage, 10) || !closeTo(rep.RunCostBreakdown.STT, 5) {
		t.Fatalf("run breakdown = %+v", rep.RunCostBreakdown)
	}
	for _, key := range []string{"actual_charge_breakdown", "run_cost_breakdown", "matched_net_diff", "total_charges_diff"} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("response JSON missing %q", key)
		}
	}
	if _, ok := raw["pairs"].([]any)[0].(map[string]any)["actual_net_pnl"]; !ok {
		t.Fatalf("pair JSON missing actual_net_pnl")
	}
}
