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
	// TrustedProxies is an optional comma-separated list of reverse-proxy IPs or
	// CIDRs whose X-Forwarded-For header is trusted for client source resolution
	// (env: TRUSTED_PROXIES). Empty ignores forwarded headers.
	TrustedProxies string
	// AllowMultiTenant enables creating more than one workspace and using the
	// PostgreSQL tenant-scoped account/assistant APIs. When false (default) the
	// deployment is fail-closed single-tenant: self-service registration stops
	// once the sole workspace exists and additional workspace creation is
	// rejected. File-backed research stores are rooted per workspace at
	// DATA_DIR/tenants/<tenant_id> for account-backed requests; with
	// AllowMultiTenant=true, file-backed endpoints require a workspace-bound
	// session or managed API key and fail closed for unbound/static keys
	// (env: ALLOW_MULTI_TENANT, default false).
	AllowMultiTenant bool
	// DatabaseURL enables PostgreSQL-backed accounts and the assistant store
	// (env: DATABASE_URL, e.g. postgres://user:pass@host:5432/db?sslmode=disable).
	// Empty disables /api/v1/account/* and /api/v1/assistant/* with 503.
	DatabaseURL string
	// OllamaURL is the optional local Ollama base URL for assistant replies
	// (env: OLLAMA_URL). Empty makes the assistant use safe fallback replies.
	OllamaURL string
	// OllamaModel is the Ollama model used for assistant chat (env: OLLAMA_MODEL,
	// default qwen2.5:7b).
	OllamaModel string
	// STTURL is the optional speech-to-text service base URL for assistant
	// transcription (env: STT_URL). Empty disables transcription with 503.
	STTURL string
	// AccountSessionTTL bounds account session lifetime (env: ACCOUNT_SESSION_TTL,
	// Go duration, default 720h).
	AccountSessionTTL time.Duration
	// LLMTimeout bounds one Ollama chat call (env: LLM_TIMEOUT, Go duration, default 60s).
	LLMTimeout time.Duration
	// STTTimeout bounds one speech-to-text call (env: STT_TIMEOUT, Go duration, default 120s).
	STTTimeout time.Duration
	// WebDir is the optional directory containing the built web SPA (index.html
	// + assets). When set, non-/api GET requests are served from it with SPA
	// fallback to index.html (env: WEB_DIR). Empty disables static hosting.
	WebDir string
}

func Load() Config {
	return Config{
		Port:              getenv("PORT", "8080"),
		Env:               getenv("APP_ENV", "development"),
		Version:           getenv("APP_VERSION", "0.1.0-dev"),
		AuditFile:         getenv("AUDIT_FILE", "audit.jsonl"),
		DataDir:           getenv("DATA_DIR", "data"),
		EngineBin:         getenv("ENGINE_BIN", ""),
		EngineTimeout:     getenvDuration("ENGINE_TIMEOUT", 10*time.Second),
		APIKeys:           getenv("API_KEYS", ""),
		TrustedProxies:    getenv("TRUSTED_PROXIES", ""),
		AllowMultiTenant:  getenvBool("ALLOW_MULTI_TENANT", false),
		DatabaseURL:       getenv("DATABASE_URL", ""),
		OllamaURL:         getenv("OLLAMA_URL", ""),
		OllamaModel:       getenv("OLLAMA_MODEL", "qwen2.5:7b"),
		STTURL:            getenv("STT_URL", ""),
		AccountSessionTTL: getenvDuration("ACCOUNT_SESSION_TTL", 30*24*time.Hour),
		LLMTimeout:        getenvDuration("LLM_TIMEOUT", 60*time.Second),
		STTTimeout:        getenvDuration("STT_TIMEOUT", 120*time.Second),
		WebDir:            getenv("WEB_DIR", ""),
	}
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getenvBool(key string, fallback bool) bool {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback
	}
	switch raw {
	case "1", "true", "TRUE", "True", "yes", "YES", "on", "ON":
		return true
	case "0", "false", "FALSE", "False", "no", "NO", "off", "OFF":
		return false
	default:
		return fallback
	}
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
