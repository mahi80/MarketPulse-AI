package httpapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
)

type fakeAPIKeyStore struct {
	sessionFn  func(context.Context, string) (accounts.AuthContext, error)
	createFn   func(context.Context, accounts.APIKeyCreateInput) (accounts.APIKeyWithSecret, error)
	listFn     func(context.Context, string) ([]accounts.APIKey, error)
	revokeFn   func(context.Context, string, string, string, string) (accounts.APIKey, error)
	rotateFn   func(context.Context, string, string, string, time.Duration) (accounts.APIKeyWithSecret, error)
	authFn     func(context.Context, string) (accounts.APIKeyPrincipal, bool, error)
	soleTenant string
	soleCalls  int
	lastAuth   string
}

func (f *fakeAPIKeyStore) Register(context.Context, accounts.RegisterInput) (accounts.SessionBundle, error) {
	return accounts.SessionBundle{}, accounts.ErrInvalid
}
func (f *fakeAPIKeyStore) Login(context.Context, string, string) (accounts.SessionBundle, error) {
	return accounts.SessionBundle{}, accounts.ErrInvalidCredentials
}
func (f *fakeAPIKeyStore) Logout(context.Context, string) error { return nil }
func (f *fakeAPIKeyStore) SessionByToken(ctx context.Context, token string) (accounts.AuthContext, error) {
	if f.sessionFn != nil {
		return f.sessionFn(ctx, token)
	}
	return accounts.AuthContext{}, accounts.ErrUnauthenticated
}
func (f *fakeAPIKeyStore) CreateTenant(context.Context, string, string) (accounts.Tenant, error) {
	return accounts.Tenant{}, accounts.ErrInvalid
}
func (f *fakeAPIKeyStore) SwitchTenant(context.Context, string, string) error { return nil }
func (f *fakeAPIKeyStore) ListMembers(context.Context, string) ([]accounts.Member, error) {
	return nil, nil
}
func (f *fakeAPIKeyStore) AddMember(context.Context, string, string, string, string) (accounts.Member, error) {
	return accounts.Member{}, accounts.ErrInvalid
}
func (f *fakeAPIKeyStore) UpdateMemberRole(context.Context, string, string, string, string) (accounts.Member, error) {
	return accounts.Member{}, accounts.ErrInvalid
}
func (f *fakeAPIKeyStore) RemoveMember(context.Context, string, string, string) error { return nil }
func (f *fakeAPIKeyStore) Ping(context.Context) error                                 { return nil }
func (f *fakeAPIKeyStore) CountTenants(context.Context) (int, error)                  { return 1, nil }
func (f *fakeAPIKeyStore) SoleTenantID(context.Context) (string, error) {
	f.soleCalls++
	if f.soleTenant != "" {
		return f.soleTenant, nil
	}
	return "ten-20261228T100000Z-bbbbbbbb", nil
}
func (f *fakeAPIKeyStore) CreateAPIKey(ctx context.Context, in accounts.APIKeyCreateInput) (accounts.APIKeyWithSecret, error) {
	if f.createFn != nil {
		return f.createFn(ctx, in)
	}
	return accounts.APIKeyWithSecret{}, accounts.ErrInvalid
}
func (f *fakeAPIKeyStore) ListAPIKeys(ctx context.Context, tenantID string) ([]accounts.APIKey, error) {
	if f.listFn != nil {
		return f.listFn(ctx, tenantID)
	}
	return nil, nil
}
func (f *fakeAPIKeyStore) RevokeAPIKey(ctx context.Context, tenantID, actorUserID, keyID, reason string) (accounts.APIKey, error) {
	if f.revokeFn != nil {
		return f.revokeFn(ctx, tenantID, actorUserID, keyID, reason)
	}
	return accounts.APIKey{}, accounts.ErrNotFound
}
func (f *fakeAPIKeyStore) RotateAPIKey(ctx context.Context, tenantID, actorUserID, keyID string, grace time.Duration) (accounts.APIKeyWithSecret, error) {
	if f.rotateFn != nil {
		return f.rotateFn(ctx, tenantID, actorUserID, keyID, grace)
	}
	return accounts.APIKeyWithSecret{}, accounts.ErrNotFound
}
func (f *fakeAPIKeyStore) AuthenticateAPIKey(ctx context.Context, rawSecret string) (accounts.APIKeyPrincipal, bool, error) {
	f.lastAuth = rawSecret
	if f.authFn != nil {
		return f.authFn(ctx, rawSecret)
	}
	return accounts.APIKeyPrincipal{}, false, nil
}

func TestManagedAPIKeyManagementEndpoints(t *testing.T) {
	s, auditBuf, _ := accountServer(t, authConfig(t, ""))
	store := &fakeAPIKeyStore{
		sessionFn: func(_ context.Context, token string) (accounts.AuthContext, error) {
			switch token {
			case "owner-session":
				return testAccountContext(accounts.RoleOwner), nil
			case "viewer-session":
				return testAccountContext(accounts.RoleViewer), nil
			default:
				return accounts.AuthContext{}, accounts.ErrUnauthenticated
			}
		},
		listFn: func(_ context.Context, tenantID string) ([]accounts.APIKey, error) {
			if tenantID != testAccountContext(accounts.RoleOwner).Tenant.ID {
				t.Fatalf("list tenant = %q", tenantID)
			}
			return []accounts.APIKey{{ID: "key-20261228T100000Z-12345678", Name: "desk", Actor: "desk", Scope: accounts.ScopeRead, Status: "active", Source: "managed"}}, nil
		},
		createFn: func(_ context.Context, in accounts.APIKeyCreateInput) (accounts.APIKeyWithSecret, error) {
			if in.TenantID != testAccountContext(accounts.RoleOwner).Tenant.ID || in.OwnerUserID != testAccountContext(accounts.RoleOwner).User.ID {
				t.Fatalf("create input tenant/owner = %+v", in)
			}
			return accounts.APIKeyWithSecret{
				APIKey: accounts.APIKey{ID: "key-20261228T100000Z-abcdef12", TenantID: &in.TenantID, OwnerUserID: &in.OwnerUserID, Name: in.Name, Actor: in.Actor, Scope: in.Scope, Status: "active", Source: "managed"},
				Secret: "mpk_super-secret-value-shown-once-0123456789abcdef",
			}, nil
		},
	}
	s.accounts = store
	h := s.Handler()

	// List returns metadata without any secret field.
	rec := jsonRequest(t, h, http.MethodGet, "/api/v1/account/api-keys", "", "owner-session", "", "")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	// Viewer cannot create; owner creates and receives secret once; audit omits secret.
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/api-keys", `{"name":"desk","actor":"desk","scope":"read"}`, "viewer-session", "", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer create status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/api-keys", `{"name":"desk","actor":"desk","scope":"read"}`, "owner-session", "", "")
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), "mpk_super-secret-value-shown-once") {
		t.Fatalf("owner create status=%d body=%s", rec.Code, rec.Body.String())
	}
	aud := auditBuf.String()
	if !strings.Contains(aud, "api_key_created") || !strings.Contains(aud, "key-20261228T100000Z-abcdef12") {
		t.Fatalf("audit missing create event: %s", aud)
	}
	if strings.Contains(aud, "mpk_super-secret-value-shown-once") {
		t.Fatalf("audit leaked API key secret: %s", aud)
	}
	// Viewer/gating for revoke/rotate.
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/api-keys/key-20261228T100000Z-12345678/revoke", `{}`, "viewer-session", "", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer revoke status=%d", rec.Code)
	}
	store.revokeFn = func(_ context.Context, tenantID, actorUserID, keyID, reason string) (accounts.APIKey, error) {
		if reason != "compromised" {
			t.Fatalf("revoke reason = %q", reason)
		}
		return accounts.APIKey{ID: keyID, TenantID: &tenantID, Status: "revoked", RevokedAt: ptrNow()}, nil
	}
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/api-keys/key-20261228T100000Z-12345678/revoke", `{"reason":"compromised"}`, "owner-session", "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"revoked"`) {
		t.Fatalf("owner revoke status=%d body=%s", rec.Code, rec.Body.String())
	}
	// Rotate defaults to 24h grace; secret returned; audit has no secret.
	var gotGrace time.Duration
	store.rotateFn = func(_ context.Context, tenantID, actorUserID, keyID string, grace time.Duration) (accounts.APIKeyWithSecret, error) {
		gotGrace = grace
		return accounts.APIKeyWithSecret{
			APIKey: accounts.APIKey{ID: "key-20261228T100000Z-fedcba98", TenantID: &tenantID, Status: "active", Source: "managed", RotatedFromID: &keyID},
			Secret: "mpk_rotated-secret-shown-once-0123456789abcdef",
		}, nil
	}
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/api-keys/key-20261228T100000Z-12345678/rotate", `{}`, "owner-session", "", "")
	if rec.Code != http.StatusCreated || gotGrace != 24*time.Hour || !strings.Contains(rec.Body.String(), "mpk_rotated-secret-shown-once") {
		t.Fatalf("rotate status=%d grace=%v body=%s", rec.Code, gotGrace, rec.Body.String())
	}
	if strings.Contains(auditBuf.String(), "mpk_rotated-secret-shown-once") {
		t.Fatalf("audit leaked rotated secret: %s", auditBuf.String())
	}
	// Audit failure must not report success or leak secret.
	var logBuf bytes.Buffer
	audSrv, err := New(authConfig(t, ""), slog.New(slog.NewJSONHandler(&logBuf, nil)), audit.New(failingWriter{}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = audSrv.Close() })
	audSrv.cfg.AllowMultiTenant = true
	audSrv.accounts = store
	rec = jsonRequest(t, audSrv.Handler(), http.MethodPost, "/api/v1/account/api-keys", `{"name":"desk","actor":"desk","scope":"read"}`, "owner-session", "", "")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "audit_persist_failed") {
		t.Fatalf("audit fail status=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "mpk_super-secret-value-shown-once") {
		t.Fatal("response returned secret despite audit failure")
	}

	// Plain fake without APIKeyService reports unavailable.
	plain, _, _ := accountServer(t, authConfig(t, ""))
	plain.accounts = &fakeAccountStore{sessionFn: store.sessionFn}
	rec = jsonRequest(t, plain.Handler(), http.MethodGet, "/api/v1/account/api-keys", "", "owner-session", "", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable status=%d body=%s", rec.Code, rec.Body.String())
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func ptrNow() *time.Time {
	t := time.Now().UTC()
	return &t
}

func TestManagedAPIKeyAuthenticationScopeTenantAndAudit(t *testing.T) {
	cfg := authConfig(t, "")
	cfg.AllowMultiTenant = false
	s, auditBuf, logBuf := authTestServer(t, cfg)
	const secret = "mpk_managed-secret-value-0123456789abcdef"
	const keyTenant = "ten-20261228T100000Z-bbbbbbbb"
	var authMode string
	store := &fakeAPIKeyStore{}
	store.authFn = func(_ context.Context, raw string) (accounts.APIKeyPrincipal, bool, error) {
		switch authMode {
		case "error":
			return accounts.APIKeyPrincipal{}, false, errors.New("db down")
		default:
			if raw != secret {
				return accounts.APIKeyPrincipal{}, false, nil
			}
			return accounts.APIKeyPrincipal{KeyID: "key-20261228T100000Z-12345678", TenantID: keyTenant, Actor: "desk-reader", Scope: authMode}, true, nil
		}
	}
	s.accounts = store
	h := s.Handler()

	authMode = accounts.ScopeRead
	rec := authedRequest(t, h, http.MethodGet, "/api/v1/meta", "Authorization", "Bearer "+secret, "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"actor":"desk-reader"`) {
		t.Fatalf("managed key read status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = authedRequest(t, h, http.MethodPost, "/api/v1/journal", "X-API-Key", secret, `{}`, "application/json")
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "read-only") {
		t.Fatalf("managed read key write status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = authedRequest(t, h, http.MethodGet, "/api/v1/meta", "X-API-Key", secret, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("cached managed key read status=%d body=%s", rec.Code, rec.Body.String())
	}
	if store.soleCalls != 1 {
		t.Fatalf("managed key sole-tenant lookups = %d, want 1 cached lookup", store.soleCalls)
	}
	// Workspace mismatch in single-tenant mode fails closed.
	authMode = accounts.ScopeRead
	cfgMismatch := authConfig(t, "")
	sMismatch, _, _ := authTestServer(t, cfgMismatch)
	storeMismatch := &fakeAPIKeyStore{authFn: func(context.Context, string) (accounts.APIKeyPrincipal, bool, error) {
		return accounts.APIKeyPrincipal{KeyID: "key-x", TenantID: "ten-other", Actor: "x", Scope: accounts.ScopeRead}, true, nil
	}}
	storeMismatch.soleTenant = keyTenant
	sMismatch.accounts = storeMismatch
	rec = authedRequest(t, sMismatch.Handler(), http.MethodGet, "/api/v1/meta", "Authorization", "Bearer anything", "", "")
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "tenant_mismatch") {
		t.Fatalf("tenant mismatch status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Unknown managed key fails 401 and audit omits the presented secret.
	authMode = accounts.ScopeRead
	rec = authedRequest(t, h, http.MethodGet, "/api/v1/meta", "Authorization", "Bearer wrong-managed-secret", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("invalid managed key status=%d", rec.Code)
	}
	aud := auditBuf.String()
	if !strings.Contains(aud, "api_key_auth_failed") {
		t.Fatalf("missing invalid key audit: %s", aud)
	}
	if strings.Contains(aud, "wrong-managed-secret") || strings.Contains(logBuf.String(), "wrong-managed-secret") || strings.Contains(logBuf.String(), secret) {
		t.Fatalf("secret leaked to audit/log: audit=%s log=%s", aud, logBuf.String())
	}
	// Store error fails closed with 503.
	authMode = "error"
	rec = authedRequest(t, h, http.MethodGet, "/api/v1/meta", "Authorization", "Bearer "+secret, "", "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "api_key_store_unavailable") {
		t.Fatalf("store error status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestStaticAPIKeysFallBackToManagedKeys(t *testing.T) {
	s, _, _ := authTestServer(t, authConfig(t, testAPIKeys))
	store := &fakeAPIKeyStore{authFn: func(_ context.Context, raw string) (accounts.APIKeyPrincipal, bool, error) {
		if raw == "mpk_managed-fallback-secret-0123456789" {
			return accounts.APIKeyPrincipal{KeyID: "key-m", TenantID: "", ServiceWide: true, Actor: "managed-writer", Scope: accounts.ScopeWrite}, true, nil
		}
		return accounts.APIKeyPrincipal{}, false, nil
	}}
	s.accounts = store
	h := s.Handler()
	rec := authedRequest(t, h, http.MethodGet, "/api/v1/meta", "Authorization", "Bearer "+testReadSecret, "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"actor":"reader"`) {
		t.Fatalf("static key status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = authedRequest(t, h, http.MethodGet, "/api/v1/meta", "Authorization", "Bearer mpk_managed-fallback-secret-0123456789", "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"actor":"managed-writer"`) {
		t.Fatalf("managed fallback status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = authedRequest(t, h, http.MethodGet, "/api/v1/meta", "Authorization", "Bearer still-invalid-secret-xyz", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("invalid both status=%d", rec.Code)
	}
}
