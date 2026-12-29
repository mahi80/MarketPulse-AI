// Package httpapi wires the HTTP surface of the MarketPulse API.
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/assistant"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/auth"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/filelock"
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
	cfg            config.Config
	log            *slog.Logger
	audit          *audit.Logger
	auth           *auth.Authenticator
	bt             Backtester
	regime         RegimeEngine
	walkforward    WalkForwardEngine
	payoff         PayoffEngine
	indicators     IndicatorEngine
	playbooks      *playbook.Registry
	dataDir        string
	rootStores     *tenantStoreSet
	bars           *bars.Store
	ingest         *ingest.Service
	fills          *fills.Service
	runs           *runs.Store
	journal        *journal.Store
	reviews        *reviews.Store
	watchlists     *watchlists.Store
	db             *sql.DB
	accounts       AccountStore
	assistant      AssistantService
	chat           assistant.ChatClient
	stt            assistant.Transcriber
	holidays       map[string]bool
	calendar       *marketcal.Calendar
	instruments    *instruments.Store
	now            func() time.Time
	mux            *http.ServeMux
	writerLock     *filelock.Lock
	loginLimiter   *rateLimiter
	registerLimit  *rateLimiter
	trustedProxies []*net.IPNet
	tenantCache    tenantInventoryCache
	tenantScopesMu sync.Mutex
	tenantScopes   map[string]*tenantStoreSet
}

// New builds the HTTP server. bt may be nil, in which case POST /api/v1/backtests
// responds 503 until an engine is configured. When bt also implements RegimeEngine,
// WalkForwardEngine, PayoffEngine or IndicatorEngine (as *engine.Client does),
// POST /api/v1/regime, POST /api/v1/walkforward, POST /api/v1/payoff and
// POST /api/v1/indicators are enabled too. Local persistence (bars, runs,
// journal, reviews, watchlists, instruments, tradebooks, receipts) is rooted at
// cfg.DataDir (default "data"). Account-backed requests are confined to
// cfg.DataDir/tenants/<tenant_id> derived from a verified session, managed API
// key, or sole-workspace inventory; only the legacy no-account single-user mode
// uses the unscoped cfg.DataDir root stores.
//
// cfg.APIKeys enables API-key authentication on /api/* (see internal/auth). An
// invalid API_KEYS value is an error, and APP_ENV=production requires at least
// one configured key.
func New(cfg config.Config, log *slog.Logger, aud *audit.Logger, bt Backtester) (*Server, error) {
	authn, err := auth.ParseKeys(cfg.APIKeys)
	if err != nil {
		return nil, err
	}
	trustedProxies, err := parseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		if log != nil {
			log.Error("trusted_proxies_invalid", "err", err)
		}
		return nil, errors.New("invalid TRUSTED_PROXIES configuration")
	}
	if strings.EqualFold(strings.TrimSpace(cfg.Env), "production") && !authn.Enabled() {
		return nil, errors.New("API_KEYS is required when APP_ENV=production")
	}
	if cfg.WebDir != "" {
		if st, err := os.Stat(filepath.Join(cfg.WebDir, "index.html")); err != nil || st.IsDir() {
			return nil, errors.New("WEB_DIR must contain index.html")
		}
	}
	dataDir := cfg.DataDir
	if dataDir == "" {
		dataDir = "data"
	}
	lock, err := filelock.Acquire(filepath.Join(dataDir, ".write.lock"))
	if err != nil {
		if log != nil {
			log.Error("single_writer_lock_failed", "data_dir", dataDir, "err", err)
		}
		return nil, errors.New("single-writer lock unavailable: another API process is using DATA_DIR")
	}
	keepLock := false
	defer func() {
		if !keepLock {
			_ = lock.Release()
		}
	}()
	now := time.Now()
	cleanupStoreTemps(dataDir, now, log)
	cleanupTenantStoreTemps(dataDir, now, log)
	holidays, err := quality.LoadHolidays(filepath.Join(dataDir, "holidays.txt"))
	if err != nil && log != nil {
		log.Error("holidays_load_failed", "err", err)
	}
	cal := marketcal.New(holidays)
	rootStores := buildStoreSet(dataDir, cal, aud)
	s := &Server{
		cfg:            cfg,
		log:            log,
		audit:          aud,
		auth:           authn,
		bt:             bt,
		playbooks:      playbook.Default(),
		dataDir:        dataDir,
		rootStores:     rootStores,
		bars:           rootStores.bars,
		runs:           rootStores.runs,
		fills:          rootStores.fills,
		journal:        rootStores.journal,
		reviews:        rootStores.reviews,
		watchlists:     rootStores.watchlists,
		holidays:       holidays,
		calendar:       cal,
		instruments:    rootStores.instruments,
		ingest:         rootStores.ingest,
		now:            time.Now,
		mux:            http.NewServeMux(),
		writerLock:     lock,
		loginLimiter:   newRateLimiter(5, 15*time.Minute, 30*time.Second, 15*time.Minute),
		registerLimit:  newRateLimiter(5, 15*time.Minute, 30*time.Second, 15*time.Minute),
		trustedProxies: trustedProxies,
		tenantCache:    tenantInventoryCache{ttl: defaultTenantPolicyCacheTTL},
		tenantScopes:   map[string]*tenantStoreSet{},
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
	var chatClient assistant.ChatClient
	if strings.TrimSpace(cfg.OllamaURL) != "" {
		model := cfg.OllamaModel
		if strings.TrimSpace(model) == "" {
			model = "qwen2.5:7b"
		}
		chatClient = assistant.NewOllamaClient(cfg.OllamaURL, model, cfg.LLMTimeout)
	}
	var sttClient assistant.Transcriber
	if strings.TrimSpace(cfg.STTURL) != "" {
		sttClient = assistant.NewSTTClient(cfg.STTURL, cfg.STTTimeout)
	}
	s.chat = chatClient
	s.stt = sttClient
	if strings.TrimSpace(cfg.DatabaseURL) != "" {
		db, err := sql.Open("pgx", cfg.DatabaseURL)
		if err != nil {
			if log != nil {
				log.Error("database_open_failed", "err", err)
			}
			return nil, errors.New("invalid DATABASE_URL configuration")
		}
		db.SetMaxOpenConns(10)
		db.SetMaxIdleConns(5)
		db.SetConnMaxLifetime(30 * time.Minute)
		pingCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		pingErr := db.PingContext(pingCtx)
		cancel()
		if pingErr != nil {
			_ = db.Close()
			if log != nil {
				log.Error("database_connect_failed", "err", pingErr)
			}
			return nil, errors.New("database connection failed")
		}
		accStore, err := accounts.NewWithOptions(db, accounts.Options{
			SessionTTL:   cfg.AccountSessionTTL,
			SingleTenant: !cfg.AllowMultiTenant,
		})
		if err != nil {
			_ = db.Close()
			if log != nil {
				log.Error("accounts_migrate_failed", "err", err)
			}
			return nil, errors.New("accounts schema migration failed")
		}
		legacyKeys := make([]accounts.LegacyAPIKey, 0, len(authn.Descriptors()))
		for _, d := range authn.Descriptors() {
			legacyKeys = append(legacyKeys, accounts.LegacyAPIKey{Actor: d.Actor, Scope: string(d.Scope), SecretHash: d.HashHex})
		}
		if err := accStore.ImportLegacyServiceKeys(context.Background(), legacyKeys); err != nil {
			_ = db.Close()
			if log != nil {
				log.Error("legacy_api_key_migration_failed", "err", err)
			}
			return nil, errors.New("legacy API_KEYS migration into accounts database failed")
		}
		if !cfg.AllowMultiTenant {
			count, err := accStore.CountTenants(context.Background())
			if err != nil {
				_ = db.Close()
				if log != nil {
					log.Error("tenant_policy_check_failed", "err", err)
				}
				return nil, errors.New("single-tenant policy check failed")
			}
			if count > 1 {
				_ = db.Close()
				if log != nil {
					log.Error("tenant_policy_violation", "tenants", count)
				}
				return nil, errors.New("single-tenant mode refuses a database with multiple workspaces; set ALLOW_MULTI_TENANT=true to enable tenant-scoped multi-workspace operation")
			}
		}
		assistantStore, err := assistant.NewStore(db)
		if err != nil {
			_ = db.Close()
			if log != nil {
				log.Error("assistant_migrate_failed", "err", err)
			}
			return nil, errors.New("assistant schema migration failed")
		}
		s.db = db
		s.accounts = accStore
		s.assistant = assistant.NewService(assistantStore, chatClient, sttClient)
	}
	if err := s.ingest.Recover(); err != nil {
		if log != nil {
			log.Error("ingest_recovery_failed", "err", err)
		}
		return nil, errors.New("incomplete ingestion recovery failed; inspect ingest-journal RECOVERY_REQUIRED records before restarting")
	}
	if err := s.recoverTenantStoreSets(); err != nil {
		if log != nil {
			log.Error("tenant_ingest_recovery_failed", "err", err)
		}
		return nil, errors.New("incomplete tenant ingestion recovery failed; inspect tenants/*/ingest-journal RECOVERY_REQUIRED records before restarting")
	}
	s.routes()
	keepLock = true
	return s, nil
}

// Close releases the PostgreSQL handle and the single-writer DATA_DIR lock.
func (s *Server) Close() error {
	var err error
	if s.db != nil {
		err = s.db.Close()
	}
	if s.writerLock != nil {
		if lerr := s.writerLock.Release(); err == nil {
			err = lerr
		}
	}
	return err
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

	s.mux.HandleFunc("POST /api/v1/account/register", s.handleAccountRegister)
	s.mux.HandleFunc("POST /api/v1/account/login", s.handleAccountLogin)
	s.mux.HandleFunc("POST /api/v1/account/logout", s.handleAccountLogout)
	s.mux.HandleFunc("GET /api/v1/account/me", s.handleAccountMe)
	s.mux.HandleFunc("POST /api/v1/account/tenants", s.handleTenantCreate)
	s.mux.HandleFunc("POST /api/v1/account/switch-tenant", s.handleTenantSwitch)
	s.mux.HandleFunc("GET /api/v1/account/members", s.handleMemberList)
	s.mux.HandleFunc("POST /api/v1/account/members", s.handleMemberAdd)
	s.mux.HandleFunc("PUT /api/v1/account/members/{userId}", s.handleMemberUpdate)
	s.mux.HandleFunc("DELETE /api/v1/account/members/{userId}", s.handleMemberDelete)
	s.mux.HandleFunc("GET /api/v1/account/api-keys", s.handleAPIKeyList)
	s.mux.HandleFunc("POST /api/v1/account/api-keys", s.handleAPIKeyCreate)
	s.mux.HandleFunc("POST /api/v1/account/api-keys/{id}/revoke", s.handleAPIKeyRevoke)
	s.mux.HandleFunc("POST /api/v1/account/api-keys/{id}/rotate", s.handleAPIKeyRotate)

	s.mux.HandleFunc("GET /api/v1/assistant/conversations", s.handleAssistantConversationList)
	s.mux.HandleFunc("POST /api/v1/assistant/conversations", s.handleAssistantConversationCreate)
	s.mux.HandleFunc("GET /api/v1/assistant/conversations/{id}", s.handleAssistantConversationGet)
	s.mux.HandleFunc("DELETE /api/v1/assistant/conversations/{id}", s.handleAssistantConversationDelete)
	s.mux.HandleFunc("POST /api/v1/assistant/conversations/{id}/messages", s.handleAssistantMessageSend)
	s.mux.HandleFunc("POST /api/v1/assistant/messages", s.handleAssistantMessageSend)
	s.mux.HandleFunc("POST /api/v1/assistant/messages/{id}/feedback", s.handleAssistantFeedbackSubmit)
	s.mux.HandleFunc("GET /api/v1/assistant/memory", s.handleAssistantMemoryList)
	s.mux.HandleFunc("POST /api/v1/assistant/memory", s.handleAssistantMemoryCreate)
	s.mux.HandleFunc("PUT /api/v1/assistant/memory/{id}", s.handleAssistantMemoryUpdate)
	s.mux.HandleFunc("DELETE /api/v1/assistant/memory/{id}", s.handleAssistantMemoryDelete)
	s.mux.HandleFunc("POST /api/v1/assistant/transcribe", s.handleAssistantTranscribe)

	if s.cfg.WebDir != "" {
		s.mux.HandleFunc("GET /", s.handleSPA)
	}
}

// Handler returns the root handler with middleware applied.
func (s *Server) Handler() http.Handler {
	var h http.Handler = s.mux
	h = s.tenantPolicy(h)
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
	probeCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	checks := []readyCheck{
		s.checkDataDir(),
		s.checkAuditFile(),
		s.checkEngine(),
		s.checkAuth(),
		s.checkDatabase(probeCtx),
		s.checkLLM(probeCtx),
		s.checkSTT(probeCtx),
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
	if s.audit != nil && !s.audit.Healthy() {
		return readyCheck{Name: "audit", Status: "failed", Detail: "an audit append failed; inspect logs and repair audit storage before restarting"}
	}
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

func (s *Server) checkDatabase(ctx context.Context) readyCheck {
	if s.db == nil {
		return readyCheck{Name: "database", OK: true, Status: "disabled", Detail: "DATABASE_URL not configured; accounts and assistant return 503"}
	}
	c := readyCheck{Name: "database", Status: "ok", OK: true, Detail: "connected"}
	if err := s.db.PingContext(ctx); err != nil {
		c.OK = false
		c.Status = "failed"
		c.Detail = "database unreachable"
	}
	return c
}

func (s *Server) checkLLM(ctx context.Context) readyCheck {
	if s.chat == nil {
		return readyCheck{Name: "llm", OK: true, Status: "disabled", Detail: "OLLAMA_URL not configured; assistant uses safe fallback replies"}
	}
	c := readyCheck{Name: "llm", Status: "ok", OK: true, Detail: "configured"}
	if err := s.chat.Health(ctx); err != nil {
		c.OK = false
		c.Status = "failed"
		c.Detail = "model endpoint unreachable"
	}
	return c
}

func (s *Server) checkSTT(ctx context.Context) readyCheck {
	if s.stt == nil {
		return readyCheck{Name: "stt", OK: true, Status: "disabled", Detail: "STT_URL not configured; transcription returns 503"}
	}
	c := readyCheck{Name: "stt", Status: "ok", OK: true, Detail: "configured"}
	if err := s.stt.Health(ctx); err != nil {
		c.OK = false
		c.Status = "failed"
		c.Detail = "speech-to-text service unreachable"
	}
	return c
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
		"accounts_enabled":    s.accounts != nil,
		"assistant_enabled":   s.assistant != nil,
		"llm_configured":      s.chat != nil,
		"stt_enabled":         s.stt != nil,
	}
	if s.chat != nil {
		body["llm_model"] = s.cfg.OllamaModel
	}
	if s.assistant != nil {
		body["prompt_version"] = assistant.PromptVersion
	}
	if p, ok := principalFrom(r); ok {
		body["actor"] = p.Actor
		body["scope"] = string(p.Scope)
	}
	if ac, ok := accountFrom(r); ok {
		body["account_actor"] = ac.User.Email
		body["tenant_id"] = ac.Tenant.ID
		body["tenant_name"] = ac.Tenant.Name
		body["tenant_role"] = ac.Role
	}
	writeJSON(w, http.StatusOK, body)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
