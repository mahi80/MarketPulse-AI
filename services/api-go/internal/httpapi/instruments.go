package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/instruments"
)

const maxInstrumentBodyBytes = 1 << 20

// decodeInstrumentBody reads exactly one JSON object with no unknown fields and
// clears store-managed fields so clients cannot spoof them.
func decodeInstrumentBody(w http.ResponseWriter, r *http.Request, dst *instruments.Instrument) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxInstrumentBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid request body: %v", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("request body must contain a single JSON object")
	}
	dst.Segment = ""
	dst.Source = ""
	dst.Builtin = false
	dst.CreatedAt = ""
	dst.UpdatedAt = ""
	return nil
}

// handleInstrumentList lists built-in and custom instruments with optional
// filters: exchange, type, underlying, status and a free-text q.
func (s *Server) handleInstrumentList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	exchange := strings.ToUpper(strings.TrimSpace(q.Get("exchange")))
	if exchange != "" && exchange != instruments.ExchangeNSE && exchange != instruments.ExchangeBSE && exchange != instruments.ExchangeMCX {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("exchange: unknown %q (want NSE, BSE or MCX)", q.Get("exchange"))})
		return
	}
	typ := strings.ToLower(strings.TrimSpace(q.Get("type")))
	if typ != "" {
		switch typ {
		case instruments.TypeIndex, instruments.TypeEquity, instruments.TypeFuture, instruments.TypeOption, instruments.TypeCommodity:
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("type: unknown %q (want index, equity, future, option or commodity)", q.Get("type"))})
			return
		}
	}
	status := strings.ToLower(strings.TrimSpace(q.Get("status")))
	if status != "" && status != instruments.StatusActive && status != instruments.StatusInactive {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("status: unknown %q (want active or inactive)", q.Get("status"))})
		return
	}
	underlying := strings.ToUpper(strings.TrimSpace(q.Get("underlying")))
	needle := strings.ToLower(strings.TrimSpace(q.Get("q")))

	all, err := s.instrumentsFor(r).List()
	if err != nil {
		s.log.Error("instruments_list_failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list instruments"})
		return
	}
	out := make([]instruments.Instrument, 0, len(all))
	for _, inst := range all {
		if exchange != "" && inst.Exchange != exchange {
			continue
		}
		if typ != "" && inst.Type != typ {
			continue
		}
		if status != "" && inst.Status != status {
			continue
		}
		if underlying != "" && inst.Underlying != underlying {
			continue
		}
		if needle != "" && !instrumentMatches(inst, needle) {
			continue
		}
		out = append(out, inst)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"instruments":  out,
		"count":        len(out),
		"seed_version": instruments.SeedVersion,
	})
}

func instrumentMatches(inst instruments.Instrument, needle string) bool {
	fields := []string{inst.Symbol, inst.Name, inst.ISIN, inst.Underlying, inst.Type, inst.Segment}
	fields = append(fields, inst.Aliases...)
	for _, f := range fields {
		if f != "" && strings.Contains(strings.ToLower(f), needle) {
			return true
		}
	}
	return false
}

func (s *Server) handleInstrumentGet(w http.ResponseWriter, r *http.Request) {
	symbol := r.PathValue("symbol")
	inst, err := s.instrumentsFor(r).Get(symbol)
	if err != nil {
		s.writeInstrumentError(w, "instrument_get_failed", symbol, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"instrument": inst})
}

// handleInstrumentSave creates or replaces a custom instrument (POST).
func (s *Server) handleInstrumentSave(w http.ResponseWriter, r *http.Request) {
	var in instruments.Instrument
	if err := decodeInstrumentBody(w, r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	inst, created, err := s.instrumentsFor(r).Upsert(in)
	if err != nil {
		s.writeInstrumentError(w, "instrument_save_failed", in.Symbol, err)
		return
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "instrument_saved",
		Subject: inst.Symbol,
		Detail:  fmt.Sprintf("created=%t type=%s exchange=%s", created, inst.Type, inst.Exchange),
	}) {
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{"instrument": inst, "created": created})
}

func (s *Server) handleInstrumentDelete(w http.ResponseWriter, r *http.Request) {
	symbol := r.PathValue("symbol")
	if err := s.instrumentsFor(r).Delete(symbol); err != nil {
		s.writeInstrumentError(w, "instrument_delete_failed", symbol, err)
		return
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "instrument_deleted",
		Subject: strings.ToUpper(strings.TrimSpace(symbol)),
	}) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": strings.ToUpper(strings.TrimSpace(symbol))})
}

func (s *Server) writeInstrumentError(w http.ResponseWriter, logKey, symbol string, err error) {
	switch {
	case errors.Is(err, instruments.ErrInvalidSymbol), errors.Is(err, instruments.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	case errors.Is(err, instruments.ErrBuiltin):
		writeJSON(w, http.StatusConflict, map[string]any{"error": fmt.Sprintf("%s is a built-in instrument and is read-only; save under a different symbol", symbol)})
	case errors.Is(err, instruments.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("instrument %q not found", symbol)})
	default:
		s.log.Error(logKey, "symbol", symbol, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "instrument store failure"})
	}
}
