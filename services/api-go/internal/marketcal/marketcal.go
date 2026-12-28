// Package marketcal is the exchange session calendar: regular weekday
// sessions minus configured exchange holidays (from DATA_DIR/holidays.txt).
// NSE and BSE equity/F&O regular sessions share the same 09:15-15:30 IST
// window with a 09:00-09:15 IST pre-open; no special sessions (e.g. Muhurat
// trading) or partial sessions are modelled.
package marketcal

import (
	"fmt"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
)

const (
	ExchangeNSE = "NSE"
	ExchangeBSE = "BSE"

	PreOpenIST = "09:00"
	OpenIST    = "09:15"
	CloseIST   = "15:30"

	// MaxRangeDays bounds a single sessions query.
	MaxRangeDays = 366

	ReasonSession = "session"
	ReasonWeekend = "weekend"
	ReasonHoliday = "holiday"
)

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

// Status describes one calendar date plus the nearest sessions around it.
func (c *Calendar) Status(t time.Time) Day {
	d := istDate(t)
	ok, reason := c.classify(d)
	day := Day{
		Date:      d.Format("2006-01-02"),
		Weekday:   d.Format("Mon"),
		IsSession: ok,
		Reason:    reason,
	}
	if ok {
		day.PreOpenIST = PreOpenIST
		day.OpenIST = OpenIST
		day.CloseIST = CloseIST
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

// Range lists all sessions in [from, to] (inclusive) and the weekday holidays
// skipped inside that range. Callers bound the range size.
func (c *Calendar) Range(from, to time.Time) (sessions []Session, skippedHolidays []string) {
	f := istDate(from)
	t := istDate(to)
	sessions = []Session{}
	skippedHolidays = []string{}
	for d := f; !d.After(t); d = d.AddDate(0, 0, 1) {
		ok, reason := c.classify(d)
		switch {
		case ok:
			sessions = append(sessions, Session{
				Date:       d.Format("2006-01-02"),
				Weekday:    d.Format("Mon"),
				PreOpenIST: PreOpenIST,
				OpenIST:    OpenIST,
				CloseIST:   CloseIST,
			})
		case reason == ReasonHoliday:
			skippedHolidays = append(skippedHolidays, d.Format("2006-01-02"))
		}
	}
	return sessions, skippedHolidays
}
