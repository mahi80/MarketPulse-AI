package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/auth"
)

// APIKeyService is the optional managed-API-key capability of the account
// store. Keeping it separate from AccountStore lets lightweight test fakes stay
// unchanged while production PostgreSQL accounts expose full key lifecycle.
type APIKeyService interface {
	CreateAPIKey(ctx context.Context, in accounts.APIKeyCreateInput) (accounts.APIKeyWithSecret, error)
	ListAPIKeys(ctx context.Context, tenantID string) ([]accounts.APIKey, error)
	RevokeAPIKey(ctx context.Context, tenantID, actorUserID, keyID, reason string) (accounts.APIKey, error)
	RotateAPIKey(ctx context.Context, tenantID, actorUserID, keyID string, grace time.Duration) (accounts.APIKeyWithSecret, error)
	AuthenticateAPIKey(ctx context.Context, rawSecret string) (accounts.APIKeyPrincipal, bool, error)
}

type apiKeyCreateRequest struct {
	Name      string     `json:"name"`
	Actor     string     `json:"actor"`
	Scope     string     `json:"scope"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

type apiKeyRevokeRequest struct {
	Reason string `json:"reason,omitempty"`
}

type apiKeyRotateRequest struct {
	GraceSeconds *int `json:"grace_seconds,omitempty"`
}

const defaultAPIKeyRotationGrace = 24 * time.Hour

func (s *Server) apiKeyService() (APIKeyService, bool) {
	if s.accounts == nil {
		return nil, false
	}
	svc, ok := s.accounts.(APIKeyService)
	return svc, ok
}

func (s *Server) requireAPIKeyManager(w http.ResponseWriter, r *http.Request) (accounts.AuthContext, APIKeyService, bool) {
	ac, _, ok := s.requireAccount(w, r)
	if !ok {
		return accounts.AuthContext{}, nil, false
	}
	if !accounts.CanManageMembers(ac.Role) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "owner or admin role required to manage API keys"})
		return accounts.AuthContext{}, nil, false
	}
	svc, ok := s.apiKeyService()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "managed API keys unavailable: database account store not configured"})
		return accounts.AuthContext{}, nil, false
	}
	return ac, svc, true
}

func (s *Server) handleAPIKeyList(w http.ResponseWriter, r *http.Request) {
	ac, svc, ok := s.requireAPIKeyManager(w, r)
	if !ok {
		return
	}
	keys, err := svc.ListAPIKeys(r.Context(), ac.Tenant.ID)
	if err != nil {
		s.writeAccountError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"api_keys": keys, "count": len(keys), "tenant_id": ac.Tenant.ID})
}

func (s *Server) handleAPIKeyCreate(w http.ResponseWriter, r *http.Request) {
	ac, svc, ok := s.requireAPIKeyManager(w, r)
	if !ok {
		return
	}
	var req apiKeyCreateRequest
	if err := decodeReviewJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	created, err := svc.CreateAPIKey(r.Context(), accounts.APIKeyCreateInput{
		TenantID:    ac.Tenant.ID,
		OwnerUserID: ac.User.ID,
		Name:        req.Name,
		Actor:       req.Actor,
		Scope:       req.Scope,
		ExpiresAt:   req.ExpiresAt,
	})
	if err != nil {
		s.writeAccountError(w, err)
		return
	}
	detail := "tenant_id=" + ac.Tenant.ID + " key_id=" + created.ID + " actor=" + created.Actor + " scope=" + created.Scope
	if !s.appendAuditOrFailFor(w, r, ac.User.Email, "api_key_created", detail) {
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAPIKeyRevoke(w http.ResponseWriter, r *http.Request) {
	ac, svc, ok := s.requireAPIKeyManager(w, r)
	if !ok {
		return
	}
	keyID := strings.TrimSpace(r.PathValue("id"))
	var req apiKeyRevokeRequest
	if r.ContentLength != 0 {
		if err := decodeReviewJSON(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	revoked, err := svc.RevokeAPIKey(r.Context(), ac.Tenant.ID, ac.User.ID, keyID, req.Reason)
	if err != nil {
		s.writeAccountError(w, err)
		return
	}
	detail := "tenant_id=" + ac.Tenant.ID + " key_id=" + revoked.ID + " actor=" + revoked.Actor
	if !s.appendAuditOrFailFor(w, r, ac.User.Email, "api_key_revoked", detail) {
		return
	}
	writeJSON(w, http.StatusOK, revoked)
}

func (s *Server) handleAPIKeyRotate(w http.ResponseWriter, r *http.Request) {
	ac, svc, ok := s.requireAPIKeyManager(w, r)
	if !ok {
		return
	}
	keyID := strings.TrimSpace(r.PathValue("id"))
	var req apiKeyRotateRequest
	if r.ContentLength != 0 {
		if err := decodeReviewJSON(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	grace := defaultAPIKeyRotationGrace
	if req.GraceSeconds != nil {
		if *req.GraceSeconds < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "grace_seconds must be zero or positive"})
			return
		}
		// Guard against overflow and enforce the max accepted by the store.
		if *req.GraceSeconds > int((30*24*time.Hour)/time.Second) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "grace_seconds must be at most 2592000 (30 days)"})
			return
		}
		grace = time.Duration(*req.GraceSeconds) * time.Second
	}
	rotated, err := svc.RotateAPIKey(r.Context(), ac.Tenant.ID, ac.User.ID, keyID, grace)
	if err != nil {
		s.writeAccountError(w, err)
		return
	}
	detail := "tenant_id=" + ac.Tenant.ID + " key_id=" + rotated.ID + " rotated_from=" + keyID + " grace_seconds=" + strconv.Itoa(int(grace/time.Second))
	if !s.appendAuditOrFailFor(w, r, ac.User.Email, "api_key_rotated", detail) {
		return
	}
	writeJSON(w, http.StatusCreated, rotated)
}

func principalFromManagedKey(kp accounts.APIKeyPrincipal) auth.Principal {
	scope := auth.ScopeRead
	if kp.Scope == accounts.ScopeWrite {
		scope = auth.ScopeWrite
	}
	return auth.Principal{Actor: kp.Actor, Scope: scope}
}

// authenticateManagedKey authenticates token against the database key store. It
// returns ok=false only for an unknown/inactive token; store errors are
// returned so callers fail closed instead of bypassing revocation checks.
func (s *Server) authenticateManagedKey(ctx context.Context, token string) (accounts.APIKeyPrincipal, bool, error) {
	svc, ok := s.apiKeyService()
	if !ok {
		return accounts.APIKeyPrincipal{}, false, nil
	}
	kp, ok, err := svc.AuthenticateAPIKey(ctx, token)
	if err != nil {
		if s.log != nil {
			s.log.Error("managed_api_key_auth_failed", "err", err)
		}
		return accounts.APIKeyPrincipal{}, false, err
	}
	if !ok {
		return accounts.APIKeyPrincipal{}, false, nil
	}
	if kp.Scope != accounts.ScopeRead && kp.Scope != accounts.ScopeWrite {
		return accounts.APIKeyPrincipal{}, false, nil
	}
	return kp, true, nil
}

// enforceManagedKeyTenant prevents a workspace-bound API key from accessing a
// single-tenant deployment after its workspace is not the sole workspace.
func (s *Server) enforceManagedKeyTenant(w http.ResponseWriter, r *http.Request, kp accounts.APIKeyPrincipal) bool {
	if s.cfg.AllowMultiTenant || kp.ServiceWide {
		return true
	}
	inv, ok := s.accounts.(tenantInventory)
	if !ok {
		return true
	}
	id, err := s.cachedSoleTenantID(r.Context(), inv)
	if err != nil {
		if s.log != nil {
			s.log.Error("single_tenant_apikey_policy_failed", "err", err)
		}
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "single-tenant workspace policy could not be verified",
			"code":  "tenant_policy_unverified",
		})
		return false
	}
	if !kp.ServiceWide && kp.TenantID != id {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "API key workspace is not the sole workspace of this single-tenant deployment",
			"code":  "tenant_mismatch",
		})
		return false
	}
	return true
}
