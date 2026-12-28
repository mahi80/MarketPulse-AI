package httpapi

import (
	"context"
	"net/http"
	"strings"
)

// tenantInventory is implemented by the PostgreSQL account store to expose
// workspace counts for the fail-closed single-tenant deployment guard.
type tenantInventory interface {
	CountTenants(ctx context.Context) (int, error)
	SoleTenantID(ctx context.Context) (string, error)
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
				count, err := inv.CountTenants(r.Context())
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
				id, err := inv.SoleTenantID(r.Context())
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
