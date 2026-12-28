package marketcal

import (
	"strings"
	"testing"
	"time"
)

func mustDate(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := ParseDate(s)
	if err != nil {
		t.Fatalf("ParseDate(%q): %v", s, err)
	}
	return d
}

func TestStatusSessionHolidayWeekend(t *testing.T) {
	cal := New(map[string]bool{"2025-12-30": true})

	// Monday session, with Tuesday a holiday.
	mon := cal.Status(mustDate(t, "2025-12-29"))
	if !mon.IsSession || mon.Reason != ReasonSession || mon.Weekday != "Mon" {
		t.Fatalf("monday: %+v", mon)
	}
	if mon.OpenIST != "09:15" || mon.CloseIST != "15:30" || mon.PreOpenIST != "09:00" {
		t.Fatalf("monday hours: %+v", mon)
	}
	if mon.PrevSession != "2025-12-26" || mon.NextSession != "2025-12-31" {
		t.Fatalf("monday neighbours (must skip weekend + holiday): prev=%s next=%s", mon.PrevSession, mon.NextSession)
	}

	hol := cal.Status(mustDate(t, "2025-12-30"))
	if hol.IsSession || hol.Reason != ReasonHoliday || hol.Weekday != "Tue" {
		t.Fatalf("holiday: %+v", hol)
	}
	if hol.OpenIST != "" || hol.CloseIST != "" || hol.PreOpenIST != "" {
		t.Fatalf("holiday must not carry session hours: %+v", hol)
	}
	if hol.PrevSession != "2025-12-29" || hol.NextSession != "2025-12-31" {
		t.Fatalf("holiday neighbours: %+v", hol)
	}

	sun := cal.Status(mustDate(t, "2025-12-28"))
	if sun.IsSession || sun.Reason != ReasonWeekend || sun.Weekday != "Sun" {
		t.Fatalf("sunday: %+v", sun)
	}
	if sun.PrevSession != "2025-12-26" || sun.NextSession != "2025-12-29" {
		t.Fatalf("sunday neighbours: %+v", sun)
	}

	if !cal.IsSession(mustDate(t, "2025-12-29")) || cal.IsSession(mustDate(t, "2025-12-30")) || cal.IsSession(mustDate(t, "2025-12-28")) {
		t.Fatalf("IsSession mismatch")
	}
}

func TestRangeSkipsWeekendsAndHolidays(t *testing.T) {
	// 2025-12-28 is a Sunday; listing it as a holiday must not double-count it.
	cal := New(map[string]bool{"2025-12-30": true, "2026-01-01": true, "2025-12-28": true})
	sessions, holidays := cal.Range(mustDate(t, "2025-12-26"), mustDate(t, "2026-01-02"))
	gotDates := make([]string, 0, len(sessions))
	for _, s := range sessions {
		gotDates = append(gotDates, s.Date)
		if s.OpenIST != "09:15" || s.CloseIST != "15:30" || s.PreOpenIST != "09:00" {
			t.Fatalf("session hours: %+v", s)
		}
	}
	if strings.Join(gotDates, ",") != "2025-12-26,2025-12-29,2025-12-31,2026-01-02" {
		t.Fatalf("sessions = %v", gotDates)
	}
	if sessions[0].Weekday != "Fri" || sessions[1].Weekday != "Mon" {
		t.Fatalf("weekday labels: %+v", sessions)
	}
	if strings.Join(holidays, ",") != "2025-12-30,2026-01-01" {
		t.Fatalf("holidays = %v", holidays)
	}

	// Single weekend day yields non-nil empty slices.
	sat, hol := cal.Range(mustDate(t, "2025-12-27"), mustDate(t, "2025-12-27"))
	if sat == nil || hol == nil || len(sat) != 0 || len(hol) != 0 {
		t.Fatalf("weekend-only range: sessions=%v holidays=%v", sat, hol)
	}
}

func TestSeekAcrossHolidayClusterAndBound(t *testing.T) {
	cal := New(map[string]bool{
		"2025-12-30": true, "2025-12-31": true, "2026-01-01": true, "2026-01-02": true,
	})
	next, ok := cal.NextSession(mustDate(t, "2025-12-29"))
	if !ok || next.Format("2006-01-02") != "2026-01-05" {
		t.Fatalf("next across cluster: %v %v", next, ok)
	}
	prev, ok := cal.PrevSession(mustDate(t, "2026-01-05"))
	if !ok || prev.Format("2006-01-02") != "2025-12-29" {
		t.Fatalf("prev across cluster: %v %v", prev, ok)
	}
	if _, ok := cal.NextSession(mustDate(t, "2026-01-05")); !ok {
		t.Fatalf("expected a next session after 2026-01-05")
	}

	// A calendar with every date blocked returns no neighbours instead of looping.
	blocked := map[string]bool{}
	cur := time.Date(2024, 1, 1, 0, 0, 0, 0, IST)
	for i := 0; i < 1200; i++ {
		blocked[cur.Format("2006-01-02")] = true
		cur = cur.AddDate(0, 0, 1)
	}
	d := New(blocked).Status(mustDate(t, "2025-12-29"))
	if d.IsSession || d.PrevSession != "" || d.NextSession != "" {
		t.Fatalf("fully blocked calendar: %+v", d)
	}
}

func TestParseDate(t *testing.T) {
	d, err := ParseDate("2025-12-29")
	if err != nil || d.Format("2006-01-02") != "2025-12-29" || d.Hour() != 0 || d.Location() != IST {
		t.Fatalf("ParseDate: %v %v", d, err)
	}
	for _, bad := range []string{"29-12-2025", "2025-12-29T10:00:00", "2025-02-30", "today"} {
		if _, err := ParseDate(bad); err == nil || !strings.Contains(err.Error(), "invalid date") {
			t.Errorf("ParseDate(%q) err = %v", bad, err)
		}
	}
}

func TestProfilesAndParseHHMM(t *testing.T) {
	eq := ProfileFor(CategoryEquity)
	if eq.PreOpenIST != "09:00" || eq.OpenIST != "09:15" || eq.CloseIST != "15:30" {
		t.Fatalf("equity profile: %+v", eq)
	}
	nonAgri := ProfileFor(CategoryMcxNonAgri)
	if nonAgri.PreOpenIST != "08:45" || nonAgri.OpenIST != "09:00" || nonAgri.CloseIST != "23:30" {
		t.Fatalf("mcx non-agri profile: %+v", nonAgri)
	}
	agri := ProfileFor(CategoryMcxAgri)
	if agri.PreOpenIST != "08:45" || agri.OpenIST != "09:00" || agri.CloseIST != "17:00" {
		t.Fatalf("mcx agri profile: %+v", agri)
	}
	// Unknown categories fall back to the equity profile.
	if got := ProfileFor(Category("bogus")); got != eq {
		t.Fatalf("fallback profile: %+v", got)
	}
	// QueryValue echoes the ?category= values; equity has none.
	if CategoryEquity.QueryValue() != "" || CategoryMcxNonAgri.QueryValue() != "non_agri" || CategoryMcxAgri.QueryValue() != "agri" {
		t.Fatalf("QueryValue: %q %q %q", CategoryEquity.QueryValue(), CategoryMcxNonAgri.QueryValue(), CategoryMcxAgri.QueryValue())
	}

	h, m, err := ParseHHMM("23:30")
	if err != nil || h != 23 || m != 30 {
		t.Fatalf("ParseHHMM(23:30) = %d,%d,%v", h, m, err)
	}
	for _, bad := range []string{"9", "24:00", "12:60", "ab:cd", "09:15:00", "-1:00"} {
		if _, _, err := ParseHHMM(bad); err == nil {
			t.Errorf("ParseHHMM(%q) expected error", bad)
		}
	}
}

func TestSessionClosePerCategory(t *testing.T) {
	day := mustDate(t, "2025-12-29")
	cases := []struct {
		cat  Category
		want string
	}{
		{CategoryEquity, "2025-12-29T15:30:00+05:30"},
		{CategoryMcxNonAgri, "2025-12-29T23:30:00+05:30"},
		{CategoryMcxAgri, "2025-12-29T17:00:00+05:30"},
	}
	for _, tc := range cases {
		got := SessionClose(tc.cat, day)
		if got.Format(time.RFC3339) != tc.want || got.Location() != IST {
			t.Errorf("SessionClose(%s) = %s, want %s", tc.cat, got.Format(time.RFC3339), tc.want)
		}
	}
	// A timestamp later on the same IST day resolves to that day's close.
	late := time.Date(2025, 12, 29, 21, 0, 0, 0, IST)
	if got := SessionClose(CategoryMcxNonAgri, late); got.Format(time.RFC3339) != "2025-12-29T23:30:00+05:30" {
		t.Errorf("SessionClose(late) = %s", got.Format(time.RFC3339))
	}
}

func TestStatusForAndRangeForMCX(t *testing.T) {
	cal := New(map[string]bool{"2025-12-30": true})

	nonAgri := cal.StatusFor(CategoryMcxNonAgri, mustDate(t, "2025-12-29"))
	if !nonAgri.IsSession || nonAgri.PreOpenIST != "08:45" || nonAgri.OpenIST != "09:00" || nonAgri.CloseIST != "23:30" {
		t.Fatalf("mcx non-agri status: %+v", nonAgri)
	}
	agri := cal.StatusFor(CategoryMcxAgri, mustDate(t, "2025-12-29"))
	if !agri.IsSession || agri.PreOpenIST != "08:45" || agri.OpenIST != "09:00" || agri.CloseIST != "17:00" {
		t.Fatalf("mcx agri status: %+v", agri)
	}
	// Session dates and neighbours are shared with the equity calendar.
	eq := cal.Status(mustDate(t, "2025-12-29"))
	if agri.Date != eq.Date || agri.PrevSession != eq.PrevSession || agri.NextSession != eq.NextSession {
		t.Fatalf("agri vs equity dates: %+v vs %+v", agri, eq)
	}
	hol := cal.StatusFor(CategoryMcxAgri, mustDate(t, "2025-12-30"))
	if hol.IsSession || hol.Reason != ReasonHoliday || hol.CloseIST != "" {
		t.Fatalf("mcx holiday status: %+v", hol)
	}

	sessions, holidays := cal.RangeFor(CategoryMcxAgri, mustDate(t, "2025-12-27"), mustDate(t, "2026-01-02"))
	var dates []string
	for _, s := range sessions {
		dates = append(dates, s.Date)
		if s.PreOpenIST != "08:45" || s.OpenIST != "09:00" || s.CloseIST != "17:00" {
			t.Fatalf("mcx agri session hours: %+v", s)
		}
	}
	if strings.Join(dates, ",") != "2025-12-29,2025-12-31,2026-01-01,2026-01-02" {
		t.Fatalf("mcx agri sessions = %v", dates)
	}
	if strings.Join(holidays, ",") != "2025-12-30" {
		t.Fatalf("mcx agri holidays = %v", holidays)
	}
}
