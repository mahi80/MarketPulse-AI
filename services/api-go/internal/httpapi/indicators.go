package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

const (
	maxIndicatorSpecs  = 12
	maxIndicatorPeriod = 500
)

// IndicatorEngine is the engine capability behind POST /api/v1/indicators.
// *engine.Client implements it; tests substitute a fake.
type IndicatorEngine interface {
	Indicators(ctx context.Context, req engine.IndicatorsRequest) (*engine.IndicatorsReport, error)
}

// indicatorsHTTPRequest is the POST /api/v1/indicators body: inline `bars` or a
// stored `symbol`, plus one or more indicator specs.
type indicatorsHTTPRequest struct {
	Symbol     string                 `json:"symbol"`
	Bars       []engine.Bar           `json:"bars"`
	Indicators []engine.IndicatorSpec `json:"indicators"`
}

// handleIndicators evaluates indicator specs (sma, ema, rsi, atr, bollinger,
// macd, vwap) over stored or inline bars. Pure analytics: nothing is persisted
// except the audit event.
func (s *Server) handleIndicators(w http.ResponseWriter, r *http.Request) {
	if s.indicators == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "indicators engine not configured"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBacktestBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req indicatorsHTTPRequest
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
	if err := validateIndicatorSpecs(req.Indicators); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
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

	rep, err := s.indicators.Indicators(r.Context(), engine.IndicatorsRequest{
		Symbol:     req.Symbol,
		Bars:       req.Bars,
		Indicators: req.Indicators,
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
		s.log.Error("indicators_failed", "err", err)
		return
	}

	types := make([]string, len(req.Indicators))
	for i, spec := range req.Indicators {
		types[i] = spec.Type
	}
	subject := req.Symbol
	if subject == "" {
		subject = "inline"
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "indicators_evaluated",
		Subject: subject,
		Detail: fmt.Sprintf("bars=%d series=%d types=%s",
			len(req.Bars), len(rep.Series), strings.Join(types, ",")),
	}) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"symbol": req.Symbol,
		"report": rep,
	})
}

// validateIndicatorSpecs normalises specs in place (lowercase type, macd
// defaults 12/26/9) and enforces the same bounds as the sidecar so obvious
// mistakes fail fast with 400 instead of a 422 round-trip.
func validateIndicatorSpecs(specs []engine.IndicatorSpec) error {
	if len(specs) == 0 {
		return fmt.Errorf("indicators: at least 1 indicator spec is required")
	}
	if len(specs) > maxIndicatorSpecs {
		return fmt.Errorf("indicators: at most %d specs", maxIndicatorSpecs)
	}
	for i := range specs {
		spec := &specs[i]
		spec.Type = strings.ToLower(strings.TrimSpace(spec.Type))
		switch spec.Type {
		case "sma", "ema", "rsi", "atr":
			if spec.Period < 1 || spec.Period > maxIndicatorPeriod {
				return fmt.Errorf("indicators[%d].period must be within 1..=%d", i, maxIndicatorPeriod)
			}
		case "bollinger":
			if spec.Period < 1 || spec.Period > maxIndicatorPeriod {
				return fmt.Errorf("indicators[%d].period must be within 1..=%d", i, maxIndicatorPeriod)
			}
			if spec.StdDev != nil && !(*spec.StdDev > 0 && *spec.StdDev <= 10) {
				return fmt.Errorf("indicators[%d].stddev must be within (0, 10]", i)
			}
		case "macd":
			if spec.Fast == 0 {
				spec.Fast = 12
			}
			if spec.Slow == 0 {
				spec.Slow = 26
			}
			if spec.Signal == 0 {
				spec.Signal = 9
			}
			if spec.Fast < 1 || spec.Fast > maxIndicatorPeriod {
				return fmt.Errorf("indicators[%d].fast must be within 1..=%d", i, maxIndicatorPeriod)
			}
			if spec.Slow < 1 || spec.Slow > maxIndicatorPeriod {
				return fmt.Errorf("indicators[%d].slow must be within 1..=%d", i, maxIndicatorPeriod)
			}
			if spec.Signal < 1 || spec.Signal > maxIndicatorPeriod {
				return fmt.Errorf("indicators[%d].signal must be within 1..=%d", i, maxIndicatorPeriod)
			}
			if spec.Slow <= spec.Fast {
				return fmt.Errorf("indicators[%d].slow must be greater than fast", i)
			}
		case "vwap":
		default:
			return fmt.Errorf("indicators[%d].type: unknown %q (want sma, ema, rsi, atr, bollinger, macd or vwap)", i, spec.Type)
		}
	}
	return nil
}
