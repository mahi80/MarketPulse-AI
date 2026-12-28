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
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/reviews"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/runs"
)

const maxReviewBodyBytes = 1 << 20

type reviewCreateRequest struct {
	RunID      string   `json:"run_id"`
	ImportID   string   `json:"import_id"`
	Title      string   `json:"title"`
	Hypothesis string   `json:"hypothesis"`
	Lesson     string   `json:"lesson"`
	Tags       []string `json:"tags"`
}

// decodeReviewJSON reads exactly one JSON object with no unknown fields.
func decodeReviewJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxReviewBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid request body: %v", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("request body must contain a single JSON object")
	}
	return nil
}

// handleReviewCreate links a saved backtest run with a stored tradebook
// import, freezes the server-computed reconciliation as immutable evidence and
// stores the user's notes (title, hypothesis, lesson, tags).
func (s *Server) handleReviewCreate(w http.ResponseWriter, r *http.Request) {
	var req reviewCreateRequest
	if err := decodeReviewJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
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
			s.log.Error("review_run_load_failed", "run_id", req.RunID, "err", err)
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
			s.log.Error("review_import_load_failed", "import_id", req.ImportID, "err", err)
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
		s.log.Error("review_reconcile_failed", "run_id", req.RunID, "import_id", req.ImportID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to reconcile run with tradebook"})
		return
	}

	rev, err := s.reviewsFor(r).Create(reviews.CreateInput{
		RunID:      req.RunID,
		ImportID:   req.ImportID,
		Title:      req.Title,
		Hypothesis: req.Hypothesis,
		Lesson:     req.Lesson,
		Tags:       req.Tags,
		Actor:      actorFor(r),
	}, reviews.Evidence{
		Symbol: run.Symbol,
		Run: reviews.RunMeta{
			CreatedAt:        run.CreatedAt,
			Strategy:         run.Strategy.Type,
			InputFingerprint: run.InputFingerprint,
		},
		Import: reviews.ImportMeta{
			ImportedAt:      imp.ImportedAt,
			Source:          imp.Source,
			FileName:        imp.FileName,
			Rows:            imp.Rows,
			Accepted:        imp.Accepted,
			Duplicates:      imp.Duplicates,
			ChargesIncluded: imp.ChargesIncluded,
			TotalCharges:    imp.TotalCharges,
		},
		Reconcile: rep,
	})
	if err != nil {
		if errors.Is(err, reviews.ErrInvalid) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		s.log.Error("review_create_failed", "run_id", req.RunID, "import_id", req.ImportID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to save review"})
		return
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "review_created",
		Subject: rev.ID,
		Detail: fmt.Sprintf("run=%s import=%s symbol=%s matched=%d charges=%t net_diff=%.2f digest=%s",
			rev.RunID, rev.ImportID, rev.Symbol, rep.Matched, rep.ChargesIncluded, rep.TotalNetDiff, rev.Evidence.ReconcileDigest[:12]),
	}) {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"review": rev})
}

func (s *Server) handleReviewList(w http.ResponseWriter, r *http.Request) {
	list, err := s.reviewsFor(r).List()
	if err != nil {
		s.log.Error("review_list_failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list reviews"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reviews": list})
}

func (s *Server) handleReviewGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rev, err := s.reviewsFor(r).Get(id)
	if err != nil {
		s.writeReviewError(w, "review_get_failed", id, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"review": rev})
}

// handleReviewUpdate edits only the notes; frozen evidence, run, import,
// symbol, id and creation time are immutable. Each update bumps the revision.
func (s *Server) handleReviewUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in reviews.UpdateParams
	if err := decodeReviewJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	rev, err := s.reviewsFor(r).Update(id, in)
	if err != nil {
		s.writeReviewError(w, "review_update_failed", id, err)
		return
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "review_updated",
		Subject: rev.ID,
		Detail: fmt.Sprintf("run=%s import=%s revision=%d lesson=%t tags=%d",
			rev.RunID, rev.ImportID, rev.Revision, rev.Lesson != "", len(rev.Tags)),
	}) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"review": rev})
}

func (s *Server) handleReviewDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.reviewsFor(r).Delete(id); err != nil {
		s.writeReviewError(w, "review_delete_failed", id, err)
		return
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "review_deleted",
		Subject: id,
		Detail:  fmt.Sprintf("id=%s", id),
	}) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) writeReviewError(w http.ResponseWriter, logEvent, id string, err error) {
	switch {
	case errors.Is(err, reviews.ErrInvalidID), errors.Is(err, reviews.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	case errors.Is(err, reviews.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("review %q not found", id)})
	default:
		s.log.Error(logEvent, "id", id, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "review store failure"})
	}
}
