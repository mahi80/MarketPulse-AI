// Package config loads runtime configuration from the environment.
package config

import (
	"os"
	"time"
)

type Config struct {
	// Port is the HTTP listen port (env: PORT, default 8080).
	Port string
	// Env is the deployment environment: development | staging | production (env: APP_ENV).
	Env string
	// Version is the build version string exposed on /api/v1/meta (env: APP_VERSION).
	Version string
	// AuditFile is the append-only JSONL audit log path (env: AUDIT_FILE).
	AuditFile string
	// DataDir is the root directory for local persistence: bars/ and runs/
	// subdirectories live under it (env: DATA_DIR, default "data").
	DataDir string
	// EngineBin is the path to the Rust `mp-engine` binary. Empty disables
	// POST /api/v1/backtests (env: ENGINE_BIN).
	EngineBin string
	// EngineTimeout bounds one engine call (env: ENGINE_TIMEOUT, Go duration, default 10s).
	EngineTimeout time.Duration
	// APIKeys configures API-key authentication for /api/* (env: API_KEYS).
	// Comma-separated actor:scope:secret entries; empty disables auth outside production.
	APIKeys string
}

func Load() Config {
	return Config{
		Port:          getenv("PORT", "8080"),
		Env:           getenv("APP_ENV", "development"),
		Version:       getenv("APP_VERSION", "0.1.0-dev"),
		AuditFile:     getenv("AUDIT_FILE", "audit.jsonl"),
		DataDir:       getenv("DATA_DIR", "data"),
		EngineBin:     getenv("ENGINE_BIN", ""),
		EngineTimeout: getenvDuration("ENGINE_TIMEOUT", 10*time.Second),
		APIKeys:       getenv("API_KEYS", ""),
	}
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getenvDuration(key string, fallback time.Duration) time.Duration {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}
