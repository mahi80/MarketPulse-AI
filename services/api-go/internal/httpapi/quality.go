package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/quality"
)

// handleQualityList profiles every stored symbol and returns compact summaries.
func (s *Server) handleQualityList(w http.ResponseWriter, r *http.Request) {
	syms, err := s.barsFor(r).List()
	if err != nil {
		s.log.Error("quality_list_failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list stored symbols"})
		return
	}
	opts := quality.Options{Holidays: s.holidays, Now: s.now()}
	evaluatedAt := opts.Now.UTC().Format(time.RFC3339)
	out := make([]quality.Summary, 0, len(syms))
	for _, info := range syms {
		loaded, err := s.barsFor(r).Load(info.Symbol)
		if err != nil {
			sum := quality.Summarize(quality.Report{Symbol: info.Symbol, EvaluatedAt: evaluatedAt, Status: quality.StatusError})
			sum.Error = err.Error()
			out = append(out, sum)
			continue
		}
		out = append(out, quality.Summarize(quality.Evaluate(info.Symbol, loaded, opts)))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"symbols":      out,
		"evaluated_at": evaluatedAt,
	})
}

// handleQualityGet returns the full data-quality report for one stored symbol.
func (s *Server) handleQualityGet(w http.ResponseWriter, r *http.Request) {
	symbol := r.PathValue("symbol")
	loaded, err := s.barsFor(r).Load(symbol)
	if err != nil {
		switch {
		case errors.Is(err, bars.ErrInvalidSymbol):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		case errors.Is(err, bars.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("symbol %q not found in bar store", symbol)})
		default:
			s.log.Error("quality_load_failed", "symbol", symbol, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load bars"})
		}
		return
	}
	rep := quality.Evaluate(symbol, loaded, quality.Options{Holidays: s.holidays, Now: s.now()})
	writeJSON(w, http.StatusOK, rep)
}
