package httpapi

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/watchlists"
)

// handleWatchlistCreate creates a named watchlist of research symbols.
func (s *Server) handleWatchlistCreate(w http.ResponseWriter, r *http.Request) {
	var req watchlists.CreateInput
	if err := decodeReviewJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	req.Actor = actorFor(r)
	wl, err := s.watchlistsFor(r).Create(req)
	if err != nil {
		s.writeWatchlistError(w, "watchlist_create_failed", "", err)
		return
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "watchlist_created",
		Subject: wl.ID,
		Detail:  fmt.Sprintf("name=%q symbols=%d", wl.Name, len(wl.Symbols)),
	}) {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"watchlist": wl})
}

func (s *Server) handleWatchlistList(w http.ResponseWriter, r *http.Request) {
	list, err := s.watchlistsFor(r).List()
	if err != nil {
		s.writeWatchlistError(w, "watchlist_list_failed", "", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"watchlists": list, "count": len(list)})
}

func (s *Server) handleWatchlistGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	wl, err := s.watchlistsFor(r).Get(id)
	if err != nil {
		s.writeWatchlistError(w, "watchlist_get_failed", id, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"watchlist": wl})
}

// handleWatchlistUpdate replaces editable fields and bumps the revision.
func (s *Server) handleWatchlistUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in watchlists.UpdateParams
	if err := decodeReviewJSON(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	wl, err := s.watchlistsFor(r).Update(id, in)
	if err != nil {
		s.writeWatchlistError(w, "watchlist_update_failed", id, err)
		return
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "watchlist_updated",
		Subject: wl.ID,
		Detail:  fmt.Sprintf("name=%q revision=%d symbols=%d", wl.Name, wl.Revision, len(wl.Symbols)),
	}) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"watchlist": wl})
}

func (s *Server) handleWatchlistDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.watchlistsFor(r).Delete(id); err != nil {
		s.writeWatchlistError(w, "watchlist_delete_failed", id, err)
		return
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "watchlist_deleted",
		Subject: id,
		Detail:  fmt.Sprintf("id=%s", id),
	}) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) writeWatchlistError(w http.ResponseWriter, logEvent, id string, err error) {
	switch {
	case errors.Is(err, watchlists.ErrInvalidID), errors.Is(err, watchlists.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	case errors.Is(err, watchlists.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("watchlist %q not found", id)})
	default:
		if s.log != nil {
			s.log.Error(logEvent, "id", id, "err", err)
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "watchlist store failure"})
	}
}
