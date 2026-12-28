package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/auth"
)

type authContextKey struct{}

// principalFrom returns the authenticated principal attached by requireAuth.
func principalFrom(r *http.Request) (auth.Principal, bool) {
	if r == nil {
		return auth.Principal{}, false
	}
	p, ok := r.Context().Value(authContextKey{}).(auth.Principal)
	return p, ok
}

// actorFor returns the actor attributed to request-driven audit events and
// stored records: the API key actor when authentication is active, else "api".
func actorFor(r *http.Request) string {
	if p, ok := principalFrom(r); ok && strings.TrimSpace(p.Actor) != "" {
		return p.Actor
	}
	return "api"
}

// isAPIPath reports whether path is part of the protected API surface. Health
// probes (/healthz, /readyz) stay public so orchestrators can observe the
// process without credentials.
func isAPIPath(path string) bool {
	return path == "/api" || strings.HasPrefix(path, "/api/")
}

// credentialToken extracts the caller token. present is false only when no
// credential was supplied; a malformed Authorization header yields present=true
// with an empty token, which never authenticates.
func credentialToken(r *http.Request) (token string, present bool) {
	if authz := r.Header.Get("Authorization"); authz != "" {
		parts := strings.Fields(authz)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			return "", true
		}
		return parts[1], true
	}
	if key := strings.TrimSpace(r.Header.Get("X-API-Key")); key != "" {
		return key, true
	}
	return "", false
}

func safeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}

// requireAuth enforces API-key authentication on /api/* when API_KEYS is
// configured. Missing or invalid credentials return 401, and read-scope keys
// calling a state-changing method return 403. Health probes and unknown
// non-API paths pass through untouched.
func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.auth.Enabled() || !isAPIPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		token, present := credentialToken(r)
		if !present {
			w.Header().Set("WWW-Authenticate", `Bearer realm="marketpulse"`)
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "missing API key"})
			return
		}
		principal, ok := s.auth.Authenticate(token)
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="marketpulse"`)
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid API key"})
			return
		}
		if !safeMethod(r.Method) && !principal.CanWrite() {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "API key is read-only"})
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), authContextKey{}, principal)))
	})
}
