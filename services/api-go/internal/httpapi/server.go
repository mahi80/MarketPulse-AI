// Package httpapi wires the HTTP surface of the MarketPulse API.
package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
)

type Server struct {
	cfg   config.Config
	log   *slog.Logger
	audit *audit.Logger
	mux   *http.ServeMux
}

func New(cfg config.Config, log *slog.Logger, aud *audit.Logger) *Server {
	s := &Server{cfg: cfg, log: log, audit: aud, mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /readyz", s.handleReadyz)
	s.mux.HandleFunc("GET /api/v1/meta", s.handleMeta)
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
		"name":      "MarketPulse API",
		"version":   s.cfg.Version,
		"env":       s.cfg.Env,
		"execution": "paper-only",
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
