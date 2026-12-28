package httpapi

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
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

// tenantPolicy enforces the workspace isolation boundary for file-backed
// research resources. Those stores are rooted at DATA_DIR and have no
// tenant_id column, so they are only safe when the process is the sole
// workspace. In explicit multi-tenant mode they fail closed with 503 instead
// of leaking data between workspaces; PostgreSQL-backed account and assistant
// endpoints remain available and are scoped by membership checks.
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
			// Even when multi-tenant accounts are enabled, file-backed research
			// records have no tenant_id. They are only reachable while the
			// database contains at most one workspace; as soon as a second
			// workspace exists these endpoints fail closed until records are
			// migrated to tenant-scoped storage.
			if inv, ok := s.accounts.(tenantInventory); ok {
				count, err := s.cachedTenantCount(r.Context(), inv)
				if err != nil || count > 1 {
					writeJSON(w, http.StatusServiceUnavailable, map[string]any{
						"error": "file-backed research endpoints are unavailable because records are not tenant-scoped",
						"code":  "file_stores_single_tenant_only",
					})
					return
				}
			}
			next.ServeHTTP(w, r)
			return
		}
		if ac, ok := accountFrom(r); ok {
			if inv, ok := s.accounts.(tenantInventory); ok {
				id, err := s.cachedSoleTenantID(r.Context(), inv)
				if err != nil {
					if s.log != nil {
						s.log.Error("single_tenant_policy_failed", "err", err)
					}
					writeJSON(w, http.StatusServiceUnavailable, map[string]any{
						"error": "single-tenant workspace policy could not be verified",
						"code":  "tenant_policy_unverified",
					})
					return
				}
				if ac.Tenant.ID != id {
					writeJSON(w, http.StatusForbidden, map[string]any{
						"error": "session workspace is not the sole workspace of this single-tenant deployment",
						"code":  "tenant_mismatch",
					})
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}
