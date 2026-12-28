package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

// Backtester is the engine capability the API depends on. *engine.Client
// implements it in production; tests substitute a fake.
type Backtester interface {
	Backtest(ctx context.Context, req engine.BacktestRequest) (*engine.Report, error)
}

const (
	maxBacktestBodyBytes = 8 << 20
	maxBacktestBars      = 100_000
)

type Server struct {
	cfg   config.Config
	log   *slog.Logger
	audit *audit.Logger
	bt    Backtester
	mux   *http.ServeMux
}

// New builds the HTTP server. bt may be nil, in which case POST /api/v1/backtests
// responds 503 until an engine is configured.
func New(cfg config.Config, log *slog.Logger, aud *audit.Logger, bt Backtester) *Server {
	s := &Server{cfg: cfg, log: log, audit: aud, bt: bt, mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /readyz", s.handleReadyz)
	s.mux.HandleFunc("GET /api/v1/meta", s.handleMeta)
	s.mux.HandleFunc("POST /api/v1/backtests", s.handleBacktestRun)
}

// Handler returns the root handler with middleware applied.
func (s *Server) Handler() http.Handler {
	var h http.Handler = s.mux
	h = requestID(h)
	h = requestLog(s.log, h)
	h = recoverer(s.log, h)
	return h
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

// handleReadyz reports readiness. Dependency checks (Postgres, object store,
// engine sidecar) will be added here as those integrations land.
func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready"})
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"name":             "MarketPulse API",
		"version":          s.cfg.Version,
		"env":              s.cfg.Env,
		"execution":        "paper-only",
		"backtest_enabled": s.bt != nil,
	})
}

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

	_ = s.audit.Append(audit.Event{
		Actor:   "api",
		Action:  "backtest_run",
		Subject: req.Strategy.Type,
		Detail:  fmt.Sprintf("bars=%d trades=%d", len(req.Bars), len(rep.Trades)),
	})
	writeJSON(w, http.StatusOK, rep)
}

// validateBacktestRequest enforces input invariants before the request reaches
// the engine. The engine re-validates independently.
func validateBacktestRequest(req *engine.BacktestRequest) error {
	if len(req.Bars) < 2 {
		return fmt.Errorf("bars: at least 2 bars required")
	}
	if len(req.Bars) > maxBacktestBars {
		return fmt.Errorf("bars: at most %d bars per request", maxBacktestBars)
	}
	for i, b := range req.Bars {
		if b.Open <= 0 || b.High <= 0 || b.Low <= 0 || b.Close <= 0 {
			return fmt.Errorf("bars[%d]: prices must be positive", i)
		}
		if b.High < b.Low || b.High < b.Open || b.High < b.Close || b.Low > b.Open || b.Low > b.Close {
			return fmt.Errorf("bars[%d]: inconsistent high/low", i)
		}
		if b.Volume < 0 {
			return fmt.Errorf("bars[%d]: volume must be >= 0", i)
		}
		if i > 0 && b.Ts <= req.Bars[i-1].Ts {
			return fmt.Errorf("bars[%d]: ts must be strictly increasing", i)
		}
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

	if req.Config.InitialEquity != nil && *req.Config.InitialEquity <= 0 {
		return fmt.Errorf("config.initial_equity must be > 0")
	}
	if req.Config.SlippageBps != nil && (*req.Config.SlippageBps < 0 || *req.Config.SlippageBps > 1000) {
		return fmt.Errorf("config.slippage_bps must be within 0..=1000")
	}
	if req.Config.Segment != "" && req.Config.Segment != "options" && req.Config.Segment != "futures" {
		return fmt.Errorf("config.segment: unknown %q (want options or futures)", req.Config.Segment)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
