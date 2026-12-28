// MarketPulse API — Go entrypoint.
//
// HTTP edge for the platform: health/meta endpoints plus POST /api/v1/backtests,
// which delegates compute to the Rust `mp-engine` sidecar (ENGINE_BIN).
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/httpapi"
)

func main() {
	cfg := config.Load()

	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)

	auditFile, err := os.OpenFile(cfg.AuditFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		log.Error("open_audit_file", "path", cfg.AuditFile, "err", err)
		os.Exit(1)
	}
	defer auditFile.Close()
	aud := audit.New(auditFile)

	var bt httpapi.Backtester
	if cfg.EngineBin != "" {
		bt = engine.New(cfg.EngineBin, cfg.EngineTimeout)
		log.Info("engine_configured", "bin", cfg.EngineBin, "timeout", cfg.EngineTimeout.String())
	} else {
		log.Warn("engine_not_configured", "hint", "set ENGINE_BIN to enable POST /api/v1/backtests")
	}

	api, err := httpapi.New(cfg, log, aud, bt)
	if err != nil {
		log.Error("api_config_invalid", "err", err)
		os.Exit(1)
	}
	defer func() { _ = api.Close() }()
	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	if err := aud.Append(audit.Event{
		Actor:  "system",
		Action: "server_started",
		Detail: "env=" + cfg.Env + " version=" + cfg.Version + " port=" + cfg.Port,
	}); err != nil {
		log.Error("audit_append_failed", "action", "server_started", "err", err)
		os.Exit(1)
	}
	log.Info("server_started", "port", cfg.Port, "env", cfg.Env, "version", cfg.Version)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			log.Error("server_failed", "err", err)
			os.Exit(1)
		}
	case <-ctx.Done():
		log.Info("shutdown_signal_received")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("graceful_shutdown_failed", "err", err)
	}
	if err := aud.Append(audit.Event{Actor: "system", Action: "server_stopped"}); err != nil {
		log.Error("audit_append_failed", "action", "server_stopped", "err", err)
	}
	log.Info("server_stopped")
}
