package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/quality"
)

func importCSV(t *testing.T, h http.Handler, symbol, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/bars/import?symbol="+url.QueryEscape(symbol), strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func istEpoch(t *testing.T, s string) int64 {
	t.Helper()
	ts, err := time.ParseInLocation("2006-01-02 15:04", s, bars.IST)
	if err != nil {
		t.Fatalf("parse IST %q: %v", s, err)
	}
	return ts.Unix()
}

// cleanTwoDayCSV: Mon 2025-12-29 and Tue 2025-12-30, 5 bars each, 5-minute cadence.
const cleanTwoDayCSV = `ts,open,high,low,close,volume
2025-12-29 09:15,100,101,99,100.5,1000
2025-12-29 09:20,100.5,101.5,100,101,1100
2025-12-29 09:25,101,102,100.5,101.5,1200
2025-12-29 09:30,101.5,102.5,101,102,1300
2025-12-29 09:35,102,103,101.5,102.5,1400
2025-12-30 09:15,102.5,103.5,102,103,1000
2025-12-30 09:20,103,104,102.5,103.5,1100
2025-12-30 09:25,103.5,104.5,103,104,1200
2025-12-30 09:30,104,105,103.5,104.5,1300
2025-12-30 09:35,104.5,105.5,104,105,1400
`

func TestQualityListEmptyAndImportAccounting(t *testing.T) {
	s, auditBuf := serverWithBacktester(t, nil)
	h := s.Handler()

	rec := do(t, h, http.MethodGet, "/api/v1/quality/bars")
	if rec.Code != http.StatusOK {
		t.Fatalf("empty quality list: %d %s", rec.Code, rec.Body.String())
	}
	var empty struct {
		Symbols     []quality.Summary `json:"symbols"`
		EvaluatedAt string            `json:"evaluated_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &empty); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(empty.Symbols) != 0 || empty.EvaluatedAt == "" {
		t.Fatalf("empty list: %+v", empty)
	}

	// First import: 4 new rows, no updates.
	first := "ts,open,high,low,close,volume\n" +
		"2025-12-29 09:15,100,101,99,100.5,10\n" +
		"2025-12-29 09:20,100.5,102,100,101.5,12\n" +
		"2025-12-29 09:25,101.5,103,101,102,11\n" +
		"2025-12-29 09:30,102,104,101.5,102.5,15\n"
	rec = importCSV(t, h, "ACC", first)
	if rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body.String())
	}
	var res1 bars.ImportResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res1); err != nil {
		t.Fatal(err)
	}
	if res1.Rows != 4 || res1.Inserted != 4 || res1.Updated != 0 || res1.Total != 4 {
		t.Fatalf("first import result: %+v", res1)
	}

	// Second import: one corrected close, one new ts, one identical row.
	second := "ts,open,high,low,close,volume\n" +
		"2025-12-29 09:30,102,104,101.5,102.75,15\n" + // corrected
		"2025-12-29 09:35,102.75,105,102,103,16\n" + // new
		"2025-12-29 09:15,100,101,99,100.5,10\n" // identical
	rec = importCSV(t, h, "ACC", second)
	if rec.Code != http.StatusOK {
		t.Fatalf("second import: %d %s", rec.Code, rec.Body.String())
	}
	var res2 bars.ImportResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res2); err != nil {
		t.Fatal(err)
	}
	if res2.Rows != 3 || res2.Inserted != 1 || res2.Updated != 1 || res2.Total != 5 {
		t.Fatalf("second import result: %+v", res2)
	}
	if !strings.Contains(auditBuf.String(), "rows=3 inserted=1 updated=1 total=5") {
		t.Fatalf("audit missing import accounting: %s", auditBuf.String())
	}
}

func TestQualityReportForCleanSeries(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	h := s.Handler()
	lastTs := istEpoch(t, "2025-12-30 09:35")
	fixedNow := time.Unix(lastTs+3600, 0)
	s.now = func() time.Time { return fixedNow }

	if rec := importCSV(t, h, "NIFTY-Q", cleanTwoDayCSV); rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body.String())
	}

	rec := do(t, h, http.MethodGet, "/api/v1/quality/bars/NIFTY-Q")
	if rec.Code != http.StatusOK {
		t.Fatalf("quality detail: %d %s", rec.Code, rec.Body.String())
	}
	var rep quality.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if rep.Symbol != "NIFTY-Q" || rep.Bars != 10 || rep.IntervalSeconds != 300 {
		t.Fatalf("report basics: %+v", rep)
	}
	if rep.Status != quality.StatusOK {
		t.Fatalf("status = %q, checks = %+v", rep.Status, rep.Checks)
	}
	if rep.FirstTimeIST != "2025-12-29 09:15:00" || rep.LastTimeIST != "2025-12-30 09:35:00" {
		t.Fatalf("IST range: %q -> %q", rep.FirstTimeIST, rep.LastTimeIST)
	}
	if rep.Stale || rep.StaleHours != 1 {
		t.Fatalf("staleness: %v %v", rep.Stale, rep.StaleHours)
	}
	if rep.EvaluatedAt != fixedNow.UTC().Format(time.RFC3339) {
		t.Fatalf("evaluated_at = %q", rep.EvaluatedAt)
	}
	if len(rep.IntradayGaps) != 0 || rep.MissingSessionsCount != 0 || len(rep.Outliers) != 0 {
		t.Fatalf("unexpected findings: %+v", rep)
	}
	if len(rep.Checks) < 6 || len(rep.Assumptions) == 0 {
		t.Fatalf("checks/assumptions missing: %+v", rep)
	}
	for _, c := range rep.Checks {
		if c.Status == quality.CheckWarn {
			t.Fatalf("unexpected warn check: %+v", c)
		}
	}

	rec = do(t, h, http.MethodGet, "/api/v1/quality/bars")
	var list struct {
		Symbols     []quality.Summary `json:"symbols"`
		EvaluatedAt string            `json:"evaluated_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Symbols) != 1 {
		t.Fatalf("list len = %d", len(list.Symbols))
	}
	sm := list.Symbols[0]
	if sm.Symbol != "NIFTY-Q" || sm.Status != quality.StatusOK || sm.Warnings != 0 || sm.Stale || sm.IntervalSeconds != 300 || sm.Bars != 10 {
		t.Fatalf("summary: %+v", sm)
	}
	if list.EvaluatedAt != fixedNow.UTC().Format(time.RFC3339) {
		t.Fatalf("list evaluated_at = %q", list.EvaluatedAt)
	}
}

func TestQualityDetectsGapAndMissingSessions(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	h := s.Handler()
	lastTs := istEpoch(t, "2026-01-02 09:20")
	fixedNow := time.Unix(lastTs+60, 0)
	s.now = func() time.Time { return fixedNow }

	// Mon 2025-12-29 with a missing 09:30 bar, then Fri 2026-01-02.
	// Tue 30, Wed 31 and Thu 2026-01-01 (no holiday configured) have no bars.
	csv := `ts,open,high,low,close,volume
2025-12-29 09:15,100,101,99,100.5,1000
2025-12-29 09:20,100.5,101.5,100,101,1100
2025-12-29 09:25,101,102,100.5,101.5,1200
2025-12-29 09:35,101.5,103,101,102.5,1300
2026-01-02 09:15,102.5,103.5,102,103,1000
2026-01-02 09:20,103,104,102.5,103.5,1100
`
	if rec := importCSV(t, h, "GAP-Q", csv); rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body.String())
	}
	rec := do(t, h, http.MethodGet, "/api/v1/quality/bars/GAP-Q")
	if rec.Code != http.StatusOK {
		t.Fatalf("detail: %d %s", rec.Code, rec.Body.String())
	}
	var rep quality.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if rep.Status != quality.StatusWarn {
		t.Fatalf("status = %q, want warn", rep.Status)
	}
	if rep.IntervalSeconds != 300 || len(rep.IntradayGaps) != 1 || rep.MissingSlots != 1 {
		t.Fatalf("gap detection: interval=%d gaps=%+v slots=%d", rep.IntervalSeconds, rep.IntradayGaps, rep.MissingSlots)
	}
	if rep.IntradayGaps[0].AfterTimeIST != "2025-12-29 09:25:00" || rep.IntradayGaps[0].BeforeTimeIST != "2025-12-29 09:35:00" {
		t.Fatalf("gap timestamps: %+v", rep.IntradayGaps[0])
	}
	if rep.MissingSessionsCount != 3 {
		t.Fatalf("missing sessions = %d (%+v), want 3", rep.MissingSessionsCount, rep.MissingSessions)
	}
	gotDates := []string{}
	for _, ms := range rep.MissingSessions {
		gotDates = append(gotDates, ms.Date)
	}
	if strings.Join(gotDates, ",") != "2025-12-30,2025-12-31,2026-01-01" {
		t.Fatalf("missing dates = %v", gotDates)
	}
	if rep.Stale {
		t.Fatalf("fresh series flagged stale: hours=%v", rep.StaleHours)
	}

	rec = do(t, h, http.MethodGet, "/api/v1/quality/bars")
	var list struct {
		Symbols []quality.Summary `json:"symbols"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Symbols) != 1 {
		t.Fatalf("list len = %d", len(list.Symbols))
	}
	sm := list.Symbols[0]
	if sm.Status != quality.StatusWarn || sm.IntradayGaps != 1 || sm.MissingSlots != 1 || sm.MissingSessionsCount != 3 || sm.Warnings != 2 {
		t.Fatalf("summary: %+v", sm)
	}
}

func TestQualityHolidaysFileRemovesSessions(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "holidays.txt"), []byte("# holidays\n2026-01-01\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Env: "test", Version: "test", DataDir: dir}
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	s, err := New(cfg, log, audit.New(&bytes.Buffer{}), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	h := s.Handler()

	csv := `ts,open,high,low,close,volume
2025-12-29 09:15,100,101,99,100.5,1000
2025-12-29 09:20,100.5,101.5,100,101,1100
2026-01-02 09:15,102.5,103.5,102,103,1000
2026-01-02 09:20,103,104,102.5,103.5,1100
`
	if rec := importCSV(t, h, "HOL-Q", csv); rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body.String())
	}
	rec := do(t, h, http.MethodGet, "/api/v1/quality/bars/HOL-Q")
	var rep quality.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if rep.MissingSessionsCount != 2 {
		t.Fatalf("missing sessions = %d (%+v), want 2 (Jan 1 is a holiday)", rep.MissingSessionsCount, rep.MissingSessions)
	}
	if len(rep.MissingSessions) != 2 || rep.MissingSessions[0].Date != "2025-12-30" || rep.MissingSessions[1].Date != "2025-12-31" {
		t.Fatalf("missing dates: %+v", rep.MissingSessions)
	}
}

func TestQualityErrorsAndMethods(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	h := s.Handler()

	if rec := do(t, h, http.MethodGet, "/api/v1/quality/bars/NOPE"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing symbol: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(t, h, http.MethodGet, "/api/v1/quality/bars/-bad"); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid symbol: %d %s", rec.Code, rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/quality/bars", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST quality: %d, want 405", rec.Code)
	}
}
