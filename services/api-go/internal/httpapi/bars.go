package httpapi

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
)

const maxBarsImportBytes = 32 << 20

// handleBarsImport imports CSV bars for ?symbol=NAME. The body is the CSV
// (header optional, see bars.ParseCSV); rows are merged by timestamp.
func (s *Server) handleBarsImport(w http.ResponseWriter, r *http.Request) {
	symbol := r.URL.Query().Get("symbol")
	if symbol == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "query parameter 'symbol' is required"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBarsImportBytes)
	res, err := s.bars.ImportCSV(symbol, r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "CSV body too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	_ = s.audit.Append(audit.Event{
		Actor:   "api",
		Action:  "bars_imported",
		Subject: symbol,
		Detail:  fmt.Sprintf("rows=%d inserted=%d updated=%d total=%d", res.Rows, res.Inserted, res.Updated, res.Total),
	})
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleBarsList(w http.ResponseWriter, r *http.Request) {
	list, err := s.bars.List()
	if err != nil {
		s.log.Error("bars_list_failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list stored symbols"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"symbols": list})
}

func (s *Server) handleBarsGet(w http.ResponseWriter, r *http.Request) {
	symbol := r.PathValue("symbol")
	data, err := s.bars.Load(symbol)
	if err != nil {
		switch {
		case errors.Is(err, bars.ErrInvalidSymbol):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		case errors.Is(err, bars.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("symbol %q not found", symbol)})
		default:
			s.log.Error("bars_get_failed", "symbol", symbol, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load bars"})
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"symbol": symbol, "count": len(data), "bars": data})
}
