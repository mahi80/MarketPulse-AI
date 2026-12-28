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

const mcxCalendarNote = "MCX commodity sessions run 09:00-23:30 IST (non-agri: bullion, energy, base metals) or 09:00-17:00 IST (agri) with a 08:45-08:59 IST special pre-open window (order cancellation only); holidays come from DATA_DIR/holidays.txt; the separate commodity holiday calendar, the US-DST winter close (23:55) and the 21:00 IST close for internationally referenceable agri contracts are not modelled."

func parseExchange(raw string) (string, bool) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return marketcal.ExchangeNSE, true
	}
	switch s {
	case marketcal.ExchangeNSE, marketcal.ExchangeBSE, marketcal.ExchangeMCX:
		return s, true
	}
	return "", false
}

// parseCategory resolves the session-hours profile from the exchange and the
// optional ?category= query value (MCX only: "non_agri" default or "agri").
func parseCategory(exchange, raw string) (marketcal.Category, error) {
	c := strings.ToLower(strings.TrimSpace(raw))
	if exchange != marketcal.ExchangeMCX {
		if c != "" {
			return "", fmt.Errorf("category: only valid with exchange=MCX")
		}
		return marketcal.CategoryEquity, nil
	}
	switch c {
	case "", "non_agri":
		return marketcal.CategoryMcxNonAgri, nil
	case "agri":
		return marketcal.CategoryMcxAgri, nil
	default:
		return "", fmt.Errorf("category: unknown %q (want non_agri or agri)", raw)
	}
}

func calendarNoteFor(cat marketcal.Category) string {
	if cat == marketcal.CategoryEquity {
		return calendarNote
	}
	return mcxCalendarNote
}

func (s *Server) todayIST() time.Time {
	d := s.now().In(bars.IST)
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, bars.IST)
}

type calendarDayResponse struct {
	Exchange string `json:"exchange"`
	Category string `json:"category,omitempty"`
	marketcal.Day
	Note string `json:"note"`
}

// handleCalendarDay reports whether ?date=YYYY-MM-DD (default today IST) is a
// trading session, with the nearest sessions before and after it.
func (s *Server) handleCalendarDay(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	exchange, ok := parseExchange(q.Get("exchange"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("exchange: unknown %q (want NSE, BSE or MCX)", q.Get("exchange"))})
		return
	}
	cat, err := parseCategory(exchange, q.Get("category"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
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
	resp := calendarDayResponse{
		Exchange: exchange,
		Day:      s.calendar.StatusFor(cat, day),
		Note:     calendarNoteFor(cat),
	}
	if exchange == marketcal.ExchangeMCX {
		resp.Category = cat.QueryValue()
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleCalendarSessions lists sessions between ?from= and ?to= (inclusive).
// Defaults: from = today IST, to = from + 30 days. Ranges are capped at
// marketcal.MaxRangeDays.
func (s *Server) handleCalendarSessions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	exchange, ok := parseExchange(q.Get("exchange"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("exchange: unknown %q (want NSE, BSE or MCX)", q.Get("exchange"))})
		return
	}
	cat, err := parseCategory(exchange, q.Get("category"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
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
	sessions, holidays := s.calendar.RangeFor(cat, from, to)
	out := map[string]any{
		"exchange": exchange,
		"from":     from.Format("2006-01-02"),
		"to":       to.Format("2006-01-02"),
		"count":    len(sessions),
		"sessions": sessions,
		"holidays": holidays,
		"note":     calendarNoteFor(cat),
	}
	if exchange == marketcal.ExchangeMCX {
		out["category"] = cat.QueryValue()
	}
	writeJSON(w, http.StatusOK, out)
}
