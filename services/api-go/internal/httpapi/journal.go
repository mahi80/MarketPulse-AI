package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/journal"
)

const maxJournalBodyBytes = 1 << 20

// decodeJournalBody reads exactly one JSON object with no unknown fields and
// resets the server-managed fields so clients cannot spoof them.
func decodeJournalBody(w http.ResponseWriter, r *http.Request, dst *journal.Entry) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxJournalBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid request body: %v", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("request body must contain a single JSON object")
	}
	dst.ID = ""
	dst.CreatedAt = time.Time{}
	dst.UpdatedAt = time.Time{}
	dst.RealizedPnl = nil
	dst.RMultiple = nil
	return nil
}

func (s *Server) handleJournalCreate(w http.ResponseWriter, r *http.Request) {
	var in journal.Entry
	if err := decodeJournalBody(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := journal.Normalize(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := s.journalFor(r).Create(&in); err != nil {
		s.log.Error("journal_create_failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to save journal entry"})
		return
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "journal_entry_created",
		Subject: in.Symbol,
		Detail:  fmt.Sprintf("id=%s side=%s status=%s", in.ID, in.Side, in.Status),
	}) {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"entry": in})
}

func (s *Server) handleJournalList(w http.ResponseWriter, r *http.Request) {
	entries, err := s.journalFor(r).List()
	if err != nil {
		s.log.Error("journal_list_failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list journal entries"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleJournalGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	entry, err := s.journalFor(r).Get(id)
	if err != nil {
		s.writeJournalError(w, "journal_get_failed", id, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": entry})
}

func (s *Server) handleJournalUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in journal.Entry
	if err := decodeJournalBody(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := journal.Normalize(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := s.journalFor(r).Update(id, &in); err != nil {
		s.writeJournalError(w, "journal_update_failed", id, err)
		return
	}
	realized := "none"
	if in.RealizedPnl != nil {
		realized = fmt.Sprintf("%.2f", *in.RealizedPnl)
	}
	rMult := "none"
	if in.RMultiple != nil {
		rMult = fmt.Sprintf("%.2f", *in.RMultiple)
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "journal_entry_updated",
		Subject: in.Symbol,
		Detail:  fmt.Sprintf("id=%s status=%s realized=%s r=%s", in.ID, in.Status, realized, rMult),
	}) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": in})
}

func (s *Server) handleJournalDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.journalFor(r).Delete(id); err != nil {
		s.writeJournalError(w, "journal_delete_failed", id, err)
		return
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "journal_entry_deleted",
		Subject: "journal",
		Detail:  fmt.Sprintf("id=%s", id),
	}) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) writeJournalError(w http.ResponseWriter, logEvent, id string, err error) {
	switch {
	case errors.Is(err, journal.ErrInvalidID):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	case errors.Is(err, journal.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("journal entry %q not found", id)})
	default:
		s.log.Error(logEvent, "id", id, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "journal store failure"})
	}
}
