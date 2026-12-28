// Package quality profiles stored OHLCV bar series and surfaces data-quality
// issues deterministically: intraday cadence gaps, missing weekday sessions,
// zero-volume and flat bars, out-of-character price jumps and staleness.
// It never mutates data; callers decide what to do with warnings.
package quality

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

const (
	StatusOK    = "ok"
	StatusWarn  = "warn"
	StatusError = "error"

	CheckPass = "pass"
	CheckInfo = "info"
	CheckWarn = "warn"

	defaultStaleAfter  = 24 * time.Hour
	maxMissingListLen  = 100
	outlierFloorReturn = 0.10 // 10% close-to-close move is always flagged
	outlierMadMultiple = 10.0
)

// Options configures Evaluate.
type Options struct {
	// Holidays maps IST dates ("2006-01-02") that are exchange holidays (no session).
	Holidays map[string]bool
	// Now is the reference time for staleness; zero means time.Now().
	Now time.Time
	// StaleAfter is the age of the last bar beyond which the series is stale.
	// Zero means 24h.
	StaleAfter time.Duration
}

type Gap struct {
	AfterTs       int64  `json:"after_ts"`
	BeforeTs      int64  `json:"before_ts"`
	AfterTimeIST  string `json:"after_time_ist"`
	BeforeTimeIST string `json:"before_time_ist"`
	MissingSlots  int    `json:"missing_slots"`
}

type MissingSession struct {
	Date string `json:"date"`
}

type Outlier struct {
	Ts        int64   `json:"ts"`
	TimeIST   string  `json:"time_ist"`
	PrevClose float64 `json:"prev_close"`
	Close     float64 `json:"close"`
	ReturnPct float64 `json:"return_pct"`
}

type Check struct {
	ID      string `json:"id"`
	Status  string `json:"status"` // pass | info | warn
	Summary string `json:"summary"`
}

type Report struct {
	Symbol               string           `json:"symbol"`
	EvaluatedAt          string           `json:"evaluated_at"`
	Bars                 int              `json:"bars"`
	FirstTs              int64            `json:"first_ts"`
	LastTs               int64            `json:"last_ts"`
	FirstTimeIST         string           `json:"first_time_ist"`
	LastTimeIST          string           `json:"last_time_ist"`
	IntervalSeconds      int64            `json:"interval_seconds"`
	IntradayGaps         []Gap            `json:"intraday_gaps"`
	MissingSlots         int              `json:"missing_slots"`
	MissingSessions      []MissingSession `json:"missing_sessions"`
	MissingSessionsCount int              `json:"missing_sessions_count"`
	ZeroVolumeBars       int              `json:"zero_volume_bars"`
	FlatBars             int              `json:"flat_bars"`
	Outliers             []Outlier        `json:"outliers"`
	Stale                bool             `json:"stale"`
	StaleHours           float64          `json:"stale_hours"`
	Status               string           `json:"status"`
	Checks               []Check          `json:"checks"`
	Assumptions          []string         `json:"assumptions"`
}

// Summary is the compact list-view projection of a Report.
type Summary struct {
	Symbol               string  `json:"symbol"`
	EvaluatedAt          string  `json:"evaluated_at"`
	Bars                 int     `json:"bars"`
	FirstTs              int64   `json:"first_ts"`
	LastTs               int64   `json:"last_ts"`
	IntervalSeconds      int64   `json:"interval_seconds"`
	IntradayGaps         int     `json:"intraday_gaps"`
	MissingSlots         int     `json:"missing_slots"`
	MissingSessionsCount int     `json:"missing_sessions_count"`
	FlatBars             int     `json:"flat_bars"`
	Outliers             int     `json:"outliers"`
	Stale                bool    `json:"stale"`
	StaleHours           float64 `json:"stale_hours"`
	Status               string  `json:"status"`
	Warnings             int     `json:"warnings"`
	Error                string  `json:"error,omitempty"`
}

// Summarize projects a Report to its list view.
func Summarize(r Report) Summary {
	warns := 0
	for _, c := range r.Checks {
		if c.Status == CheckWarn {
			warns++
		}
	}
	return Summary{
		Symbol:               r.Symbol,
		EvaluatedAt:          r.EvaluatedAt,
		Bars:                 r.Bars,
		FirstTs:              r.FirstTs,
		LastTs:               r.LastTs,
		IntervalSeconds:      r.IntervalSeconds,
		IntradayGaps:         len(r.IntradayGaps),
		MissingSlots:         r.MissingSlots,
		MissingSessionsCount: r.MissingSessionsCount,
		FlatBars:             r.FlatBars,
		Outliers:             len(r.Outliers),
		Stale:                r.Stale,
		StaleHours:           r.StaleHours,
		Status:               r.Status,
		Warnings:             warns,
	}
}

func istDate(ts int64) string {
	return time.Unix(ts, 0).In(bars.IST).Format("2006-01-02")
}

func istTime(ts int64) string {
	return time.Unix(ts, 0).In(bars.IST).Format("2006-01-02 15:04:05")
}

func fmtInterval(sec int64) string {
	switch {
	case sec <= 0:
		return "unknown"
	case sec%86400 == 0:
		return fmt.Sprintf("%dd", sec/86400)
	case sec%3600 == 0:
		return fmt.Sprintf("%dh", sec/3600)
	case sec%60 == 0:
		return fmt.Sprintf("%dm", sec/60)
	default:
		return fmt.Sprintf("%ds", sec)
	}
}

func medianInt64(v []int64) int64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]int64(nil), v...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	m := len(s) / 2
	if len(s)%2 == 1 {
		return s[m]
	}
	return (s[m-1] + s[m]) / 2
}

// lowerMedianFloat returns the lower middle value of v (a valid median). Using
// the lower middle keeps the scale estimate robust on short series, where a
// single jump would otherwise drag the average of the two middle returns up and
// mask itself.
func lowerMedianFloat(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return s[(len(s)-1)/2]
}

// Evaluate profiles bars (ascending ts) and returns a deterministic report.
func Evaluate(symbol string, in []engine.Bar, opts Options) Report {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	staleAfter := opts.StaleAfter
	if staleAfter <= 0 {
		staleAfter = defaultStaleAfter
	}

	rep := Report{
		Symbol:          symbol,
		EvaluatedAt:     now.UTC().Format(time.RFC3339),
		Bars:            len(in),
		IntradayGaps:    []Gap{},
		MissingSessions: []MissingSession{},
		Outliers:        []Outlier{},
		Status:          StatusOK,
		Assumptions: []string{
			"Trading sessions are weekdays (Mon-Fri) minus configured exchange holidays; no intraday session hours are imposed.",
			"Intraday gaps are measured against the median same-day bar interval; a gap is any same-day spacing above 1.5x that interval.",
			"Staleness compares the last bar timestamp to the evaluation time; threshold is " + staleAfter.String() + ".",
			"Outliers are close-to-close moves above max(10%, 10x median absolute return).",
		},
	}

	if len(in) == 0 {
		rep.Checks = append(rep.Checks, Check{ID: "series", Status: CheckWarn, Summary: "no bars stored"})
		rep.Status = StatusWarn
		return rep
	}

	n := len(in)
	rep.FirstTs, rep.LastTs = in[0].Ts, in[n-1].Ts
	rep.FirstTimeIST, rep.LastTimeIST = istTime(in[0].Ts), istTime(in[n-1].Ts)

	dates := make([]string, n)
	dayCounts := map[string]int{}
	for i, b := range in {
		d := istDate(b.Ts)
		dates[i] = d
		dayCounts[d]++
	}

	// Cadence: prefer same-day spacings so overnight breaks do not distort it.
	var intraday, allDiffs []int64
	for i := 1; i < n; i++ {
		d := in[i].Ts - in[i-1].Ts
		allDiffs = append(allDiffs, d)
		if dates[i] == dates[i-1] {
			intraday = append(intraday, d)
		}
	}
	hasIntradayCadence := len(intraday) > 0
	if hasIntradayCadence {
		rep.IntervalSeconds = medianInt64(intraday)
	} else {
		rep.IntervalSeconds = medianInt64(allDiffs)
	}

	if hasIntradayCadence && rep.IntervalSeconds > 0 {
		for i := 1; i < n; i++ {
			if dates[i] != dates[i-1] {
				continue
			}
			d := in[i].Ts - in[i-1].Ts
			if d*2 > rep.IntervalSeconds*3 { // spacing > 1.5x interval
				missing := int(math.Round(float64(d)/float64(rep.IntervalSeconds))) - 1
				if missing < 1 {
					missing = 1
				}
				rep.IntradayGaps = append(rep.IntradayGaps, Gap{
					AfterTs:       in[i-1].Ts,
					BeforeTs:      in[i].Ts,
					AfterTimeIST:  istTime(in[i-1].Ts),
					BeforeTimeIST: istTime(in[i].Ts),
					MissingSlots:  missing,
				})
				rep.MissingSlots += missing
			}
		}
	}

	// Missing weekday sessions strictly between the first and last bar dates.
	if n >= 2 && dates[0] != dates[n-1] {
		start, err1 := time.ParseInLocation("2006-01-02", dates[0], bars.IST)
		end, err2 := time.ParseInLocation("2006-01-02", dates[n-1], bars.IST)
		if err1 == nil && err2 == nil {
			for d := start.AddDate(0, 0, 1); d.Before(end); d = d.AddDate(0, 0, 1) {
				wd := d.Weekday()
				if wd == time.Saturday || wd == time.Sunday {
					continue
				}
				ds := d.Format("2006-01-02")
				if opts.Holidays[ds] || dayCounts[ds] > 0 {
					continue
				}
				rep.MissingSessionsCount++
				if len(rep.MissingSessions) < maxMissingListLen {
					rep.MissingSessions = append(rep.MissingSessions, MissingSession{Date: ds})
				}
			}
		}
	}

	// Bar shape counts.
	for _, b := range in {
		if b.Volume <= 0 {
			rep.ZeroVolumeBars++
		}
		if b.High <= b.Low {
			rep.FlatBars++
		}
	}

	// Outliers on close-to-close returns.
	absRets := make([]float64, 0, n)
	for i := 1; i < n; i++ {
		prev := in[i-1].Close
		if prev <= 0 {
			continue
		}
		r := math.Abs((in[i].Close - prev) / prev)
		if r > 0 {
			absRets = append(absRets, r)
		}
	}
	threshold := outlierFloorReturn
	if m := outlierMadMultiple * lowerMedianFloat(absRets); m > threshold {
		threshold = m
	}
	for i := 1; i < n; i++ {
		prev := in[i-1].Close
		if prev <= 0 {
			continue
		}
		r := (in[i].Close - prev) / prev
		if math.Abs(r) > threshold {
			rep.Outliers = append(rep.Outliers, Outlier{
				Ts:        in[i].Ts,
				TimeIST:   istTime(in[i].Ts),
				PrevClose: prev,
				Close:     in[i].Close,
				ReturnPct: r * 100,
			})
		}
	}

	// Staleness.
	age := now.Sub(time.Unix(in[n-1].Ts, 0))
	if age < 0 {
		age = 0
	}
	rep.StaleHours = math.Round(age.Hours()*100) / 100
	rep.Stale = age > staleAfter

	// Checks.
	if n < 2 {
		rep.Checks = append(rep.Checks, Check{
			ID:      "series",
			Status:  CheckWarn,
			Summary: fmt.Sprintf("1 bar at %s IST — not enough history to profile cadence", rep.FirstTimeIST),
		})
	} else {
		rep.Checks = append(rep.Checks, Check{
			ID:      "series",
			Status:  CheckPass,
			Summary: fmt.Sprintf("%d bars from %s to %s IST", n, rep.FirstTimeIST, rep.LastTimeIST),
		})
	}

	if hasIntradayCadence {
		rep.Checks = append(rep.Checks, Check{
			ID:      "cadence",
			Status:  CheckPass,
			Summary: fmt.Sprintf("median same-day bar interval %ds (%s)", rep.IntervalSeconds, fmtInterval(rep.IntervalSeconds)),
		})
	} else {
		rep.Checks = append(rep.Checks, Check{
			ID:      "cadence",
			Status:  CheckInfo,
			Summary: "one bar per session — intraday cadence not evaluated",
		})
	}

	if len(rep.IntradayGaps) > 0 {
		rep.Checks = append(rep.Checks, Check{
			ID:      "intraday_gaps",
			Status:  CheckWarn,
			Summary: fmt.Sprintf("%d missing bar slot(s) across %d intraday gap(s)", rep.MissingSlots, len(rep.IntradayGaps)),
		})
	} else if hasIntradayCadence {
		rep.Checks = append(rep.Checks, Check{ID: "intraday_gaps", Status: CheckPass, Summary: "no intraday gaps detected"})
	}

	if rep.MissingSessionsCount > 0 {
		first := ""
		if len(rep.MissingSessions) > 0 {
			first = rep.MissingSessions[0].Date
		}
		summary := fmt.Sprintf("%d weekday session(s) with no bars between the first and last bar", rep.MissingSessionsCount)
		if first != "" {
			summary += fmt.Sprintf(" (first: %s)", first)
		}
		rep.Checks = append(rep.Checks, Check{ID: "missing_sessions", Status: CheckWarn, Summary: summary})
	} else {
		rep.Checks = append(rep.Checks, Check{ID: "missing_sessions", Status: CheckPass, Summary: "no missing weekday sessions between the first and last bar"})
	}

	if rep.ZeroVolumeBars > 0 {
		rep.Checks = append(rep.Checks, Check{
			ID:      "zero_volume",
			Status:  CheckInfo,
			Summary: fmt.Sprintf("%d bar(s) with zero volume", rep.ZeroVolumeBars),
		})
	} else {
		rep.Checks = append(rep.Checks, Check{ID: "zero_volume", Status: CheckPass, Summary: "no zero-volume bars"})
	}

	if rep.FlatBars > 0 {
		rep.Checks = append(rep.Checks, Check{
			ID:      "flat_bars",
			Status:  CheckInfo,
			Summary: fmt.Sprintf("%d bar(s) with high == low (no range)", rep.FlatBars),
		})
	} else {
		rep.Checks = append(rep.Checks, Check{ID: "flat_bars", Status: CheckPass, Summary: "no flat (high == low) bars"})
	}

	if len(rep.Outliers) > 0 {
		o := rep.Outliers[0]
		summary := fmt.Sprintf("%d close-to-close move(s) above %.1f%% (first: %+.2f%% at %s IST)", len(rep.Outliers), threshold*100, o.ReturnPct, o.TimeIST)
		rep.Checks = append(rep.Checks, Check{ID: "outliers", Status: CheckWarn, Summary: summary})
	} else {
		rep.Checks = append(rep.Checks, Check{ID: "outliers", Status: CheckPass, Summary: fmt.Sprintf("no close-to-close moves above %.1f%%", threshold*100)})
	}

	if rep.Stale {
		rep.Checks = append(rep.Checks, Check{
			ID:      "staleness",
			Status:  CheckWarn,
			Summary: fmt.Sprintf("last bar is %.1fh old (threshold %s)", rep.StaleHours, staleAfter.String()),
		})
	} else {
		rep.Checks = append(rep.Checks, Check{
			ID:      "staleness",
			Status:  CheckPass,
			Summary: fmt.Sprintf("last bar is %.2fh old", rep.StaleHours),
		})
	}

	for _, c := range rep.Checks {
		if c.Status == CheckWarn {
			rep.Status = StatusWarn
			break
		}
	}
	return rep
}

// LoadHolidays reads IST dates ("2006-01-02"), one per line; blank lines and
// lines starting with '#' are ignored. A missing file returns (nil, nil).
func LoadHolidays(path string) (map[string]bool, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("quality: open holidays file: %w", err)
	}
	defer f.Close()

	out := map[string]bool{}
	sc := bufio.NewScanner(f)
	line := 0
	for sc.Scan() {
		line++
		s := strings.TrimSpace(sc.Text())
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		if _, err := time.Parse("2006-01-02", s); err != nil {
			return nil, fmt.Errorf("quality: holidays line %d: invalid date %q (want YYYY-MM-DD)", line, s)
		}
		out[s] = true
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("quality: read holidays file: %w", err)
	}
	return out, nil
}
