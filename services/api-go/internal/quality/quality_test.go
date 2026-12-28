package quality

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

// mkBars builds count gentle rising bars starting at date HH:MM IST with a
// fixed step in minutes.
func mkBars(date string, hour, minute, count, stepMin int, base float64) []engine.Bar {
	t0, err := time.ParseInLocation("2006-01-02 15:04", fmt.Sprintf("%s %02d:%02d", date, hour, minute), bars.IST)
	if err != nil {
		panic(err)
	}
	out := make([]engine.Bar, 0, count)
	price := base
	for i := 0; i < count; i++ {
		ts := t0.Add(time.Duration(i*stepMin) * time.Minute).Unix()
		open := price
		closeP := price + 0.25
		out = append(out, engine.Bar{
			Ts: ts, Open: open, High: closeP + 0.5, Low: open - 0.5, Close: closeP, Volume: 1000,
		})
		price = closeP
	}
	return out
}

func concat(parts ...[]engine.Bar) []engine.Bar {
	var out []engine.Bar
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func checkByID(t *testing.T, rep Report, id string) Check {
	t.Helper()
	for _, c := range rep.Checks {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("check %q missing from report: %+v", id, rep.Checks)
	return Check{}
}

func TestEvaluateCleanTwoDaySeriesIsOK(t *testing.T) {
	b := concat(
		mkBars("2025-12-29", 9, 15, 5, 5, 100),
		mkBars("2025-12-30", 9, 15, 5, 5, 102),
	)
	last := b[len(b)-1].Ts
	rep := Evaluate("NIFTY", b, Options{Now: time.Unix(last+3600, 0)})

	if rep.Status != StatusOK {
		t.Fatalf("status = %q, want ok (checks %+v)", rep.Status, rep.Checks)
	}
	if rep.Bars != 10 || rep.IntervalSeconds != 300 {
		t.Fatalf("bars=%d interval=%d", rep.Bars, rep.IntervalSeconds)
	}
	if len(rep.IntradayGaps) != 0 || rep.MissingSlots != 0 {
		t.Fatalf("unexpected gaps: %+v", rep.IntradayGaps)
	}
	if rep.MissingSessionsCount != 0 {
		t.Fatalf("unexpected missing sessions: %+v", rep.MissingSessions)
	}
	if rep.Stale || math.Abs(rep.StaleHours-1) > 1e-9 {
		t.Fatalf("staleness wrong: stale=%v hours=%v", rep.Stale, rep.StaleHours)
	}
	if rep.FirstTimeIST != "2025-12-29 09:15:00" || rep.LastTimeIST != "2025-12-30 09:35:00" {
		t.Fatalf("ist range = %q -> %q", rep.FirstTimeIST, rep.LastTimeIST)
	}
	if c := checkByID(t, rep, "cadence"); c.Status != CheckPass || !strings.Contains(c.Summary, "300s (5m)") {
		t.Fatalf("cadence check: %+v", c)
	}
	if rep.ZeroVolumeBars != 0 || rep.FlatBars != 0 || len(rep.Outliers) != 0 {
		t.Fatalf("unexpected shape counts: %+v", rep)
	}
	sum := Summarize(rep)
	if sum.Status != StatusOK || sum.Warnings != 0 || sum.Bars != 10 {
		t.Fatalf("summary wrong: %+v", sum)
	}
}

func TestEvaluateDetectsIntradayGap(t *testing.T) {
	b := mkBars("2025-12-29", 9, 15, 5, 5, 100)
	// Drop the 09:30 bar (index 3): 09:25 -> 09:35 is 10 minutes (2 slots).
	b = append(b[:3], b[4:]...)
	last := b[len(b)-1].Ts
	rep := Evaluate("NIFTY", b, Options{Now: time.Unix(last+60, 0)})

	if rep.IntervalSeconds != 300 {
		t.Fatalf("interval = %d, want 300", rep.IntervalSeconds)
	}
	if len(rep.IntradayGaps) != 1 || rep.MissingSlots != 1 {
		t.Fatalf("gaps = %+v slots=%d", rep.IntradayGaps, rep.MissingSlots)
	}
	g := rep.IntradayGaps[0]
	if g.AfterTimeIST != "2025-12-29 09:25:00" || g.BeforeTimeIST != "2025-12-29 09:35:00" || g.MissingSlots != 1 {
		t.Fatalf("gap = %+v", g)
	}
	if rep.Status != StatusWarn {
		t.Fatalf("status = %q, want warn", rep.Status)
	}
	c := checkByID(t, rep, "intraday_gaps")
	if c.Status != CheckWarn || !strings.Contains(c.Summary, "1 missing bar slot(s) across 1 intraday gap(s)") {
		t.Fatalf("gap check: %+v", c)
	}
	if sum := Summarize(rep); sum.IntradayGaps != 1 || sum.MissingSlots != 1 || sum.Warnings == 0 {
		t.Fatalf("summary: %+v", sum)
	}
}

func TestEvaluateMissingSessionsRespectsHolidays(t *testing.T) {
	// Mon 2025-12-29 and Fri 2026-01-02 with bars: Tue 30, Wed 31, Thu Jan 1 are absent.
	b := concat(
		mkBars("2025-12-29", 9, 15, 2, 5, 100),
		mkBars("2026-01-02", 9, 15, 2, 5, 101),
	)
	last := b[len(b)-1].Ts
	now := time.Unix(last+60, 0)

	rep := Evaluate("NIFTY", b, Options{Now: now})
	if rep.MissingSessionsCount != 3 {
		t.Fatalf("missing sessions = %d (%+v), want 3", rep.MissingSessionsCount, rep.MissingSessions)
	}
	gotDates := []string{}
	for _, ms := range rep.MissingSessions {
		gotDates = append(gotDates, ms.Date)
	}
	want := "2025-12-30,2025-12-31,2026-01-01"
	if strings.Join(gotDates, ",") != want {
		t.Fatalf("missing dates = %v, want %s", gotDates, want)
	}
	if c := checkByID(t, rep, "missing_sessions"); c.Status != CheckWarn || !strings.Contains(c.Summary, "first: 2025-12-30") {
		t.Fatalf("missing sessions check: %+v", c)
	}

	// Marking Jan 1 as a holiday removes it from the missing list.
	rep2 := Evaluate("NIFTY", b, Options{Now: now, Holidays: map[string]bool{"2026-01-01": true}})
	if rep2.MissingSessionsCount != 2 {
		t.Fatalf("with holiday: missing = %d (%+v), want 2", rep2.MissingSessionsCount, rep2.MissingSessions)
	}
}

func TestEvaluateStalenessWarnsAndSummarizes(t *testing.T) {
	b := mkBars("2025-12-29", 9, 15, 5, 5, 100)
	last := b[len(b)-1].Ts
	rep := Evaluate("NIFTY", b, Options{Now: time.Unix(last+48*3600, 0)})
	if !rep.Stale || math.Abs(rep.StaleHours-48) > 1e-9 {
		t.Fatalf("stale=%v hours=%v", rep.Stale, rep.StaleHours)
	}
	if rep.Status != StatusWarn {
		t.Fatalf("status = %q, want warn", rep.Status)
	}
	c := checkByID(t, rep, "staleness")
	if c.Status != CheckWarn || !strings.Contains(c.Summary, "48.0h old") {
		t.Fatalf("staleness check: %+v", c)
	}
	sum := Summarize(rep)
	if !sum.Stale || sum.Warnings != 1 || sum.Status != StatusWarn {
		t.Fatalf("summary: %+v", sum)
	}
}

func TestEvaluateOutliersAndShapeCounts(t *testing.T) {
	b := mkBars("2025-12-29", 9, 15, 8, 5, 100)
	// Explicit closes: gentle drift, a +19.4% jump at index 3, then calm again.
	closes := []float64{100, 100.1, 100.2, 120, 119.9, 120, 120.1, 120.2}
	for i := range b {
		open := closes[i] - 0.1
		if i > 0 {
			open = closes[i-1]
		}
		closeP := closes[i]
		hi := math.Max(open, closeP) + 0.2
		lo := math.Min(open, closeP) - 0.2
		b[i] = engine.Bar{Ts: b[i].Ts, Open: open, High: hi, Low: lo, Close: closeP, Volume: 1000}
	}
	// Index 0 becomes a zero-volume flat bar; index 1 starts from its close.
	b[0].Volume = 0
	b[0].Open, b[0].High, b[0].Low, b[0].Close = 100, 100, 100, 100
	b[1].Open = 100

	last := b[len(b)-1].Ts
	rep := Evaluate("NIFTY", b, Options{Now: time.Unix(last+60, 0)})

	if rep.ZeroVolumeBars != 1 {
		t.Fatalf("zero volume bars = %d, want 1", rep.ZeroVolumeBars)
	}
	if rep.FlatBars != 1 {
		t.Fatalf("flat bars = %d, want 1", rep.FlatBars)
	}
	if len(rep.Outliers) != 1 {
		t.Fatalf("outliers = %+v, want 1", rep.Outliers)
	}
	o := rep.Outliers[0]
	wantRet := (120.0 - 100.2) / 100.2 * 100
	if math.Abs(o.ReturnPct-wantRet) > 1e-6 || o.PrevClose != 100.2 || o.Close != 120 {
		t.Fatalf("outlier = %+v, want return %.4f", o, wantRet)
	}
	if c := checkByID(t, rep, "outliers"); c.Status != CheckWarn {
		t.Fatalf("outliers check: %+v", c)
	}
	if c := checkByID(t, rep, "zero_volume"); c.Status != CheckInfo {
		t.Fatalf("zero_volume check: %+v", c)
	}
	if c := checkByID(t, rep, "flat_bars"); c.Status != CheckInfo {
		t.Fatalf("flat_bars check: %+v", c)
	}
	if rep.Status != StatusWarn {
		t.Fatalf("status = %q, want warn (outlier only)", rep.Status)
	}
	sum := Summarize(rep)
	if sum.Outliers != 1 || sum.Warnings != 1 || sum.FlatBars != 1 {
		t.Fatalf("summary: %+v", sum)
	}
}

func TestEvaluateShortSeriesStillFlagsJump(t *testing.T) {
	// Only two returns: the +30% jump must not inflate the scale estimate and
	// mask itself.
	b := mkBars("2025-12-29", 9, 15, 3, 5, 100)
	b[0] = engine.Bar{Ts: b[0].Ts, Open: 100, High: 100, Low: 100, Close: 100, Volume: 0}
	b[1] = engine.Bar{Ts: b[1].Ts, Open: 100, High: 131, Low: 100, Close: 130, Volume: 500}
	b[2] = engine.Bar{Ts: b[2].Ts, Open: 130, High: 131, Low: 129, Close: 130.5, Volume: 600}
	last := b[len(b)-1].Ts
	rep := Evaluate("OUT", b, Options{Now: time.Unix(last+60, 0)})
	if len(rep.Outliers) != 1 {
		t.Fatalf("outliers = %+v, want exactly 1", rep.Outliers)
	}
	o := rep.Outliers[0]
	if math.Abs(o.ReturnPct-30) > 1e-9 || o.PrevClose != 100 || o.Close != 130 {
		t.Fatalf("outlier = %+v", o)
	}
	if rep.FlatBars != 1 || rep.ZeroVolumeBars != 1 {
		t.Fatalf("flat=%d zeroVol=%d, want 1/1", rep.FlatBars, rep.ZeroVolumeBars)
	}
}

func TestEvaluateInfoChecksDoNotWarn(t *testing.T) {
	b := mkBars("2025-12-29", 9, 15, 4, 15, 100)
	b[1].Volume = 0
	b[2].Open, b[2].High, b[2].Low, b[2].Close = 100.5, 100.5, 100.5, 100.5
	// keep bar 3 open continuous with the flat close
	b[3].Open = 100.5
	last := b[len(b)-1].Ts
	rep := Evaluate("NIFTY", b, Options{Now: time.Unix(last+60, 0)})
	if rep.Status != StatusOK {
		t.Fatalf("status = %q, want ok (info checks must not warn): %+v", rep.Status, rep.Checks)
	}
	if sum := Summarize(rep); sum.Warnings != 0 || sum.Status != StatusOK {
		t.Fatalf("summary: %+v", sum)
	}
}

func TestEvaluateDailySeriesUsesSessionCadence(t *testing.T) {
	b := concat(
		mkBars("2025-12-29", 10, 0, 1, 1, 100),
		mkBars("2025-12-30", 10, 0, 1, 1, 101),
		mkBars("2025-12-31", 10, 0, 1, 1, 102),
	)
	last := b[len(b)-1].Ts
	rep := Evaluate("NIFTY", b, Options{Now: time.Unix(last+60, 0)})
	if rep.IntervalSeconds != 86400 {
		t.Fatalf("interval = %d, want 86400", rep.IntervalSeconds)
	}
	c := checkByID(t, rep, "cadence")
	if c.Status != CheckInfo || !strings.Contains(c.Summary, "one bar per session") {
		t.Fatalf("cadence check: %+v", c)
	}
	if rep.Status != StatusOK || rep.MissingSessionsCount != 0 {
		t.Fatalf("daily series should be ok with no missing sessions: %+v", rep)
	}
}

func TestEvaluateEmptyAndSingleBar(t *testing.T) {
	rep := Evaluate("EMPTY", nil, Options{Now: time.Unix(1767000000, 0)})
	if rep.Bars != 0 || rep.Status != StatusWarn || len(rep.Checks) != 1 || rep.Checks[0].ID != "series" {
		t.Fatalf("empty report: %+v", rep)
	}
	if rep.IntradayGaps == nil || rep.MissingSessions == nil || rep.Outliers == nil {
		t.Fatalf("slices must be non-nil for JSON: %+v", rep)
	}

	one := mkBars("2025-12-29", 9, 15, 1, 5, 100)
	last := one[0].Ts
	rep1 := Evaluate("ONE", one, Options{Now: time.Unix(last+60, 0)})
	if rep1.Status != StatusWarn {
		t.Fatalf("single bar status = %q, want warn", rep1.Status)
	}
	if c := checkByID(t, rep1, "series"); c.Status != CheckWarn || !strings.Contains(c.Summary, "not enough history") {
		t.Fatalf("series check: %+v", c)
	}
	if c := checkByID(t, rep1, "cadence"); c.Status != CheckInfo {
		t.Fatalf("cadence check: %+v", c)
	}
}

func TestLoadHolidays(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "holidays.txt")
	content := "# NSE holidays\n\n2026-01-26\n  2026-03-04  \n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := LoadHolidays(path)
	if err != nil {
		t.Fatalf("LoadHolidays: %v", err)
	}
	if len(h) != 2 || !h["2026-01-26"] || !h["2026-03-04"] {
		t.Fatalf("holidays = %v", h)
	}

	bad := filepath.Join(dir, "bad.txt")
	if err := os.WriteFile(bad, []byte("2026-01-26\n01-02-2026\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadHolidays(bad); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("bad file err = %v", err)
	}

	if h, err := LoadHolidays(filepath.Join(dir, "missing.txt")); err != nil || h != nil {
		t.Fatalf("missing file: %v %v", h, err)
	}
	if h, err := LoadHolidays(""); err != nil || h != nil {
		t.Fatalf("empty path: %v %v", h, err)
	}
}
