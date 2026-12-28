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
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/runs"
)

const (
	maxBacktestBodyBytes = 8 << 20
	maxBacktestBars      = 100_000
)

// handleBacktestRun accepts either inline `bars` or a `symbol` referencing the
// bar store, runs the engine, persists the run and returns {"run_id", "report"}.
func (s *Server) handleBacktestRun(w http.ResponseWriter, r *http.Request) {
	if s.bt == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "backtest engine not configured"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBacktestBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req engine.BacktestRequest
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
	if len(req.Bars) == 0 && req.Symbol != "" {
		stored, err := s.bars.Load(req.Symbol)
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

	if err := validateBacktestRequest(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	rep, err := s.bt.Backtest(r.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, engine.ErrRejected):
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error()})
		case errors.Is(err, context.DeadlineExceeded):
			writeJSON(w, http.StatusGatewayTimeout, map[string]any{"error": "engine timeout"})
		default:
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "engine failure"})
		}
		s.log.Error("backtest_failed", "err", err)
		return
	}

	run := &runs.Run{
		Symbol:   req.Symbol,
		Bars:     len(req.Bars),
		Strategy: req.Strategy,
		Config:   req.Config,
		Report:   rep,
	}
	if err := s.runs.Save(run); err != nil {
		s.log.Error("run_persist_failed", "err", err)
		run.ID = ""
	}
	_ = s.audit.Append(audit.Event{
		Actor:   "api",
		Action:  "backtest_run",
		Subject: req.Strategy.Type,
		Detail:  fmt.Sprintf("run=%s symbol=%s bars=%d trades=%d", run.ID, req.Symbol, len(req.Bars), len(rep.Trades)),
	})
	writeJSON(w, http.StatusOK, map[string]any{"run_id": run.ID, "report": rep})
}

func (s *Server) handleBacktestList(w http.ResponseWriter, r *http.Request) {
	list, err := s.runs.List()
	if err != nil {
		s.log.Error("runs_list_failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list runs"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": list})
}

func (s *Server) handleBacktestGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	run, err := s.runs.Get(id)
	if err != nil {
		switch {
		case errors.Is(err, runs.ErrInvalidID):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		case errors.Is(err, runs.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("run %q not found", id)})
		default:
			s.log.Error("run_get_failed", "id", id, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load run"})
		}
		return
	}
	writeJSON(w, http.StatusOK, run)
}

// validateBars enforces OHLCV invariants shared by backtest and walk-forward
// requests. The engine re-validates independently.
func validateBars(bars []engine.Bar) error {
	if len(bars) < 2 {
		return fmt.Errorf("bars: at least 2 bars required")
	}
	if len(bars) > maxBacktestBars {
		return fmt.Errorf("bars: at most %d bars per request", maxBacktestBars)
	}
	for i, b := range bars {
		if b.Open <= 0 || b.High <= 0 || b.Low <= 0 || b.Close <= 0 {
			return fmt.Errorf("bars[%d]: prices must be positive", i)
		}
		if b.High < b.Low || b.High < b.Open || b.High < b.Close || b.Low > b.Open || b.Low > b.Close {
			return fmt.Errorf("bars[%d]: inconsistent high/low", i)
		}
		if b.Volume < 0 {
			return fmt.Errorf("bars[%d]: volume must be >= 0", i)
		}
		if i > 0 && b.Ts <= bars[i-1].Ts {
			return fmt.Errorf("bars[%d]: ts must be strictly increasing", i)
		}
	}
	return nil
}

// validateConfig enforces engine config overrides shared by backtest and
// walk-forward requests.
func validateConfig(cfg engine.ConfigSpec) error {
	if cfg.InitialEquity != nil && *cfg.InitialEquity <= 0 {
		return fmt.Errorf("config.initial_equity must be > 0")
	}
	if cfg.SlippageBps != nil && (*cfg.SlippageBps < 0 || *cfg.SlippageBps > 1000) {
		return fmt.Errorf("config.slippage_bps must be within 0..=1000")
	}
	if cfg.Segment != "" && cfg.Segment != "options" && cfg.Segment != "futures" {
		return fmt.Errorf("config.segment: unknown %q (want options or futures)", cfg.Segment)
	}
	return nil
}

// validateBacktestRequest enforces input invariants before the request reaches
// the engine. The engine re-validates independently.
func validateBacktestRequest(req *engine.BacktestRequest) error {
	if err := validateBars(req.Bars); err != nil {
		return err
	}

	if req.Strategy.Type == "" {
		req.Strategy.Type = "ema_cross"
	}
	switch req.Strategy.Type {
	case "ema_cross":
		if req.Strategy.Fast < 1 {
			return fmt.Errorf("strategy.fast must be >= 1")
		}
		if req.Strategy.Slow <= req.Strategy.Fast {
			return fmt.Errorf("strategy.slow must be > strategy.fast")
		}
		if req.Strategy.Slow > len(req.Bars) {
			return fmt.Errorf("strategy.slow must be <= number of bars")
		}
	case "buy_and_hold":
		// no extra params beyond qty
	default:
		return fmt.Errorf("strategy.type: unknown %q (want ema_cross or buy_and_hold)", req.Strategy.Type)
	}
	if req.Strategy.Qty <= 0 {
		return fmt.Errorf("strategy.qty must be > 0")
	}

	return validateConfig(req.Config)
}
