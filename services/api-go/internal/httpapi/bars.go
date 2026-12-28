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
// (header optional, see bars.ParseCSV); rows are merged by timestamp. Optional
// provenance query parameters (source, dataset, licence, entitlement, as_of)
// are validated and stored alongside the series; omitted fields keep their
// previously stored value.
func (s *Server) handleBarsImport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	symbol := q.Get("symbol")
	if symbol == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "query parameter 'symbol' is required"})
		return
	}
	metaIn := bars.MetaInput{
		Source:      q.Get("source"),
		Dataset:     q.Get("dataset"),
		Licence:     q.Get("licence"),
		Entitlement: q.Get("entitlement"),
		AsOf:        q.Get("as_of"),
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBarsImportBytes)
	res, err := s.barsFor(r).ImportCSVWithMeta(symbol, r.Body, metaIn)
	if err != nil {
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "CSV body too large"})
		case errors.Is(err, bars.ErrStore):
			s.log.Error("bars_import_failed", "symbol", symbol, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to persist bars or metadata"})
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		}
		return
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "bars_imported",
		Subject: symbol,
		Detail:  fmt.Sprintf("rows=%d inserted=%d updated=%d total=%d source=%s", res.Rows, res.Inserted, res.Updated, res.Total, res.Meta.Source),
	}) {
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleBarsList(w http.ResponseWriter, r *http.Request) {
	list, err := s.barsFor(r).List()
	if err != nil {
		s.log.Error("bars_list_failed", "err", err)
		body := map[string]any{"error": "failed to list stored symbols"}
		if errors.Is(err, bars.ErrCorrupt) {
			body["code"] = "store_corrupt"
		}
		writeJSON(w, http.StatusInternalServerError, body)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"symbols": list})
}

func (s *Server) handleBarsGet(w http.ResponseWriter, r *http.Request) {
	symbol := r.PathValue("symbol")
	data, err := s.barsFor(r).Load(symbol)
	if err != nil {
		switch {
		case errors.Is(err, bars.ErrInvalidSymbol):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		case errors.Is(err, bars.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("symbol %q not found", symbol)})
		case errors.Is(err, bars.ErrCorrupt):
			s.log.Error("bars_get_corrupt", "symbol", symbol, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "stored bars are corrupt", "code": "store_corrupt"})
		default:
			s.log.Error("bars_get_failed", "symbol", symbol, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load bars"})
		}
		return
	}
	meta, err := s.barsFor(r).Meta(symbol)
	if err != nil {
		s.log.Error("bars_meta_failed", "symbol", symbol, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load dataset metadata"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"symbol": symbol, "count": len(data), "bars": data, "meta": meta})
}
