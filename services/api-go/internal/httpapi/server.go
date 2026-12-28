// Package httpapi wires the HTTP surface of the MarketPulse API.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/auth"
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
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/watchlists"
)

// Backtester is the engine capability the API depends on. *engine.Client
// implements it in production; tests substitute a fake.
type Backtester interface {
	Backtest(ctx context.Context, req engine.BacktestRequest) (*engine.Report, error)
}

// HealthChecker is an optional capability a Backtester can implement so
// GET /readyz can report whether its compute backend is usable.
type HealthChecker interface {
	CheckHealth() error
}

type Server struct {
	cfg         config.Config
	log         *slog.Logger
	audit       *audit.Logger
	auth        *auth.Authenticator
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
	watchlists  *watchlists.Store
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
//
// cfg.APIKeys enables API-key authentication on /api/* (see internal/auth). An
// invalid API_KEYS value is an error, and APP_ENV=production requires at least
// one configured key.
func New(cfg config.Config, log *slog.Logger, aud *audit.Logger, bt Backtester) (*Server, error) {
	authn, err := auth.ParseKeys(cfg.APIKeys)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(strings.TrimSpace(cfg.Env), "production") && !authn.Enabled() {
		return nil, errors.New("API_KEYS is required when APP_ENV=production")
	}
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
		auth:        authn,
		bt:          bt,
		playbooks:   playbook.Default(),
		bars:        bars.New(filepath.Join(dataDir, "bars")),
		runs:        runs.New(filepath.Join(dataDir, "runs")),
		fills:       fills.New(filepath.Join(dataDir, "tradebooks"), "api"),
		journal:     journal.New(filepath.Join(dataDir, "journal")),
		reviews:     reviews.New(filepath.Join(dataDir, "reviews"), "api"),
		watchlists:  watchlists.New(filepath.Join(dataDir, "watchlists"), "api"),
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
	return s, nil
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

	s.mux.HandleFunc("POST /api/v1/watchlists", s.handleWatchlistCreate)
	s.mux.HandleFunc("GET /api/v1/watchlists", s.handleWatchlistList)
	s.mux.HandleFunc("GET /api/v1/watchlists/{id}", s.handleWatchlistGet)
	s.mux.HandleFunc("PUT /api/v1/watchlists/{id}", s.handleWatchlistUpdate)
	s.mux.HandleFunc("DELETE /api/v1/watchlists/{id}", s.handleWatchlistDelete)
}

// Handler returns the root handler with middleware applied.
func (s *Server) Handler() http.Handler {
	var h http.Handler = s.mux
	h = s.requireAuth(h)
	h = requestID(h)
	h = requestLog(s.log, h)
	h = recoverer(s.log, h)
	return h
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

type readyCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Status string `json:"status"` // ok | disabled | failed
	Detail string `json:"detail,omitempty"`
}

type readyResponse struct {
	Status  string       `json:"status"` // ready | not_ready
	Version string       `json:"version"`
	Env     string       `json:"env"`
	Checks  []readyCheck `json:"checks"`
}

// handleReadyz reports readiness with live dependency probes: the data
// directory and audit file must be writable, and a configured engine binary
// must resolve to an executable path. Disabled optional dependencies (no
// ENGINE_BIN / AUDIT_FILE / API_KEYS) are reported as status "disabled" and do
// not fail readiness. It returns 503 with status "not_ready" when any check fails.
func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	checks := []readyCheck{
		s.checkDataDir(),
		s.checkAuditFile(),
		s.checkEngine(),
		s.checkAuth(),
	}
	resp := readyResponse{Status: "ready", Version: s.cfg.Version, Env: s.cfg.Env, Checks: checks}
	code := http.StatusOK
	for _, c := range checks {
		if !c.OK {
			resp.Status = "not_ready"
			code = http.StatusServiceUnavailable
			break
		}
	}
	writeJSON(w, code, resp)
}

func (s *Server) checkDataDir() readyCheck {
	c := readyCheck{Name: "data_dir", Status: "failed", Detail: "data directory is not writable"}
	dir := s.cfg.DataDir
	if dir == "" {
		dir = "data"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return c
	}
	f, err := os.CreateTemp(dir, ".readyz-*")
	if err != nil {
		return c
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return c
	}
	if err := os.Remove(name); err != nil {
		return c
	}
	c.OK = true
	c.Status = "ok"
	c.Detail = "writable"
	return c
}

func (s *Server) checkAuditFile() readyCheck {
	if s.cfg.AuditFile == "" {
		return readyCheck{Name: "audit", OK: true, Status: "disabled", Detail: "AUDIT_FILE not configured"}
	}
	c := readyCheck{Name: "audit", Status: "failed", Detail: "audit file is not writable"}
	f, err := os.OpenFile(s.cfg.AuditFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return c
	}
	if err := f.Close(); err != nil {
		return c
	}
	c.OK = true
	c.Status = "ok"
	c.Detail = "writable"
	return c
}

func (s *Server) checkEngine() readyCheck {
	if s.bt == nil {
		return readyCheck{Name: "engine", OK: true, Status: "disabled", Detail: "ENGINE_BIN not configured; compute endpoints return 503"}
	}
	c := readyCheck{Name: "engine", Status: "ok", OK: true, Detail: "configured"}
	if hc, ok := s.bt.(HealthChecker); ok {
		if err := hc.CheckHealth(); err != nil {
			c.OK = false
			c.Status = "failed"
			c.Detail = "engine binary is not executable"
		}
	}
	return c
}

func (s *Server) checkAuth() readyCheck {
	if s.auth.Enabled() {
		return readyCheck{Name: "auth", OK: true, Status: "ok", Detail: "API key required"}
	}
	return readyCheck{Name: "auth", OK: true, Status: "disabled", Detail: "API_KEYS not configured; /api/* is unauthenticated"}
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{
		"name":                "MarketPulse API",
		"version":             s.cfg.Version,
		"env":                 s.cfg.Env,
		"execution":           "paper-only",
		"backtest_enabled":    s.bt != nil,
		"regime_enabled":      s.regime != nil,
		"walkforward_enabled": s.walkforward != nil,
		"payoff_enabled":      s.payoff != nil,
		"indicators_enabled":  s.indicators != nil,
		"auth_enabled":        s.auth.Enabled(),
	}
	if p, ok := principalFrom(r); ok {
		body["actor"] = p.Actor
		body["scope"] = string(p.Scope)
	}
	writeJSON(w, http.StatusOK, body)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
