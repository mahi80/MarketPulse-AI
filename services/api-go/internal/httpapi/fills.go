package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/fills"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/runs"
)

const (
	maxTradebookBodyBytes = 16 << 20
	maxReconcileBodyBytes = 1 << 20
)

// handleTradebookImport imports a broker tradebook CSV (raw text/csv body).
// Column names are matched against common broker export aliases; optional
// ?source= and ?file_name= labels are stored as provenance.
func (s *Server) handleTradebookImport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	r.Body = http.MaxBytesReader(w, r.Body, maxTradebookBodyBytes)
	imp, err := s.fillsFor(r).ImportCSVWithActor(r.Body, q.Get("source"), q.Get("file_name"), actorFor(r))
	if err != nil {
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "tradebook CSV too large"})
		case errors.Is(err, fills.ErrInvalid):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		default:
			s.log.Error("tradebook_import_failed", "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to persist tradebook import"})
		}
		return
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "tradebook_imported",
		Subject: imp.ImportID,
		Detail: fmt.Sprintf("rows=%d accepted=%d duplicates=%d symbols=%s source=%s",
			imp.Rows, imp.Accepted, imp.Duplicates, strings.Join(imp.Symbols, ","), imp.Source),
	}) {
		return
	}
	writeJSON(w, http.StatusOK, imp)
}

func (s *Server) handleTradebookList(w http.ResponseWriter, r *http.Request) {
	list, err := s.fillsFor(r).Imports()
	if err != nil {
		s.log.Error("tradebook_list_failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list tradebook imports"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"imports": list})
}

func (s *Server) handleTradebookGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	imp, err := s.fillsFor(r).Import(id)
	if err != nil {
		switch {
		case errors.Is(err, fills.ErrInvalidID):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		case errors.Is(err, fills.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("tradebook import %q not found", id)})
		default:
			s.log.Error("tradebook_get_failed", "id", id, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load tradebook import"})
		}
		return
	}
	writeJSON(w, http.StatusOK, imp)
}

type reconcileRequest struct {
	RunID    string `json:"run_id"`
	ImportID string `json:"import_id"`
}

// handleReconcile compares a saved backtest run's expected trades with the
// actual fills of a stored tradebook import for the run's symbol.
func (s *Server) handleReconcile(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxReconcileBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req reconcileRequest
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body: " + err.Error()})
		return
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "request body must contain a single JSON object"})
		return
	}
	req.RunID = strings.TrimSpace(req.RunID)
	req.ImportID = strings.TrimSpace(req.ImportID)
	if req.RunID == "" || req.ImportID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "run_id and import_id are required"})
		return
	}

	run, err := s.runsFor(r).Get(req.RunID)
	if err != nil {
		switch {
		case errors.Is(err, runs.ErrInvalidID):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		case errors.Is(err, runs.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("run %q not found", req.RunID)})
		default:
			s.log.Error("reconcile_run_load_failed", "run_id", req.RunID, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load run"})
		}
		return
	}
	if run.Report == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("run %q has no report to reconcile", req.RunID)})
		return
	}

	imp, err := s.fillsFor(r).Import(req.ImportID)
	if err != nil {
		switch {
		case errors.Is(err, fills.ErrInvalidID):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		case errors.Is(err, fills.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("tradebook import %q not found", req.ImportID)})
		default:
			s.log.Error("reconcile_import_load_failed", "import_id", req.ImportID, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load tradebook import"})
		}
		return
	}

	rep, err := fills.Reconcile(run.ID, run.Symbol, fills.Expected{
		Trades:        run.Report.Trades,
		CostBreakdown: run.Report.CostBreakdown,
	}, imp)
	if err != nil {
		if errors.Is(err, fills.ErrInvalid) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		s.log.Error("reconcile_failed", "run_id", req.RunID, "import_id", req.ImportID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to reconcile run with tradebook"})
		return
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "fills_reconciled",
		Subject: run.ID,
		Detail: fmt.Sprintf("import=%s symbol=%s expected=%d actual=%d matched=%d gross_diff=%.2f charges=%t net_diff=%.2f",
			imp.ImportID, rep.Symbol, rep.ExpectedTrades, rep.ActualTrades, rep.Matched, rep.TotalGrossDiff, rep.ChargesIncluded, rep.TotalNetDiff),
	}) {
		return
	}
	writeJSON(w, http.StatusOK, rep)
}
