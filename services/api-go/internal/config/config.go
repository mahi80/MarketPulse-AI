// Package config loads runtime configuration from the environment.
package config

import "os"

type Config struct {
	// Port is the HTTP listen port (env: PORT, default 8080).
	Port string
	// Env is the deployment environment: development | staging | production (env: APP_ENV).
	Env string
	// Version is the build version string exposed on /api/v1/meta (env: APP_VERSION).
	Version string
	// AuditFile is the append-only JSONL audit log path (env: AUDIT_FILE).
	AuditFile string
}

func Load() Config {
	return Config{
		Port:      getenv("PORT", "8080"),
		Env:       getenv("APP_ENV", "development"),
		Version:   getenv("APP_VERSION", "0.1.0-dev"),
		AuditFile: getenv("AUDIT_FILE", "audit.jsonl"),
	}
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
