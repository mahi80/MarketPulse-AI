package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/fills"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/reviews"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/runs"
)

const chargedTradebookCSV = `symbol,trade_type,quantity,price,trade_id,order_id,order_execution_time,brokerage,stt,exchange_charges,stamp_duty,sebi_fee,gst,total_charges
RELIANCE,buy,10,101,T1,O1,2026-04-27 09:20:05,5,0,2,1,0.1,1.26,9.36
RELIANCE,sell,10,105.5,T2,O2,2026-04-27 15:20:05,7,2,2,0,0.1,1.26,15.36
`

type reviewEnvelope struct {
	Review reviews.Review `json:"review"`
}

func near(got, want float64) bool {
	d := got - want
	return d < 1e-9 && d > -1e-9
}

func decodeReview(t *testing.T, rec *httptest.ResponseRecorder) reviews.Review {
	t.Helper()
	var env reviewEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode review: %v (body %s)", err, rec.Body.String())
	}
	return env.Review
}

func TestReviewCreateGetUpdateDeleteLifecycle(t *testing.T) {
	s, auditBuf := serverWithBacktester(t, nil)
	h := s.Handler()
	ist := time.FixedZone("IST", 19800)
	entryTs := time.Date(2026, 4, 27, 9, 20, 5, 0, ist).Unix()
	exitTs := time.Date(2026, 4, 27, 15, 20, 5, 0, ist).Unix()

	rec := postCSV(t, h, "/api/v1/tradebooks?source=zerodha&file_name=charges.csv", chargedTradebookCSV)
	if rec.Code != http.StatusOK {
		t.Fatalf("import status = %d body %s", rec.Code, rec.Body.String())
	}
	var imp fills.Import
	if err := json.Unmarshal(rec.Body.Bytes(), &imp); err != nil {
		t.Fatalf("decode import: %v", err)
	}
	if !imp.ChargesIncluded || !near(imp.TotalCharges, 24.72) {
		t.Fatalf("import charges = %+v", imp)
	}

	runAt := time.Date(2026, 12, 20, 9, 15, 0, 0, time.UTC)
	if err := s.runs.Save(&runs.Run{
		ID:               "run-rev-1",
		CreatedAt:        runAt,
		Symbol:           "RELIANCE",
		Bars:             8,
		Strategy:         engine.StrategySpec{Type: "ema_cross", Fast: 2, Slow: 4, Qty: 10},
		InputFingerprint: "fp-1234567890abcdef",
		Report: &engine.Report{
			Trades: []engine.Trade{{
				EntryTs: entryTs, EntryPrice: 100, ExitTs: exitTs, ExitPrice: 105,
				Qty: 10, GrossPnl: 50, Costs: 20, EntryCost: 9, ExitCost: 11, NetPnl: 30,
			}},
			TotalCosts: 20,
			CostBreakdown: engine.CostBreakdown{
				Brokerage: 10, STT: 5, ExchangeTxn: 2, StampDuty: 1, SEBIFee: 0.2, GST: 1.8,
			},
		},
	}); err != nil {
		t.Fatalf("seed run: %v", err)
	}

	// Unknown fields (including spoofed server-managed ones) are rejected.
	rec = sendJSON(t, h, http.MethodPost, "/api/v1/reviews", map[string]any{
		"run_id": "run-rev-1", "import_id": imp.ImportID, "id": "rv-fake",
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unknown field") {
		t.Fatalf("spoofed create status = %d body %s", rec.Code, rec.Body.String())
	}

	rec = sendJSON(t, h, http.MethodPost, "/api/v1/reviews", map[string]any{
		"run_id":     " run-rev-1 ",
		"import_id":  imp.ImportID,
		"title":      "",
		"hypothesis": "  breakout retest holds ",
		"lesson":     "  wait for the retest candle ",
		"tags":       []string{" breakout ", "Breakout", "", "Risk"},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d body %s", rec.Code, rec.Body.String())
	}
	created := decodeReview(t, rec)
	if !strings.HasPrefix(created.ID, "rv-") {
		t.Fatalf("id = %q, want rv- prefix", created.ID)
	}
	if created.Revision != 1 || created.Actor != "api" || created.Symbol != "RELIANCE" {
		t.Fatalf("created meta = %+v", created)
	}
	if created.Title != "RELIANCE execution review" {
		t.Fatalf("default title = %q", created.Title)
	}
	if created.Hypothesis != "breakout retest holds" || created.Lesson != "wait for the retest candle" {
		t.Fatalf("notes = %q / %q", created.Hypothesis, created.Lesson)
	}
	if len(created.Tags) != 2 || created.Tags[0] != "breakout" || created.Tags[1] != "Risk" {
		t.Fatalf("tags = %v", created.Tags)
	}
	if created.RunID != "run-rev-1" || created.ImportID != imp.ImportID {
		t.Fatalf("ids = %q / %q", created.RunID, created.ImportID)
	}
	if created.CreatedAt.IsZero() || !created.UpdatedAt.Equal(created.CreatedAt) {
		t.Fatalf("timestamps = %v / %v", created.CreatedAt, created.UpdatedAt)
	}

	ev := created.Evidence
	if ev.Symbol != "RELIANCE" {
		t.Fatalf("evidence symbol = %q", ev.Symbol)
	}
	if !ev.Run.CreatedAt.Equal(runAt) || ev.Run.Strategy != "ema_cross" || ev.Run.InputFingerprint != "fp-1234567890abcdef" {
		t.Fatalf("evidence run = %+v", ev.Run)
	}
	if ev.Import.Source != "zerodha" || ev.Import.FileName != "charges.csv" ||
		ev.Import.Rows != 2 || ev.Import.Accepted != 2 || ev.Import.Duplicates != 0 ||
		ev.Import.ImportedAt != imp.ImportedAt || !ev.Import.ChargesIncluded || !near(ev.Import.TotalCharges, 24.72) {
		t.Fatalf("evidence import = %+v", ev.Import)
	}
	rep := ev.Reconcile
	if rep.Version != fills.ReconcileVersion || rep.RunID != "run-rev-1" || rep.ImportID != imp.ImportID ||
		rep.Symbol != "RELIANCE" || rep.Matched != 1 || rep.ActualFills != 2 {
		t.Fatalf("evidence reconcile meta = %+v", rep)
	}
	if !rep.ChargesIncluded || !near(rep.TotalActualCharges, 24.72) || !near(rep.TotalExpectedCosts, 20) {
		t.Fatalf("evidence reconcile charges = %+v", rep)
	}
	if rep.TotalGrossDiff != -5 || !near(rep.TotalNetDiff, -9.72) || !near(rep.MatchedNetDiff, -9.72) {
		t.Fatalf("evidence reconcile diffs = gross %v net %v matched %v", rep.TotalGrossDiff, rep.TotalNetDiff, rep.MatchedNetDiff)
	}
	if want := reviews.Digest(rep); ev.ReconcileDigest != want || len(want) != 64 {
		t.Fatalf("digest = %q, want %q", ev.ReconcileDigest, want)
	}
	if !strings.Contains(auditBuf.String(), `"action":"review_created"`) {
		t.Fatalf("audit missing review_created: %s", auditBuf.String())
	}

	// List returns summaries without the evidence snapshot.
	listRec := do(t, h, http.MethodGet, "/api/v1/reviews")
	if listRec.Code != http.StatusOK {
		t.Fatalf("list status = %d body %s", listRec.Code, listRec.Body.String())
	}
	if strings.Contains(listRec.Body.String(), "reconcile_digest") {
		t.Fatalf("list leaked evidence snapshot: %s", listRec.Body.String())
	}
	var listed struct {
		Reviews []reviews.Summary `json:"reviews"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listed.Reviews) != 1 {
		t.Fatalf("listed = %+v", listed.Reviews)
	}
	sum := listed.Reviews[0]
	if sum.ID != created.ID || sum.Symbol != "RELIANCE" || sum.RunID != "run-rev-1" ||
		sum.ReconcileVersion != fills.ReconcileVersion || sum.Matched != 1 ||
		!sum.ChargesIncluded || !near(sum.TotalNetDiff, -9.72) || !sum.HasLesson || sum.Revision != 1 {
		t.Fatalf("summary = %+v", sum)
	}

	getRec := do(t, h, http.MethodGet, "/api/v1/reviews/"+created.ID)
	if getRec.Code != http.StatusOK {
		t.Fatalf("get status = %d body %s", getRec.Code, getRec.Body.String())
	}
	got := decodeReview(t, getRec)
	if got.ID != created.ID || got.Evidence.ReconcileDigest != ev.ReconcileDigest {
		t.Fatalf("get mismatch = %+v", got)
	}

	// Update edits notes only; evidence and identifiers are rejected as unknown fields.
	rec = sendJSON(t, h, http.MethodPut, "/api/v1/reviews/"+created.ID, map[string]any{
		"run_id": "run-other", "title": "edited",
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unknown field") {
		t.Fatalf("immutable update status = %d body %s", rec.Code, rec.Body.String())
	}
	time.Sleep(2 * time.Millisecond)
	rec = sendJSON(t, h, http.MethodPut, "/api/v1/reviews/"+created.ID, map[string]any{
		"title":      " RELIANCE retest review ",
		"hypothesis": "breakout retest holds",
		"lesson":     "enter only after the retest candle closes green",
		"tags":       []string{"retest", "Retest", " ORB "},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d body %s", rec.Code, rec.Body.String())
	}
	updated := decodeReview(t, rec)
	if updated.Revision != 2 || updated.Title != "RELIANCE retest review" {
		t.Fatalf("updated = title %q rev %d", updated.Title, updated.Revision)
	}
	if updated.Lesson != "enter only after the retest candle closes green" {
		t.Fatalf("updated lesson = %q", updated.Lesson)
	}
	if len(updated.Tags) != 2 || updated.Tags[0] != "retest" || updated.Tags[1] != "ORB" {
		t.Fatalf("updated tags = %v", updated.Tags)
	}
	if !updated.CreatedAt.Equal(created.CreatedAt) || updated.UpdatedAt.Before(created.UpdatedAt) {
		t.Fatalf("updated timestamps = %v / %v", updated.CreatedAt, updated.UpdatedAt)
	}
	if updated.Evidence.ReconcileDigest != ev.ReconcileDigest ||
		updated.Evidence.Reconcile.TotalNetDiff != ev.Reconcile.TotalNetDiff ||
		updated.RunID != created.RunID || updated.ImportID != created.ImportID || updated.Symbol != created.Symbol {
		t.Fatalf("update changed immutable fields: %+v", updated)
	}
	if !strings.Contains(auditBuf.String(), `"action":"review_updated"`) {
		t.Fatalf("audit missing review_updated: %s", auditBuf.String())
	}

	// Invalid note fields are rejected without bumping the revision.
	rec = sendJSON(t, h, http.MethodPut, "/api/v1/reviews/"+created.ID, map[string]any{
		"title": strings.Repeat("t", 200),
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("long title update status = %d body %s", rec.Code, rec.Body.String())
	}
	getRec = do(t, h, http.MethodGet, "/api/v1/reviews/"+created.ID)
	if after := decodeReview(t, getRec); after.Revision != 2 {
		t.Fatalf("failed update bumped revision to %d", after.Revision)
	}

	delRec := do(t, h, http.MethodDelete, "/api/v1/reviews/"+created.ID)
	if delRec.Code != http.StatusOK || !strings.Contains(delRec.Body.String(), `"deleted":"`+created.ID+`"`) {
		t.Fatalf("delete status = %d body %s", delRec.Code, delRec.Body.String())
	}
	if rec := do(t, h, http.MethodGet, "/api/v1/reviews/"+created.ID); rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete status = %d", rec.Code)
	}
	if rec := do(t, h, http.MethodDelete, "/api/v1/reviews/"+created.ID); rec.Code != http.StatusNotFound {
		t.Fatalf("delete again status = %d", rec.Code)
	}
	if !strings.Contains(auditBuf.String(), `"action":"review_deleted"`) {
		t.Fatalf("audit missing review_deleted: %s", auditBuf.String())
	}
}

func TestReviewCreateAndRouteErrors(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	h := s.Handler()

	rec := postCSV(t, h, "/api/v1/tradebooks?source=zerodha&file_name=charges.csv", chargedTradebookCSV)
	if rec.Code != http.StatusOK {
		t.Fatalf("import status = %d body %s", rec.Code, rec.Body.String())
	}
	var imp fills.Import
	if err := json.Unmarshal(rec.Body.Bytes(), &imp); err != nil {
		t.Fatalf("decode import: %v", err)
	}
	ist := time.FixedZone("IST", 19800)
	entryTs := time.Date(2026, 4, 27, 9, 20, 5, 0, ist).Unix()
	exitTs := time.Date(2026, 4, 27, 15, 20, 5, 0, ist).Unix()
	if err := s.runs.Save(&runs.Run{
		ID:       "run-rev-ok",
		Symbol:   "RELIANCE",
		Bars:     8,
		Strategy: engine.StrategySpec{Type: "buy_and_hold"},
		Report: &engine.Report{
			Trades: []engine.Trade{{
				EntryTs: entryTs, EntryPrice: 100, ExitTs: exitTs, ExitPrice: 105,
				Qty: 10, GrossPnl: 50, Costs: 20, NetPnl: 30,
			}},
			TotalCosts: 20,
		},
	}); err != nil {
		t.Fatalf("seed run: %v", err)
	}
	// A run file on disk with a null report: runs.Save refuses nil reports, so
	// write the JSON directly to exercise the handler's guard.
	if err := os.MkdirAll(filepath.Join(s.cfg.DataDir, "runs"), 0o755); err != nil {
		t.Fatalf("mkdir runs: %v", err)
	}
	raw, _ := json.Marshal(map[string]any{
		"id": "run-rev-noreport", "created_at": "2026-12-20T09:15:00Z",
		"symbol": "RELIANCE", "bars": 1, "strategy": map[string]any{"type": "buy_and_hold"}, "report": nil,
	})
	if err := os.WriteFile(filepath.Join(s.cfg.DataDir, "runs", "run-rev-noreport.json"), raw, 0o644); err != nil {
		t.Fatalf("write run file: %v", err)
	}
	if err := s.runs.Save(&runs.Run{
		ID:       "run-rev-nosymbol",
		Bars:     8,
		Strategy: engine.StrategySpec{Type: "buy_and_hold"},
		Report:   &engine.Report{Trades: []engine.Trade{}},
	}); err != nil {
		t.Fatalf("seed symbol-less run: %v", err)
	}

	cases := []struct {
		name   string
		method string
		path   string
		body   any
		raw    string
		want   int
		substr string
	}{
		{name: "missing ids", method: http.MethodPost, path: "/api/v1/reviews", body: map[string]any{"run_id": "run-rev-ok"}, want: 400, substr: "run_id and import_id are required"},
		{name: "unknown field", method: http.MethodPost, path: "/api/v1/reviews", body: map[string]any{"run_id": "run-rev-ok", "import_id": imp.ImportID, "symbol": "RELIANCE"}, want: 400, substr: "unknown field"},
		{name: "malformed json", method: http.MethodPost, path: "/api/v1/reviews", raw: "{", want: 400, substr: "invalid request body"},
		{name: "two objects", method: http.MethodPost, path: "/api/v1/reviews", raw: `{"run_id":"run-rev-ok","import_id":"` + imp.ImportID + `"}{}`, want: 400, substr: "single JSON object"},
		{name: "invalid run id", method: http.MethodPost, path: "/api/v1/reviews", body: map[string]any{"run_id": "bad id", "import_id": imp.ImportID}, want: 400, substr: "run"},
		{name: "missing run", method: http.MethodPost, path: "/api/v1/reviews", body: map[string]any{"run_id": "run-missing", "import_id": imp.ImportID}, want: 404, substr: "not found"},
		{name: "run without report", method: http.MethodPost, path: "/api/v1/reviews", body: map[string]any{"run_id": "run-rev-noreport", "import_id": imp.ImportID}, want: 400, substr: "has no report"},
		{name: "run without symbol", method: http.MethodPost, path: "/api/v1/reviews", body: map[string]any{"run_id": "run-rev-nosymbol", "import_id": imp.ImportID}, want: 400, substr: "no symbol"},
		{name: "invalid import id", method: http.MethodPost, path: "/api/v1/reviews", body: map[string]any{"run_id": "run-rev-ok", "import_id": "bad id"}, want: 400, substr: "import"},
		{name: "missing import", method: http.MethodPost, path: "/api/v1/reviews", body: map[string]any{"run_id": "run-rev-ok", "import_id": "tb-20260427T160000Z-00000000"}, want: 404, substr: "not found"},
		{name: "too many tags", method: http.MethodPost, path: "/api/v1/reviews", body: map[string]any{"run_id": "run-rev-ok", "import_id": imp.ImportID, "tags": []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}}, want: 400, substr: "at most 10 tags"},
		{name: "long lesson", method: http.MethodPost, path: "/api/v1/reviews", body: map[string]any{"run_id": "run-rev-ok", "import_id": imp.ImportID, "lesson": strings.Repeat("l", 4001)}, want: 400, substr: "lesson must be at most"},
		{name: "get invalid id", method: http.MethodGet, path: "/api/v1/reviews/not-a-review", want: 400, substr: "invalid review id"},
		{name: "get missing", method: http.MethodGet, path: "/api/v1/reviews/rv-20260101T000000Z-deadbeef", want: 404, substr: "not found"},
		{name: "put invalid id", method: http.MethodPut, path: "/api/v1/reviews/not-a-review", body: map[string]any{"title": "x"}, want: 400, substr: "invalid review id"},
		{name: "put missing", method: http.MethodPut, path: "/api/v1/reviews/rv-20260101T000000Z-deadbeef", body: map[string]any{"title": "x"}, want: 404, substr: "not found"},
		{name: "put unknown field", method: http.MethodPut, path: "/api/v1/reviews/rv-20260101T000000Z-deadbeef", body: map[string]any{"revision": 5}, want: 400, substr: "unknown field"},
		{name: "delete invalid id", method: http.MethodDelete, path: "/api/v1/reviews/not-a-review", want: 400, substr: "invalid review id"},
		{name: "delete missing", method: http.MethodDelete, path: "/api/v1/reviews/rv-20260101T000000Z-deadbeef", want: 404, substr: "not found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var rec *httptest.ResponseRecorder
			switch {
			case tc.raw != "":
				req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.raw))
				req.Header.Set("Content-Type", "application/json")
				rec = httptest.NewRecorder()
				h.ServeHTTP(rec, req)
			case tc.body != nil:
				rec = sendJSON(t, h, tc.method, tc.path, tc.body)
			default:
				rec = do(t, h, tc.method, tc.path)
			}
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tc.want, rec.Body.String())
			}
			if !strings.Contains(strings.ToLower(rec.Body.String()), strings.ToLower(tc.substr)) {
				t.Fatalf("body %s does not contain %q", rec.Body.String(), tc.substr)
			}
		})
	}

	// None of the rejected creates should have persisted a review.
	listRec := do(t, h, http.MethodGet, "/api/v1/reviews")
	var listed struct {
		Reviews []reviews.Summary `json:"reviews"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listed.Reviews) != 0 {
		t.Fatalf("rejected creates persisted reviews: %+v", listed.Reviews)
	}
}
