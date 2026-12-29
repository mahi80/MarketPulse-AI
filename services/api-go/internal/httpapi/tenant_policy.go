package httpapi

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
)

const defaultTenantPolicyCacheTTL = 5 * time.Second

// tenantInventory is implemented by the PostgreSQL account store to expose
// workspace counts for the fail-closed single-tenant deployment guard.
type tenantInventory interface {
	CountTenants(ctx context.Context) (int, error)
	SoleTenantID(ctx context.Context) (string, error)
}

// tenantInventoryCache avoids a workspace-policy database query on every
// request while keeping fail-closed behavior: only successful results are
// cached, entries expire after ttl, and mutation paths invalidate immediately.
type tenantInventoryCache struct {
	mu           sync.Mutex
	ttl          time.Duration
	gen          uint64
	countSet     bool
	countVal     int
	countExpires time.Time
	soleSet      bool
	soleVal      string
	soleExpires  time.Time
}

func (c *tenantInventoryCache) ttlOrDefault() time.Duration {
	if c.ttl <= 0 {
		return defaultTenantPolicyCacheTTL
	}
	return c.ttl
}

func (c *tenantInventoryCache) invalidate() {
	c.mu.Lock()
	c.gen++
	c.countSet = false
	c.soleSet = false
	c.mu.Unlock()
}

func (s *Server) invalidateTenantPolicyCache() {
	if s != nil {
		s.tenantCache.invalidate()
	}
}

func (s *Server) cachedTenantCount(ctx context.Context, inv tenantInventory) (int, error) {
	now := time.Now()
	s.tenantCache.mu.Lock()
	if s.tenantCache.countSet && now.Before(s.tenantCache.countExpires) {
		v := s.tenantCache.countVal
		s.tenantCache.mu.Unlock()
		return v, nil
	}
	gen := s.tenantCache.gen
	s.tenantCache.mu.Unlock()

	count, err := inv.CountTenants(ctx)
	if err != nil {
		return 0, err
	}
	s.tenantCache.mu.Lock()
	if s.tenantCache.gen == gen {
		s.tenantCache.countSet = true
		s.tenantCache.countVal = count
		s.tenantCache.countExpires = time.Now().Add(s.tenantCache.ttlOrDefault())
	}
	s.tenantCache.mu.Unlock()
	return count, nil
}

func (s *Server) cachedSoleTenantID(ctx context.Context, inv tenantInventory) (string, error) {
	now := time.Now()
	s.tenantCache.mu.Lock()
	if s.tenantCache.soleSet && now.Before(s.tenantCache.soleExpires) {
		v := s.tenantCache.soleVal
		s.tenantCache.mu.Unlock()
		return v, nil
	}
	gen := s.tenantCache.gen
	s.tenantCache.mu.Unlock()

	id, err := inv.SoleTenantID(ctx)
	if err != nil {
		return "", err
	}
	s.tenantCache.mu.Lock()
	if s.tenantCache.gen == gen {
		s.tenantCache.soleSet = true
		s.tenantCache.soleVal = id
		s.tenantCache.soleExpires = time.Now().Add(s.tenantCache.ttlOrDefault())
	}
	s.tenantCache.mu.Unlock()
	return id, nil
}

func isPostgresScopedPath(path string) bool {
	return strings.HasPrefix(path, "/api/v1/account/") || strings.HasPrefix(path, "/api/v1/assistant/")
}

func (s *Server) writeTenantPolicyError(w http.ResponseWriter, status int, message, code string) {
	writeJSON(w, status, map[string]any{"error": message, "code": code})
}

// resolveTenantScope validates a server-derived tenant ID and returns the
// workspace bundle rooted at DATA_DIR/tenants/<tenant_id>. Invalid IDs or
// storage failures fail closed before any handler touches a store.
func (s *Server) resolveTenantScope(w http.ResponseWriter, r *http.Request, tenantID string) (*tenantStoreSet, bool) {
	tenantID = strings.TrimSpace(tenantID)
	if !accounts.ValidTenantID(tenantID) {
		s.writeTenantPolicyError(w, http.StatusForbidden, "request workspace identifier is invalid", "tenant_invalid")
		return nil, false
	}
	set, err := s.tenantStoreSet(tenantID)
	if err != nil {
		if s.log != nil {
			s.log.Error("tenant_store_unavailable", "tenant_id", tenantID, "err", err)
		}
		s.writeTenantPolicyError(w, http.StatusServiceUnavailable, "workspace file storage is unavailable", "tenant_storage_unavailable")
		return nil, false
	}
	return set, true
}

// tenantPolicy resolves the trusted workspace for file-backed research
// resources and attaches the matching store bundle to the request.
//
//   - Multi-tenant mode requires a workspace-bound session or managed API key;
//     static/service-wide keys fail closed because they have no workspace.
//   - Single-tenant mode with an account database binds every file-backed
//     request to the sole workspace, verifying the inventory and session/key
//     workspace match.
//   - Only a local deployment with no account database (single-user/legacy
//     mode) uses the unscoped DATA_DIR root stores. Legacy root files are never
//     assigned to a workspace automatically.
func (s *Server) tenantPolicy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if !isAPIPath(path) || path == "/api/v1/meta" {
			next.ServeHTTP(w, r)
			return
		}
		if isPostgresScopedPath(path) {
			next.ServeHTTP(w, r)
			return
		}
		if s.cfg.AllowMultiTenant {
			if inv, ok := s.accounts.(tenantInventory); ok {
				if _, err := s.cachedTenantCount(r.Context(), inv); err != nil {
					if s.log != nil {
						s.log.Error("tenant_inventory_policy_failed", "err", err)
					}
					s.writeTenantPolicyError(w, http.StatusServiceUnavailable, "workspace inventory could not be verified", "tenant_policy_unverified")
					return
				}
			}
			tenantID := tenantIDFor(r)
			if tenantID == "" {
				s.writeTenantPolicyError(w, http.StatusForbidden, "file-backed research endpoints require a workspace-bound session or API key", "tenant_binding_required")
				return
			}
			set, ok := s.resolveTenantScope(w, r, tenantID)
			if !ok {
				return
			}
			next.ServeHTTP(w, attachTenantScope(r, tenantID, set))
			return
		}
		if ac, ok := accountFrom(r); ok {
			if inv, ok := s.accounts.(tenantInventory); ok {
				id, err := s.cachedSoleTenantID(r.Context(), inv)
				if err != nil {
					if s.log != nil {
						s.log.Error("single_tenant_policy_failed", "err", err)
					}
					s.writeTenantPolicyError(w, http.StatusServiceUnavailable, "single-tenant workspace policy could not be verified", "tenant_policy_unverified")
					return
				}
				if ac.Tenant.ID != id {
					s.writeTenantPolicyError(w, http.StatusForbidden, "session workspace is not the sole workspace of this single-tenant deployment", "tenant_mismatch")
					return
				}
			}
			set, ok := s.resolveTenantScope(w, r, ac.Tenant.ID)
			if !ok {
				return
			}
			next.ServeHTTP(w, attachTenantScope(r, ac.Tenant.ID, set))
			return
		}
		if s.accounts != nil {
			tenantID := tenantIDFor(r)
			inv, hasInventory := s.accounts.(tenantInventory)
			if tenantID == "" {
				// A legacy static API key authenticates without a tenant binding and
				// may resolve the sole workspace below. Without any authenticated
				// identity, never bind the caller to the sole workspace even when
				// API_KEYS is unset outside production.
				if _, ok := principalFrom(r); !ok {
					w.Header().Set("WWW-Authenticate", `Bearer realm="marketpulse"`)
					s.writeTenantPolicyError(w, http.StatusUnauthorized, "authentication is required for file-backed research endpoints", "authentication_required")
					return
				}
			}
			if tenantID != "" {
				if hasInventory {
					id, err := s.cachedSoleTenantID(r.Context(), inv)
					if err != nil {
						if s.log != nil {
							s.log.Error("single_tenant_policy_failed", "err", err)
						}
						s.writeTenantPolicyError(w, http.StatusServiceUnavailable, "single-tenant workspace policy could not be verified", "tenant_policy_unverified")
						return
					}
					if tenantID != id {
						s.writeTenantPolicyError(w, http.StatusForbidden, "API key workspace is not the sole workspace of this single-tenant deployment", "tenant_mismatch")
						return
					}
				}
				set, ok := s.resolveTenantScope(w, r, tenantID)
				if !ok {
					return
				}
				next.ServeHTTP(w, attachTenantScope(r, tenantID, set))
				return
			}
			if !hasInventory {
				s.writeTenantPolicyError(w, http.StatusServiceUnavailable, "single-tenant workspace could not be resolved", "tenant_policy_unverified")
				return
			}
			id, err := s.cachedSoleTenantID(r.Context(), inv)
			if err != nil || strings.TrimSpace(id) == "" {
				if err != nil && s.log != nil {
					s.log.Error("single_tenant_policy_failed", "err", err)
				}
				s.writeTenantPolicyError(w, http.StatusServiceUnavailable, "single-tenant workspace could not be resolved", "tenant_policy_unverified")
				return
			}
			set, ok := s.resolveTenantScope(w, r, id)
			if !ok {
				return
			}
			next.ServeHTTP(w, attachTenantScope(r, id, set))
			return
		}
		// No account database is configured: single-user/legacy local storage
		// remains rooted at DATA_DIR. No record is attributed to a workspace.
		next.ServeHTTP(w, r)
	})
}
