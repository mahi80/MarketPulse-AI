// Package httpapi wires the HTTP surface of the MarketPulse API.
package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"path/filepath"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/fills"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/ingest"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/instruments"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/journal"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/marketcal"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/playbook"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/quality"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/reviews"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/runs"
)

// Backtester is the engine capability the API depends on. *engine.Client
// implements it in production; tests substitute a fake.
type Backtester interface {
	Backtest(ctx context.Context, req engine.BacktestRequest) (*engine.Report, error)
}

type Server struct {
	cfg         config.Config
	log         *slog.Logger
	audit       *audit.Logger
	bt          Backtester
	regime      RegimeEngine
	walkforward WalkForwardEngine
	payoff      PayoffEngine
	indicators  IndicatorEngine
	playbooks   *playbook.Registry
	bars        *bars.Store
	ingest      *ingest.Service
	fills       *fills.Service
	runs        *runs.Store
	journal     *journal.Store
	reviews     *reviews.Store
	holidays    map[string]bool
	calendar    *marketcal.Calendar
	instruments *instruments.Store
	now         func() time.Time
	mux         *http.ServeMux
}

// New builds the HTTP server. bt may be nil, in which case POST /api/v1/backtests
// responds 503 until an engine is configured. When bt also implements RegimeEngine,
// WalkForwardEngine, PayoffEngine or IndicatorEngine (as *engine.Client does),
// POST /api/v1/regime, POST /api/v1/walkforward, POST /api/v1/payoff and
// POST /api/v1/indicators are enabled too. Local
// persistence (bars, runs, journal) is rooted at cfg.DataDir (default "data").
func New(cfg config.Config, log *slog.Logger, aud *audit.Logger, bt Backtester) *Server {
	dataDir := cfg.DataDir
	if dataDir == "" {
		dataDir = "data"
	}
	holidays, err := quality.LoadHolidays(filepath.Join(dataDir, "holidays.txt"))
	if err != nil && log != nil {
		log.Error("holidays_load_failed", "err", err)
	}
	s := &Server{
		cfg:         cfg,
		log:         log,
		audit:       aud,
		bt:          bt,
		playbooks:   playbook.Default(),
		bars:        bars.New(filepath.Join(dataDir, "bars")),
		runs:        runs.New(filepath.Join(dataDir, "runs")),
		fills:       fills.New(filepath.Join(dataDir, "tradebooks"), "api"),
		journal:     journal.New(filepath.Join(dataDir, "journal")),
		reviews:     reviews.New(filepath.Join(dataDir, "reviews"), "api"),
		holidays:    holidays,
		calendar:    marketcal.New(holidays),
		instruments: instruments.New(filepath.Join(dataDir, "instruments")),
		now:         time.Now,
		mux:         http.NewServeMux(),
	}
	if re, ok := bt.(RegimeEngine); ok {
		s.regime = re
	}
	if wf, ok := bt.(WalkForwardEngine); ok {
		s.walkforward = wf
	}
	if po, ok := bt.(PayoffEngine); ok {
		s.payoff = po
	}
	if ie, ok := bt.(IndicatorEngine); ok {
		s.indicators = ie
	}
	s.ingest = ingest.New(s.bars, s.calendar, aud, dataDir)
	s.routes()
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /readyz", s.handleReadyz)
	s.mux.HandleFunc("GET /api/v1/meta", s.handleMeta)

	s.mux.HandleFunc("POST /api/v1/bars/import", s.handleBarsImport)
	s.mux.HandleFunc("GET /api/v1/bars", s.handleBarsList)
	s.mux.HandleFunc("GET /api/v1/bars/{symbol}", s.handleBarsGet)

	s.mux.HandleFunc("GET /api/v1/quality/bars", s.handleQualityList)
	s.mux.HandleFunc("GET /api/v1/quality/bars/{symbol}", s.handleQualityGet)

	s.mux.HandleFunc("POST /api/v1/ingestions", s.handleIngestionRun)
	s.mux.HandleFunc("GET /api/v1/ingestions", s.handleIngestionList)
	s.mux.HandleFunc("GET /api/v1/ingestions/{id}", s.handleIngestionGet)

	s.mux.HandleFunc("POST /api/v1/tradebooks", s.handleTradebookImport)
	s.mux.HandleFunc("GET /api/v1/tradebooks", s.handleTradebookList)
	s.mux.HandleFunc("GET /api/v1/tradebooks/{id}", s.handleTradebookGet)
	s.mux.HandleFunc("POST /api/v1/reconcile", s.handleReconcile)

	s.mux.HandleFunc("GET /api/v1/instruments", s.handleInstrumentList)
	s.mux.HandleFunc("POST /api/v1/instruments", s.handleInstrumentSave)
	s.mux.HandleFunc("GET /api/v1/instruments/{symbol}", s.handleInstrumentGet)
	s.mux.HandleFunc("DELETE /api/v1/instruments/{symbol}", s.handleInstrumentDelete)

	s.mux.HandleFunc("GET /api/v1/calendar/day", s.handleCalendarDay)
	s.mux.HandleFunc("GET /api/v1/calendar/sessions", s.handleCalendarSessions)

	s.mux.HandleFunc("POST /api/v1/backtests", s.handleBacktestRun)
	s.mux.HandleFunc("GET /api/v1/backtests", s.handleBacktestList)
	s.mux.HandleFunc("GET /api/v1/backtests/{id}", s.handleBacktestGet)
	s.mux.HandleFunc("GET /api/v1/backtests/{id}/export", s.handleBacktestExport)
	s.mux.HandleFunc("GET /api/v1/backtests/{id}/attribution", s.handleBacktestAttribution)

	s.mux.HandleFunc("POST /api/v1/regime", s.handleRegime)
	s.mux.HandleFunc("GET /api/v1/playbooks", s.handlePlaybooks)

	s.mux.HandleFunc("POST /api/v1/walkforward", s.handleWalkForward)

	s.mux.HandleFunc("POST /api/v1/payoff", s.handlePayoff)

	s.mux.HandleFunc("POST /api/v1/indicators", s.handleIndicators)

	s.mux.HandleFunc("POST /api/v1/journal", s.handleJournalCreate)
	s.mux.HandleFunc("GET /api/v1/journal", s.handleJournalList)
	s.mux.HandleFunc("GET /api/v1/journal/{id}", s.handleJournalGet)
	s.mux.HandleFunc("PUT /api/v1/journal/{id}", s.handleJournalUpdate)
	s.mux.HandleFunc("DELETE /api/v1/journal/{id}", s.handleJournalDelete)

	s.mux.HandleFunc("POST /api/v1/reviews", s.handleReviewCreate)
	s.mux.HandleFunc("GET /api/v1/reviews", s.handleReviewList)
	s.mux.HandleFunc("GET /api/v1/reviews/{id}", s.handleReviewGet)
	s.mux.HandleFunc("PUT /api/v1/reviews/{id}", s.handleReviewUpdate)
	s.mux.HandleFunc("DELETE /api/v1/reviews/{id}", s.handleReviewDelete)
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
		"name":                "MarketPulse API",
		"version":             s.cfg.Version,
		"env":                 s.cfg.Env,
		"execution":           "paper-only",
		"backtest_enabled":    s.bt != nil,
		"regime_enabled":      s.regime != nil,
		"walkforward_enabled": s.walkforward != nil,
		"payoff_enabled":      s.payoff != nil,
		"indicators_enabled":  s.indicators != nil,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
