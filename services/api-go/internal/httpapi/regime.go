package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/playbook"
)

// RegimeEngine is the engine capability behind POST /api/v1/regime.
// *engine.Client implements it; backtest-only fakes simply leave it unavailable.
type RegimeEngine interface {
	Regime(ctx context.Context, req engine.RegimeRequest) (*engine.RegimeReport, error)
}

// regimeHTTPRequest is the POST /api/v1/regime body: inline `bars` or a stored
// `symbol`, plus optional classifier overrides in `config`.
type regimeHTTPRequest struct {
	Symbol string               `json:"symbol"`
	Bars   []engine.Bar         `json:"bars"`
	Config *engine.RegimeConfig `json:"config"`
}

// handleRegime classifies the current market regime vector for a symbol/inline
// bars, selects a playbook from the registry and returns both. Analytics only:
// the playbook is a paper proposal or an alert, never an order.
func (s *Server) handleRegime(w http.ResponseWriter, r *http.Request) {
	if s.regime == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "regime engine not configured"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBacktestBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req regimeHTTPRequest
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body: " + err.Error()})
		return
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "request body must contain a single JSON object"})
		return
	}

	if req.Symbol != "" && len(req.Bars) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "provide either bars or symbol, not both"})
		return
	}
	if req.Symbol == "" && len(req.Bars) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "provide symbol or bars"})
		return
	}
	if len(req.Bars) == 0 {
		stored, err := s.barsFor(r).Load(req.Symbol)
		if err != nil {
			switch {
			case errors.Is(err, bars.ErrInvalidSymbol):
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			case errors.Is(err, bars.ErrNotFound):
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("symbol %q not found in bar store (import bars first)", req.Symbol)})
			default:
				s.log.Error("bars_load_failed", "symbol", req.Symbol, "err", err)
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load stored bars"})
			}
			return
		}
		req.Bars = stored
	}
	if err := validateRegimeBars(req.Bars); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := validateRegimeConfig(req.Config); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	rep, err := s.regime.Regime(r.Context(), engine.RegimeRequest{
		Symbol: req.Symbol,
		Bars:   req.Bars,
		Regime: req.Config,
	})
	if err != nil {
		switch {
		case errors.Is(err, engine.ErrRejected):
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error()})
		case errors.Is(err, context.DeadlineExceeded):
			writeJSON(w, http.StatusGatewayTimeout, map[string]any{"error": "engine timeout"})
		default:
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "engine failure"})
		}
		s.log.Error("regime_failed", "err", err)
		return
	}

	states := make(map[string]playbook.DimensionState, len(rep.Snapshot.Dimensions))
	for _, d := range rep.Snapshot.Dimensions {
		states[d.Name] = playbook.DimensionState{State: d.State, Confidence: d.Confidence}
	}
	sel := s.playbooks.Select(states)

	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "regime_evaluated",
		Subject: sel.Playbook.ID,
		Detail: fmt.Sprintf("symbol=%s bars=%d playbook=%s@%s mode=%s fallback=%t regime=%s",
			req.Symbol, len(req.Bars), sel.Playbook.ID, sel.Playbook.Version, sel.Mode, sel.Fallback, rep.Version),
	}) {

		return

	}
	writeJSON(w, http.StatusOK, map[string]any{
		"symbol":   req.Symbol,
		"report":   rep,
		"playbook": sel,
	})
}

func (s *Server) handlePlaybooks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"registry_version": s.playbooks.Version,
		"playbooks":        s.playbooks.Playbooks(),
	})
}

// validateRegimeBars enforces bar invariants before the request reaches the engine.
func validateRegimeBars(bs []engine.Bar) error {
	if len(bs) < 1 {
		return fmt.Errorf("bars: at least 1 bar required")
	}
	if len(bs) > maxBacktestBars {
		return fmt.Errorf("bars: at most %d bars per request", maxBacktestBars)
	}
	for i, b := range bs {
		if b.Open <= 0 || b.High <= 0 || b.Low <= 0 || b.Close <= 0 {
			return fmt.Errorf("bars[%d]: prices must be positive", i)
		}
		if b.High < b.Low || b.High < b.Open || b.High < b.Close || b.Low > b.Open || b.Low > b.Close {
			return fmt.Errorf("bars[%d]: inconsistent high/low", i)
		}
		if b.Volume < 0 {
			return fmt.Errorf("bars[%d]: volume must be >= 0", i)
		}
		if i > 0 && b.Ts <= bs[i-1].Ts {
			return fmt.Errorf("bars[%d]: ts must be strictly increasing", i)
		}
	}
	return nil
}

// validateRegimeConfig checks optional classifier overrides; nil is valid (defaults).
func validateRegimeConfig(cfg *engine.RegimeConfig) error {
	if cfg == nil {
		return nil
	}
	if cfg.MinDwellBars != nil && (*cfg.MinDwellBars < 1 || *cfg.MinDwellBars > 1000) {
		return fmt.Errorf("config.min_dwell_bars must be within 1..=1000")
	}
	if cfg.ConfidenceThreshold != nil && (*cfg.ConfidenceThreshold < 0 || *cfg.ConfidenceThreshold > 1) {
		return fmt.Errorf("config.confidence_threshold must be within 0..=1")
	}
	switch cfg.Exchange {
	case "", "nse", "bse":
	default:
		return fmt.Errorf("config.exchange: unknown %q (want nse or bse)", cfg.Exchange)
	}
	return nil
}
