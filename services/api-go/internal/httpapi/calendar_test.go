package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/marketcal"
)

func serverWithHolidays(t *testing.T, content string) *Server {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "holidays.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Env: "test", Version: "test", DataDir: dir}
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	return New(cfg, log, audit.New(&bytes.Buffer{}), nil)
}

type calendarDayBody struct {
	Exchange    string `json:"exchange"`
	Date        string `json:"date"`
	Weekday     string `json:"weekday"`
	IsSession   bool   `json:"is_session"`
	Reason      string `json:"reason"`
	PreOpenIST  string `json:"pre_open_ist"`
	OpenIST     string `json:"open_ist"`
	CloseIST    string `json:"close_ist"`
	PrevSession string `json:"prev_session"`
	NextSession string `json:"next_session"`
	Note        string `json:"note"`
}

type calendarSessionsBody struct {
	Exchange string              `json:"exchange"`
	From     string              `json:"from"`
	To       string              `json:"to"`
	Count    int                 `json:"count"`
	Sessions []marketcal.Session `json:"sessions"`
	Holidays []string            `json:"holidays"`
	Note     string              `json:"note"`
}

func getCalendarDay(t *testing.T, h http.Handler, path string) calendarDayBody {
	t.Helper()
	rec := do(t, h, http.MethodGet, path)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: status = %d body = %s", path, rec.Code, rec.Body.String())
	}
	var out calendarDayBody
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCalendarDaySessionWeekendHoliday(t *testing.T) {
	s := serverWithHolidays(t, "2025-12-30\n2026-01-01\n")
	h := s.Handler()

	mon := getCalendarDay(t, h, "/api/v1/calendar/day?date=2025-12-29")
	if mon.Exchange != "NSE" || mon.Date != "2025-12-29" || mon.Weekday != "Mon" || !mon.IsSession || mon.Reason != "session" {
		t.Fatalf("monday: %+v", mon)
	}
	if mon.OpenIST != "09:15" || mon.CloseIST != "15:30" || mon.PreOpenIST != "09:00" {
		t.Fatalf("monday hours: %+v", mon)
	}
	if mon.PrevSession != "2025-12-26" || mon.NextSession != "2025-12-31" {
		t.Fatalf("monday neighbours: %+v", mon)
	}
	if mon.Note == "" {
		t.Fatalf("note missing")
	}

	hol := getCalendarDay(t, h, "/api/v1/calendar/day?date=2025-12-30&exchange=bse")
	if hol.Exchange != "BSE" || hol.IsSession || hol.Reason != "holiday" || hol.OpenIST != "" {
		t.Fatalf("holiday: %+v", hol)
	}
	if hol.PrevSession != "2025-12-29" || hol.NextSession != "2025-12-31" {
		t.Fatalf("holiday neighbours: %+v", hol)
	}

	sun := getCalendarDay(t, h, "/api/v1/calendar/day?date=2025-12-28")
	if sun.IsSession || sun.Reason != "weekend" || sun.Weekday != "Sun" {
		t.Fatalf("sunday: %+v", sun)
	}

	// Default date comes from the server clock (IST).
	s.now = func() time.Time { return time.Date(2025, 12, 30, 8, 0, 0, 0, bars.IST) }
	today := getCalendarDay(t, h, "/api/v1/calendar/day")
	if today.Date != "2025-12-30" || today.Reason != "holiday" {
		t.Fatalf("default day: %+v", today)
	}
}

func TestCalendarSessionsRange(t *testing.T) {
	s := serverWithHolidays(t, "2025-12-30\n2026-01-01\n")
	h := s.Handler()

	rec := do(t, h, http.MethodGet, "/api/v1/calendar/sessions?from=2025-12-27&to=2026-01-02")
	if rec.Code != http.StatusOK {
		t.Fatalf("sessions: %d %s", rec.Code, rec.Body.String())
	}
	var out calendarSessionsBody
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Exchange != "NSE" || out.From != "2025-12-27" || out.To != "2026-01-02" || out.Count != 3 || len(out.Sessions) != 3 {
		t.Fatalf("sessions meta: %+v", out)
	}
	dates := []string{out.Sessions[0].Date, out.Sessions[1].Date, out.Sessions[2].Date}
	if dates[0] != "2025-12-29" || dates[1] != "2025-12-31" || dates[2] != "2026-01-02" {
		t.Fatalf("session dates = %v", dates)
	}
	if out.Sessions[0].OpenIST != "09:15" || out.Sessions[0].CloseIST != "15:30" || out.Sessions[0].Weekday != "Mon" {
		t.Fatalf("session hours: %+v", out.Sessions[0])
	}
	if len(out.Holidays) != 2 || out.Holidays[0] != "2025-12-30" || out.Holidays[1] != "2026-01-01" {
		t.Fatalf("holidays = %v", out.Holidays)
	}

	// Defaults: from = today IST, to = from + 30 days.
	s.now = func() time.Time { return time.Date(2025, 12, 29, 10, 0, 0, 0, bars.IST) }
	rec = do(t, h, http.MethodGet, "/api/v1/calendar/sessions")
	if rec.Code != http.StatusOK {
		t.Fatalf("default sessions: %d %s", rec.Code, rec.Body.String())
	}
	var def calendarSessionsBody
	if err := json.Unmarshal(rec.Body.Bytes(), &def); err != nil {
		t.Fatal(err)
	}
	if def.From != "2025-12-29" || def.To != "2026-01-28" {
		t.Fatalf("default range: %s → %s", def.From, def.To)
	}
	if def.Count < 15 || def.Count > 23 {
		t.Fatalf("default count = %d", def.Count)
	}
}

func TestCalendarErrorsAndMethods(t *testing.T) {
	s := serverWithHolidays(t, "")
	h := s.Handler()

	badPaths := []string{
		"/api/v1/calendar/day?date=29-12-2025",
		"/api/v1/calendar/day?date=2025-12-29&exchange=MCX",
		"/api/v1/calendar/sessions?from=bad",
		"/api/v1/calendar/sessions?from=2025-12-29&to=bad",
		"/api/v1/calendar/sessions?from=2026-01-02&to=2025-12-29",
		"/api/v1/calendar/sessions?from=2025-01-01&to=2026-06-01",
		"/api/v1/calendar/sessions?from=2025-12-29&exchange=mcx",
	}
	for _, p := range badPaths {
		if rec := do(t, h, http.MethodGet, p); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d body = %s (want 400)", p, rec.Code, rec.Body.String())
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/calendar/day", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST calendar day: %d, want 405", rec.Code)
	}
}
