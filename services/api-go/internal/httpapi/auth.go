package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/auth"
)

type authContextKey struct{}
type principalTenantContextKey struct{}

// principalFrom returns the authenticated API-key principal attached by requireAuth.
func principalFrom(r *http.Request) (auth.Principal, bool) {
	if r == nil {
		return auth.Principal{}, false
	}
	p, ok := r.Context().Value(authContextKey{}).(auth.Principal)
	return p, ok
}

func principalTenantFrom(r *http.Request) string {
	if r == nil {
		return ""
	}
	id, _ := r.Context().Value(principalTenantContextKey{}).(string)
	return id
}

// attachPrincipal stores the API-key principal and, for workspace-bound keys,
// the server-verified tenant derived from the key record.
func attachPrincipal(r *http.Request, p auth.Principal, tenantID string) *http.Request {
	ctx := context.WithValue(r.Context(), authContextKey{}, p)
	if tenantID != "" {
		ctx = context.WithValue(ctx, principalTenantContextKey{}, tenantID)
	}
	return r.WithContext(ctx)
}

// tenantIDFor returns the server-derived workspace ID for the authenticated
// request identity, or "" when the caller is an unauthenticated/static key with
// no workspace binding. Callers must never source tenant IDs from request data.
func tenantIDFor(r *http.Request) string {
	if ac, ok := accountFrom(r); ok && strings.TrimSpace(ac.Tenant.ID) != "" {
		return ac.Tenant.ID
	}
	if id := principalTenantFrom(r); id != "" {
		return id
	}
	return resolvedTenantIDFrom(r)
}

// actorFor returns the actor attributed to request-driven audit events and
// stored records: the API key actor when API-key auth is active, else the
// signed-in account email, else "api".
func actorFor(r *http.Request) string {
	if p, ok := principalFrom(r); ok && strings.TrimSpace(p.Actor) != "" {
		return p.Actor
	}
	if ac, ok := accountFrom(r); ok && strings.TrimSpace(ac.User.Email) != "" {
		return ac.User.Email
	}
	return "api"
}

// isAPIPath reports whether path is part of the protected API surface. Health
// probes (/healthz, /readyz) stay public so orchestrators can observe the
// process without credentials.
func isAPIPath(path string) bool {
	return path == "/api" || strings.HasPrefix(path, "/api/")
}

// publicAccountPath reports endpoints that must be reachable without an API key
// or session so users can sign up and sign in when API_KEYS is configured.
func publicAccountPath(path string) bool {
	return path == "/api/v1/account/register" || path == "/api/v1/account/login"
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

// sessionCanMutate enforces viewer read-only access while still letting a
// viewer manage their own session/workspace membership (logout, switch tenant,
// or create a new workspace where they become owner).
func sessionCanMutate(role, path string) bool {
	if accounts.CanWrite(role) {
		return true
	}
	switch path {
	case "/api/v1/account/logout", "/api/v1/account/switch-tenant", "/api/v1/account/tenants":
		return true
	default:
		return false
	}
}

// resolveSession validates the mp_session cookie, if present, against the
// account store. Missing, invalid or expired cookies return ok=false.
func (s *Server) resolveSession(r *http.Request) (accounts.AuthContext, string, bool) {
	if s.accounts == nil {
		return accounts.AuthContext{}, "", false
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return accounts.AuthContext{}, "", false
	}
	ac, err := s.accounts.SessionByToken(r.Context(), c.Value)
	if err != nil {
		return accounts.AuthContext{}, "", false
	}
	return ac, c.Value, true
}

func attachAccount(r *http.Request, ac accounts.AuthContext, token string) *http.Request {
	ctx := context.WithValue(r.Context(), accountContextKey{}, ac)
	ctx = context.WithValue(ctx, sessionTokenContextKey{}, token)
	return r.WithContext(ctx)
}

// requireAuth enforces authentication on /api/* when API_KEYS is configured:
// either a valid API key (existing behavior, scopes enforced) or a valid
// account session cookie (role-aware write guard). Public account signup/login
// remain reachable when API keys are enabled. When API_KEYS is disabled, a
// valid session cookie is still attached so account/assistant endpoints can
// identify the caller.
func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if publicAccountPath(r.URL.Path) || !isAPIPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if s.auth.Enabled() {
			token, present := credentialToken(r)
			if present {
				principal, ok := s.auth.Authenticate(token)
				managedTenant := ""
				if !ok {
					kp, managed, err := s.authenticateManagedKey(r.Context(), token)
					if err != nil {
						writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "API key verification temporarily unavailable", "code": "api_key_store_unavailable"})
						return
					}
					if managed {
						if !s.enforceManagedKeyTenant(w, r, kp) {
							return
						}
						principal = principalFromManagedKey(kp)
						managedTenant = kp.TenantID
						ok = true
					}
				}
				if !ok {
					_ = s.appendAudit("anonymous", "api_key_auth_failed", "source="+s.clientSource(r)+" method="+r.Method+" path="+r.URL.Path)
					w.Header().Set("WWW-Authenticate", `Bearer realm="marketpulse"`)
					writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid API key"})
					return
				}
				if !safeMethod(r.Method) && !principal.CanWrite() {
					writeJSON(w, http.StatusForbidden, map[string]any{"error": "API key is read-only"})
					return
				}
				next.ServeHTTP(w, attachPrincipal(r, principal, managedTenant))
				return
			}
			if ac, raw, ok := s.resolveSession(r); ok {
				if !safeMethod(r.Method) && !sessionCanMutate(ac.Role, r.URL.Path) {
					writeJSON(w, http.StatusForbidden, map[string]any{"error": "viewer role is read-only"})
					return
				}
				next.ServeHTTP(w, attachAccount(r, ac, raw))
				return
			}
			if _, err := r.Cookie(sessionCookieName); err == nil {
				_ = s.appendAudit("anonymous", "session_invalid", "source="+s.clientSource(r)+" method="+r.Method+" path="+r.URL.Path)
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid session"})
				return
			}
			w.Header().Set("WWW-Authenticate", `Bearer realm="marketpulse"`)
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "missing API key"})
			return
		}
		// API_KEYS is not configured (static auth disabled), but managed database
		// API keys still authenticate if the caller presents a credential.
		if token, present := credentialToken(r); present {
			if _, hasStore := s.apiKeyService(); hasStore {
				kp, managed, err := s.authenticateManagedKey(r.Context(), token)
				if err != nil {
					writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "API key verification temporarily unavailable", "code": "api_key_store_unavailable"})
					return
				}
				if managed {
					if !s.enforceManagedKeyTenant(w, r, kp) {
						return
					}
					principal := principalFromManagedKey(kp)
					if !safeMethod(r.Method) && !principal.CanWrite() {
						writeJSON(w, http.StatusForbidden, map[string]any{"error": "API key is read-only"})
						return
					}
					next.ServeHTTP(w, attachPrincipal(r, principal, kp.TenantID))
					return
				}
				_ = s.appendAudit("anonymous", "api_key_auth_failed", "source="+s.clientSource(r)+" method="+r.Method+" path="+r.URL.Path)
				w.Header().Set("WWW-Authenticate", `Bearer realm="marketpulse"`)
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid API key"})
				return
			}
		}
		if ac, raw, ok := s.resolveSession(r); ok {
			if !safeMethod(r.Method) && !sessionCanMutate(ac.Role, r.URL.Path) {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "viewer role is read-only"})
				return
			}
			r = attachAccount(r, ac, raw)
		}
		next.ServeHTTP(w, r)
	})
}
