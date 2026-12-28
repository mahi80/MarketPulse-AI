package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/marketcal"
)

const calendarNote = "NSE and BSE equity/F&O regular sessions share the 09:15-15:30 IST window (pre-open 09:00-09:15); holidays come from DATA_DIR/holidays.txt; special sessions and partial sessions are not modelled."

func parseExchange(raw string) (string, bool) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return marketcal.ExchangeNSE, true
	}
	if s == marketcal.ExchangeNSE || s == marketcal.ExchangeBSE {
		return s, true
	}
	return "", false
}

func (s *Server) todayIST() time.Time {
	d := s.now().In(bars.IST)
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, bars.IST)
}

type calendarDayResponse struct {
	Exchange string `json:"exchange"`
	marketcal.Day
	Note string `json:"note"`
}

// handleCalendarDay reports whether ?date=YYYY-MM-DD (default today IST) is a
// trading session, with the nearest sessions before and after it.
func (s *Server) handleCalendarDay(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	exchange, ok := parseExchange(q.Get("exchange"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("exchange: unknown %q (want NSE or BSE)", q.Get("exchange"))})
		return
	}
	day := s.todayIST()
	if raw := q.Get("date"); raw != "" {
		d, err := marketcal.ParseDate(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		day = d
	}
	writeJSON(w, http.StatusOK, calendarDayResponse{
		Exchange: exchange,
		Day:      s.calendar.Status(day),
		Note:     calendarNote,
	})
}

// handleCalendarSessions lists sessions between ?from= and ?to= (inclusive).
// Defaults: from = today IST, to = from + 30 days. Ranges are capped at
// marketcal.MaxRangeDays.
func (s *Server) handleCalendarSessions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	exchange, ok := parseExchange(q.Get("exchange"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("exchange: unknown %q (want NSE or BSE)", q.Get("exchange"))})
		return
	}
	from := s.todayIST()
	if raw := q.Get("from"); raw != "" {
		d, err := marketcal.ParseDate(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("from: %v", err)})
			return
		}
		from = d
	}
	to := from.AddDate(0, 0, 30)
	if raw := q.Get("to"); raw != "" {
		d, err := marketcal.ParseDate(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("to: %v", err)})
			return
		}
		to = d
	}
	if to.Before(from) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "to must be on or after from"})
		return
	}
	if to.After(from.AddDate(0, 0, marketcal.MaxRangeDays)) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("range too large (max %d days)", marketcal.MaxRangeDays)})
		return
	}
	sessions, holidays := s.calendar.Range(from, to)
	writeJSON(w, http.StatusOK, map[string]any{
		"exchange": exchange,
		"from":     from.Format("2006-01-02"),
		"to":       to.Format("2006-01-02"),
		"count":    len(sessions),
		"sessions": sessions,
		"holidays": holidays,
		"note":     calendarNote,
	})
}
