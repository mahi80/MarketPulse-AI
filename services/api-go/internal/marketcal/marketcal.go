// Package marketcal is the exchange session calendar: regular weekday
// sessions minus configured exchange holidays (from DATA_DIR/holidays.txt).
// NSE and BSE equity/F&O regular sessions share the same 09:15-15:30 IST
// window with a 09:00-09:15 IST pre-open. MCX commodity sessions open at
// 09:00 IST and close at 23:30 IST (non-agri: bullion, energy, base metals)
// or 17:00 IST (agri), with a 08:45-08:59 IST pre-open order-cancellation
// window. No special sessions (e.g. Muhurat trading), partial sessions, the
// US-DST winter close shift (23:55) or the 21:00 IST close for
// internationally referenceable agri contracts are modelled.
package marketcal

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
)

const (
	ExchangeNSE = "NSE"
	ExchangeBSE = "BSE"
	ExchangeMCX = "MCX"

	PreOpenIST = "09:00"
	OpenIST    = "09:15"
	CloseIST   = "15:30"

	// MCX commodity session clocks (IST).
	McxPreOpenIST      = "08:45"
	McxOpenIST         = "09:00"
	McxNonAgriCloseIST = "23:30"
	McxAgriCloseIST    = "17:00"

	// MaxRangeDays bounds a single sessions query.
	MaxRangeDays = 366

	ReasonSession = "session"
	ReasonWeekend = "weekend"
	ReasonHoliday = "holiday"
)

// Category identifies the session-hours profile of a market.
type Category string

const (
	// CategoryEquity is the NSE/BSE equity and F&O profile (09:15-15:30, pre-open 09:00).
	CategoryEquity Category = "equity"
	// CategoryMcxNonAgri is MCX bullion/energy/base metals (09:00-23:30, pre-open 08:45).
	CategoryMcxNonAgri Category = "mcx_non_agri"
	// CategoryMcxAgri is MCX agri commodities (09:00-17:00, pre-open 08:45).
	CategoryMcxAgri Category = "mcx_agri"
)

// QueryValue is the ?category= query value echoed for cat ("non_agri" or
// "agri"); the equity profile has no query value and returns "".
func (c Category) QueryValue() string {
	switch c {
	case CategoryMcxNonAgri:
		return "non_agri"
	case CategoryMcxAgri:
		return "agri"
	}
	return ""
}

// Profile holds the daily session clocks (IST, "HH:MM") for a category.
type Profile struct {
	PreOpenIST string
	OpenIST    string
	CloseIST   string
}

// ProfileFor returns the session clocks for cat (unknown values fall back to
// the equity profile).
func ProfileFor(cat Category) Profile {
	switch cat {
	case CategoryMcxNonAgri:
		return Profile{PreOpenIST: McxPreOpenIST, OpenIST: McxOpenIST, CloseIST: McxNonAgriCloseIST}
	case CategoryMcxAgri:
		return Profile{PreOpenIST: McxPreOpenIST, OpenIST: McxOpenIST, CloseIST: McxAgriCloseIST}
	default:
		return Profile{PreOpenIST: PreOpenIST, OpenIST: OpenIST, CloseIST: CloseIST}
	}
}

// ParseHHMM parses an "HH:MM" IST clock string into hour and minute.
func ParseHHMM(s string) (int, int, error) {
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid time %q (want HH:MM)", s)
	}
	h, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, fmt.Errorf("invalid time %q (want HH:MM)", s)
	}
	m, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, fmt.Errorf("invalid time %q (want HH:MM)", s)
	}
	if h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, fmt.Errorf("invalid time %q (want HH:MM)", s)
	}
	return h, m, nil
}

// SessionClose returns the session close instant (IST) on the IST calendar
// date of d for cat.
func SessionClose(cat Category, d time.Time) time.Time {
	h, m, err := ParseHHMM(ProfileFor(cat).CloseIST)
	if err != nil {
		h, m = 15, 30
	}
	ist := d.In(IST)
	return time.Date(ist.Year(), ist.Month(), ist.Day(), h, m, 0, 0, IST)
}

// IST is India Standard Time (fixed +05:30).
var IST = bars.IST

// Session is one regular trading session.
type Session struct {
	Date       string `json:"date"`
	Weekday    string `json:"weekday"`
	PreOpenIST string `json:"pre_open_ist"`
	OpenIST    string `json:"open_ist"`
	CloseIST   string `json:"close_ist"`
}

// Day describes whether one calendar date is a trading session.
type Day struct {
	Date        string `json:"date"`
	Weekday     string `json:"weekday"`
	IsSession   bool   `json:"is_session"`
	Reason      string `json:"reason"` // session | weekend | holiday
	PreOpenIST  string `json:"pre_open_ist,omitempty"`
	OpenIST     string `json:"open_ist,omitempty"`
	CloseIST    string `json:"close_ist,omitempty"`
	PrevSession string `json:"prev_session,omitempty"`
	NextSession string `json:"next_session,omitempty"`
}

// Calendar answers session questions against a fixed holiday set.
type Calendar struct {
	holidays map[string]bool
}

// New builds a Calendar from a holiday set keyed by IST date ("2006-01-02").
// A nil map means no holidays besides weekends.
func New(holidays map[string]bool) *Calendar { return &Calendar{holidays: holidays} }

// ParseDate parses YYYY-MM-DD as IST midnight.
func ParseDate(s string) (time.Time, error) {
	t, err := time.ParseInLocation("2006-01-02", s, IST)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid date %q (want YYYY-MM-DD)", s)
	}
	return t, nil
}

func istDate(t time.Time) time.Time {
	d := t.In(IST)
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, IST)
}

func (c *Calendar) classify(d time.Time) (bool, string) {
	wd := d.In(IST).Weekday()
	if wd == time.Saturday || wd == time.Sunday {
		return false, ReasonWeekend
	}
	if c.holidays[d.In(IST).Format("2006-01-02")] {
		return false, ReasonHoliday
	}
	return true, ReasonSession
}

// IsSession reports whether t falls on an IST trading session date.
func (c *Calendar) IsSession(t time.Time) bool {
	ok, _ := c.classify(istDate(t))
	return ok
}

// Status describes one equity calendar date plus the nearest sessions around it.
func (c *Calendar) Status(t time.Time) Day {
	return c.StatusFor(CategoryEquity, t)
}

// StatusFor describes one calendar date for category cat (session dates are
// shared; the clocks come from the category profile) plus the nearest sessions.
func (c *Calendar) StatusFor(cat Category, t time.Time) Day {
	d := istDate(t)
	ok, reason := c.classify(d)
	day := Day{
		Date:      d.Format("2006-01-02"),
		Weekday:   d.Format("Mon"),
		IsSession: ok,
		Reason:    reason,
	}
	if ok {
		p := ProfileFor(cat)
		day.PreOpenIST = p.PreOpenIST
		day.OpenIST = p.OpenIST
		day.CloseIST = p.CloseIST
	}
	if prev, found := c.seek(d, -1); found {
		day.PrevSession = prev.Format("2006-01-02")
	}
	if next, found := c.seek(d, 1); found {
		day.NextSession = next.Format("2006-01-02")
	}
	return day
}

// seek finds the nearest session strictly before (step=-1) or after (step=1)
// date d. A bounded search of 400 days prevents looping forever on a calendar
// whose holiday file covers an entire year.
func (c *Calendar) seek(d time.Time, step int) (time.Time, bool) {
	cur := d
	for i := 0; i < 400; i++ {
		cur = cur.AddDate(0, 0, step)
		if ok, _ := c.classify(cur); ok {
			return cur, true
		}
	}
	return time.Time{}, false
}

// PrevSession returns the latest session strictly before d.
func (c *Calendar) PrevSession(d time.Time) (time.Time, bool) { return c.seek(istDate(d), -1) }

// NextSession returns the earliest session strictly after d.
func (c *Calendar) NextSession(d time.Time) (time.Time, bool) { return c.seek(istDate(d), 1) }

// Range lists all equity sessions in [from, to] (inclusive) and the weekday
// holidays skipped inside that range. Callers bound the range size.
func (c *Calendar) Range(from, to time.Time) (sessions []Session, skippedHolidays []string) {
	return c.RangeFor(CategoryEquity, from, to)
}

// RangeFor lists all sessions in [from, to] (inclusive) for category cat, with
// the clocks taken from the category profile, and the weekday holidays skipped.
func (c *Calendar) RangeFor(cat Category, from, to time.Time) (sessions []Session, skippedHolidays []string) {
	f := istDate(from)
	t := istDate(to)
	p := ProfileFor(cat)
	sessions = []Session{}
	skippedHolidays = []string{}
	for d := f; !d.After(t); d = d.AddDate(0, 0, 1) {
		ok, reason := c.classify(d)
		switch {
		case ok:
			sessions = append(sessions, Session{
				Date:       d.Format("2006-01-02"),
				Weekday:    d.Format("Mon"),
				PreOpenIST: p.PreOpenIST,
				OpenIST:    p.OpenIST,
				CloseIST:   p.CloseIST,
			})
		case reason == ReasonHoliday:
			skippedHolidays = append(skippedHolidays, d.Format("2006-01-02"))
		}
	}
	return sessions, skippedHolidays
}
