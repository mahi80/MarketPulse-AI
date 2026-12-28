package accounts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestIntegrationAPIKeyLifecycle(t *testing.T) {
	store, db := integrationStore(t)
	ctx := context.Background()
	alice, err := store.Register(ctx, RegisterInput{Email: "owner@example.com", Name: "Owner", Password: "password123", TenantName: "Alpha"})
	if err != nil {
		t.Fatalf("register owner: %v", err)
	}
	bob, err := store.Register(ctx, RegisterInput{Email: "bob@example.com", Name: "Bob", Password: "password123", TenantName: "Beta"})
	if err != nil {
		t.Fatalf("register bob: %v", err)
	}
	tenantID := alice.Account.Tenant.ID
	ownerID := alice.Account.User.ID

	// Add bob as viewer to test RBAC; owner/admin only.
	if _, err := store.AddMember(ctx, tenantID, RoleOwner, bob.Account.User.Email, RoleViewer); err != nil {
		t.Fatalf("add viewer: %v", err)
	}

	// Validation failures.
	badInputs := []APIKeyCreateInput{
		{TenantID: tenantID, OwnerUserID: ownerID, Name: "", Actor: "desk", Scope: ScopeRead},
		{TenantID: tenantID, OwnerUserID: ownerID, Name: "k", Actor: "Bad Actor", Scope: ScopeRead},
		{TenantID: tenantID, OwnerUserID: ownerID, Name: "k", Actor: "desk", Scope: "admin"},
		{TenantID: tenantID, OwnerUserID: ownerID, Name: "k", Actor: "desk", Scope: ScopeRead, ExpiresAt: ptrTime(time.Now().Add(-time.Hour))},
	}
	for i, in := range badInputs {
		if _, err := store.CreateAPIKey(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Fatalf("bad input %d err = %v, want ErrInvalid", i, err)
		}
	}
	if _, err := store.CreateAPIKey(ctx, APIKeyCreateInput{TenantID: tenantID, OwnerUserID: bob.Account.User.ID, Name: "viewer-key", Actor: "viewer", Scope: ScopeRead}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer create err = %v, want ErrForbidden", err)
	}
	if _, err := store.CreateAPIKey(ctx, APIKeyCreateInput{TenantID: tenantID, OwnerUserID: bob.Account.User.ID, Name: "cross-tenant", Actor: "other", Scope: ScopeRead}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-member create err = %v, want ErrForbidden", err)
	}

	// Create a key; secret is returned once and only hash stored.
	expires := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	created, err := store.CreateAPIKey(ctx, APIKeyCreateInput{
		TenantID: tenantID, OwnerUserID: ownerID, Name: "desk-reader", Actor: "desk-reader", Scope: ScopeRead, ExpiresAt: &expires,
	})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	if !validPrefixedID("key", created.ID) || created.Secret == "" || !strings.HasPrefix(created.Secret, "mpk_") || len(created.Secret) < 64 {
		t.Fatalf("created key = %+v", created)
	}
	if created.TenantID == nil || *created.TenantID != tenantID || created.OwnerUserID == nil || *created.OwnerUserID != ownerID {
		t.Fatalf("tenant/owner not recorded: %+v", created)
	}
	if created.Status != "active" || created.ExpiresAt == nil || !created.ExpiresAt.Equal(expires) {
		t.Fatalf("created metadata = %+v", created)
	}
	var storedHash string
	if err := db.QueryRowContext(ctx, `SELECT secret_hash FROM api_keys WHERE id=$1`, created.ID).Scan(&storedHash); err != nil {
		t.Fatalf("load hash: %v", err)
	}
	sum := sha256.Sum256([]byte(created.Secret))
	if storedHash == created.Secret || storedHash != hex.EncodeToString(sum[:]) {
		t.Fatalf("stored secret hash mismatch or plaintext stored")
	}

	// List never contains the raw secret.
	keys, err := store.ListAPIKeys(ctx, tenantID)
	if err != nil || len(keys) != 1 || keys[0].ID != created.ID || keys[0].Status != "active" {
		t.Fatalf("list = %+v err=%v", keys, err)
	}
	raw, _ := json.Marshal(keys)
	if strings.Contains(string(raw), created.Secret) {
		t.Fatal("raw secret leaked in list JSON")
	}

	// Authenticate and last_used tracking.
	principal, ok, err := store.AuthenticateAPIKey(ctx, "  "+created.Secret+"  ")
	if err != nil || !ok || principal.KeyID != created.ID || principal.TenantID != tenantID || principal.Actor != "desk-reader" || principal.Scope != ScopeRead || principal.ServiceWide {
		t.Fatalf("authenticate = %+v ok=%v err=%v", principal, ok, err)
	}
	keys, _ = store.ListAPIKeys(ctx, tenantID)
	if keys[0].LastUsedAt == nil {
		t.Fatal("last_used_at not recorded")
	}
	if _, ok, err := store.AuthenticateAPIKey(ctx, "wrong-secret"); err != nil || ok {
		t.Fatalf("wrong secret accepted or errored: ok=%v err=%v", ok, err)
	}
	if _, ok, _ := store.AuthenticateAPIKey(ctx, ""); ok {
		t.Fatal("empty secret accepted")
	}

	// Rotation with grace: old key remains valid during grace, new key always.
	rotated, err := store.RotateAPIKey(ctx, tenantID, ownerID, created.ID, 2*time.Hour)
	if err != nil {
		t.Fatalf("RotateAPIKey: %v", err)
	}
	if rotated.Secret == created.Secret || rotated.RotatedFromID == nil || *rotated.RotatedFromID != created.ID || rotated.Status != "active" {
		t.Fatalf("rotated key = %+v", rotated)
	}
	if _, ok, _ := store.AuthenticateAPIKey(ctx, created.Secret); !ok {
		t.Fatal("old key invalid during grace period")
	}
	if p, ok, _ := store.AuthenticateAPIKey(ctx, rotated.Secret); !ok || p.KeyID != rotated.ID {
		t.Fatalf("new key auth failed: %+v ok=%v", p, ok)
	}
	keys, _ = store.ListAPIKeys(ctx, tenantID)
	statusByID := map[string]string{}
	for _, k := range keys {
		statusByID[k.ID] = k.Status
	}
	if statusByID[created.ID] != "grace" || statusByID[rotated.ID] != "active" {
		t.Fatalf("statuses after rotate = %+v", statusByID)
	}
	if _, err := store.RotateAPIKey(ctx, tenantID, ownerID, created.ID, time.Hour); !errors.Is(err, ErrConflict) {
		t.Fatalf("rotate during grace err = %v, want ErrConflict", err)
	}
	if _, err := store.RotateAPIKey(ctx, tenantID, ownerID, rotated.ID, -time.Second); !errors.Is(err, ErrInvalid) {
		t.Fatalf("negative grace err = %v, want ErrInvalid", err)
	}

	// Advance clock past grace: old key is rejected and lists as expired.
	origNow := store.now
	store.now = func() time.Time { return time.Now().UTC().Add(3 * time.Hour) }
	if _, ok, _ := store.AuthenticateAPIKey(ctx, created.Secret); ok {
		t.Fatal("old key accepted after grace period")
	}
	keys, _ = store.ListAPIKeys(ctx, tenantID)
	for _, k := range keys {
		if k.ID == created.ID && k.Status != "expired" {
			t.Fatalf("old key status after grace = %q, want expired", k.Status)
		}
	}
	store.now = origNow

	// Revocation is immediate, idempotent-conflict, and cross-tenant hidden.
	revoked, err := store.RevokeAPIKey(ctx, tenantID, ownerID, rotated.ID, "compromised")
	if err != nil || revoked.Status != "revoked" || revoked.RevokedAt == nil || revoked.RevokeReason != "compromised" {
		t.Fatalf("revoke = %+v err=%v", revoked, err)
	}
	if p, ok, _ := store.AuthenticateAPIKey(ctx, rotated.Secret); ok {
		t.Fatalf("revoked key authenticated: %+v", p)
	}
	if _, err := store.RevokeAPIKey(ctx, tenantID, ownerID, rotated.ID, "again"); !errors.Is(err, ErrConflict) {
		t.Fatalf("re-revoke err = %v, want ErrConflict", err)
	}
	if _, err := store.RevokeAPIKey(ctx, alice.Account.Tenant.ID, bob.Account.User.ID, rotated.ID, "x"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer revoke err = %v, want ErrForbidden", err)
	}
	if _, err := store.RevokeAPIKey(ctx, bob.Account.Tenant.ID, bob.Account.User.ID, rotated.ID, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant revoke err = %v, want ErrNotFound", err)
	}
	if _, err := store.RotateAPIKey(ctx, tenantID, ownerID, rotated.ID, time.Hour); !errors.Is(err, ErrConflict) {
		t.Fatalf("rotate revoked err = %v, want ErrConflict", err)
	}

	// Zero-grace rotation revokes old immediately.
	created2, err := store.CreateAPIKey(ctx, APIKeyCreateInput{TenantID: tenantID, OwnerUserID: ownerID, Name: "desk-writer", Actor: "desk-writer", Scope: ScopeWrite})
	if err != nil {
		t.Fatalf("create2: %v", err)
	}
	rotated2, err := store.RotateAPIKey(ctx, tenantID, ownerID, created2.ID, 0)
	if err != nil {
		t.Fatalf("zero grace rotate: %v", err)
	}
	if _, ok, _ := store.AuthenticateAPIKey(ctx, created2.Secret); ok {
		t.Fatal("zero-grace old key still valid")
	}
	if p, ok, _ := store.AuthenticateAPIKey(ctx, rotated2.Secret); !ok || p.Scope != ScopeWrite {
		t.Fatalf("zero-grace new key auth = %+v ok=%v", p, ok)
	}

	// Expired keys are rejected and list as expired.
	expiring, err := store.CreateAPIKey(ctx, APIKeyCreateInput{TenantID: tenantID, OwnerUserID: ownerID, Name: "short", Actor: "short", Scope: ScopeRead, ExpiresAt: ptrTime(time.Now().Add(time.Hour))})
	if err != nil {
		t.Fatalf("create expiring: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE api_keys SET expires_at = now() - interval '1 minute' WHERE id=$1`, expiring.ID); err != nil {
		t.Fatalf("expire key: %v", err)
	}
	if _, ok, _ := store.AuthenticateAPIKey(ctx, expiring.Secret); ok {
		t.Fatal("expired key authenticated")
	}
	if _, err := store.RotateAPIKey(ctx, tenantID, ownerID, expiring.ID, time.Minute); !errors.Is(err, ErrConflict) {
		t.Fatalf("rotate expired err = %v, want ErrConflict", err)
	}
	keys, _ = store.ListAPIKeys(ctx, tenantID)
	for _, k := range keys {
		if k.ID == expiring.ID && k.Status != "expired" {
			t.Fatalf("expired key status = %q", k.Status)
		}
	}

	// Legacy env key import is idempotent and yields service-wide principal.
	rawSecret := "legacy-service-secret-0123456789"
	legacyHash := sha256.Sum256([]byte(rawSecret))
	legacy := []LegacyAPIKey{{Actor: "legacy-svc", Scope: ScopeRead, SecretHash: hex.EncodeToString(legacyHash[:])}}
	if err := store.ImportLegacyServiceKeys(ctx, legacy); err != nil {
		t.Fatalf("import legacy: %v", err)
	}
	if err := store.ImportLegacyServiceKeys(ctx, legacy); err != nil {
		t.Fatalf("re-import legacy: %v", err)
	}
	var envCount int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM api_keys WHERE source='legacy-env'`).Scan(&envCount); err != nil || envCount != 1 {
		t.Fatalf("legacy env rows = %d err=%v", envCount, err)
	}
	if p, ok, err := store.AuthenticateAPIKey(ctx, rawSecret); err != nil || !ok || !p.ServiceWide || p.TenantID != "" || p.Actor != "legacy-svc" {
		t.Fatalf("legacy auth = %+v ok=%v err=%v", p, ok, err)
	}
	keys, _ = store.ListAPIKeys(ctx, tenantID)
	for _, k := range keys {
		if k.Source == "legacy-env" {
			t.Fatalf("service-wide key appeared in tenant listing: %+v", k)
		}
	}
	if len(keys) != 5 {
		t.Fatalf("tenant key count = %d, want 5", len(keys))
	}
	if err := store.ImportLegacyServiceKeys(ctx, []LegacyAPIKey{{Actor: "bad", Scope: ScopeRead, SecretHash: "not-a-hash"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad legacy hash err = %v", err)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
