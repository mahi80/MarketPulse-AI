package accounts

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

// API key scopes mirror the HTTP edge read/write scopes.
const (
	ScopeRead  = "read"
	ScopeWrite = "write"
)

var (
	apiKeyActorRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)
	keyHashRe     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

const (
	maxAPIKeyNameRunes = 120
	maxAPIKeyRevoke    = 200
	maxRotationGrace   = 30 * 24 * time.Hour
	apiKeySecretPrefix = "mpk_"
)

// APIKey is the non-secret metadata of a managed API key.
type APIKey struct {
	ID            string     `json:"id"`
	TenantID      *string    `json:"tenant_id,omitempty"`
	OwnerUserID   *string    `json:"owner_user_id,omitempty"`
	Name          string     `json:"name"`
	Actor         string     `json:"actor"`
	Scope         string     `json:"scope"`
	Status        string     `json:"status"`
	Source        string     `json:"source"`
	CreatedAt     time.Time  `json:"created_at"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
	RevokeReason  string     `json:"revoke_reason,omitempty"`
	RotatedFromID *string    `json:"rotated_from_id,omitempty"`
	GraceUntil    *time.Time `json:"grace_until,omitempty"`
	LastUsedAt    *time.Time `json:"last_used_at,omitempty"`
}

// APIKeyWithSecret is returned only at creation or rotation time.
type APIKeyWithSecret struct {
	APIKey
	Secret string `json:"secret"`
}

// APIKeyCreateInput describes a new tenant-scoped API key.
type APIKeyCreateInput struct {
	TenantID    string
	OwnerUserID string
	Name        string
	Actor       string
	Scope       string
	ExpiresAt   *time.Time
}

// APIKeyPrincipal is the authenticated identity resolved from a managed key.
type APIKeyPrincipal struct {
	KeyID       string
	TenantID    string
	Actor       string
	Scope       string
	ServiceWide bool
}

// LegacyAPIKey carries an already-hashed static API_KEYS entry for migration
// into the managed key table. Raw secrets are never passed to this package.
type LegacyAPIKey struct {
	Actor      string
	Scope      string
	SecretHash string
}

func apiKeyStatus(k APIKey, now time.Time) string {
	if k.RevokedAt != nil {
		return "revoked"
	}
	if k.ExpiresAt != nil && !now.Before(*k.ExpiresAt) {
		return "expired"
	}
	if k.GraceUntil != nil {
		if now.Before(*k.GraceUntil) {
			return "grace"
		}
		return "expired"
	}
	return "active"
}

func validateAPIKeyIdentity(name, actor, scope string) (string, string, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", "", "", newErr(ErrInvalid, "name is required")
	}
	if len([]rune(name)) > maxAPIKeyNameRunes {
		return "", "", "", newErr(ErrInvalid, fmt.Sprintf("name must be at most %d characters", maxAPIKeyNameRunes))
	}
	actor = strings.TrimSpace(actor)
	if !apiKeyActorRe.MatchString(actor) {
		return "", "", "", newErr(ErrInvalid, "actor must match [a-z0-9][a-z0-9._-]{0,39}")
	}
	scope = strings.TrimSpace(scope)
	if scope != ScopeRead && scope != ScopeWrite {
		return "", "", "", newErr(ErrInvalid, "scope must be read or write")
	}
	return name, actor, scope, nil
}

func newAPIKeySecret(r io.Reader) (string, error) {
	b := make([]byte, 32)
	if _, err := io.ReadFull(r, b); err != nil {
		return "", fmt.Errorf("%w: generate api key secret: %v", ErrStore, err)
	}
	return apiKeySecretPrefix + hex.EncodeToString(b), nil
}

func hashAPIKeySecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// checkAPIKeyManager verifies userID is an owner or admin of tenantID inside q.
func checkAPIKeyManager(ctx context.Context, q dbtx, tenantID, userID string) error {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(userID) == "" {
		return newErr(ErrForbidden, "workspace key management requires an authenticated workspace manager")
	}
	var role string
	err := q.QueryRowContext(ctx, `SELECT role FROM memberships WHERE tenant_id=$1 AND user_id=$2`, tenantID, userID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return newErr(ErrForbidden, "workspace membership required")
	}
	if err != nil {
		return fmt.Errorf("%w: check membership: %v", ErrStore, err)
	}
	if !CanManageMembers(role) {
		return newErr(ErrForbidden, "owner or admin role required to manage API keys")
	}
	return nil
}

// CreateAPIKey creates a tenant-scoped API key. The returned Secret is the
// only time the raw key is available; only its SHA-256 hash is stored.
func (s *Store) CreateAPIKey(ctx context.Context, in APIKeyCreateInput) (APIKeyWithSecret, error) {
	name, actor, scope, err := validateAPIKeyIdentity(in.Name, in.Actor, in.Scope)
	if err != nil {
		return APIKeyWithSecret{}, err
	}
	now := s.now().UTC()
	var expires *time.Time
	if in.ExpiresAt != nil {
		e := in.ExpiresAt.UTC()
		if !now.Before(e) {
			return APIKeyWithSecret{}, newErr(ErrInvalid, "expires_at must be in the future")
		}
		expires = &e
	}
	secret, err := newAPIKeySecret(s.rand)
	if err != nil {
		return APIKeyWithSecret{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return APIKeyWithSecret{}, fmt.Errorf("%w: begin api key create: %v", ErrStore, err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := checkAPIKeyManager(ctx, tx, in.TenantID, in.OwnerUserID); err != nil {
		return APIKeyWithSecret{}, err
	}
	id, err := newPrefixedID("key", now, s.rand)
	if err != nil {
		return APIKeyWithSecret{}, err
	}
	key := APIKey{
		ID:          id,
		TenantID:    stringPtr(in.TenantID),
		OwnerUserID: stringPtr(in.OwnerUserID),
		Name:        name,
		Actor:       actor,
		Scope:       scope,
		Source:      "managed",
		CreatedAt:   now,
		ExpiresAt:   expires,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO api_keys (id, tenant_id, owner_user_id, name, actor, scope, secret_hash, created_at, expires_at, source)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		key.ID, in.TenantID, in.OwnerUserID, key.Name, key.Actor, key.Scope, hashAPIKeySecret(secret), now, expires, key.Source); err != nil {
		if isUniqueViolation(err) {
			return APIKeyWithSecret{}, newErr(ErrConflict, "API key generation collided; retry")
		}
		return APIKeyWithSecret{}, fmt.Errorf("%w: insert api key: %v", ErrStore, err)
	}
	if err := tx.Commit(); err != nil {
		return APIKeyWithSecret{}, fmt.Errorf("%w: commit api key create: %v", ErrStore, err)
	}
	key.Status = apiKeyStatus(key, now)
	return APIKeyWithSecret{APIKey: key, Secret: secret}, nil
}

// ListAPIKeys returns non-secret metadata for keys in tenantID. Service-wide
// legacy keys are intentionally excluded from workspace listings.
func (s *Store) ListAPIKeys(ctx context.Context, tenantID string) ([]APIKey, error) {
	if strings.TrimSpace(tenantID) == "" {
		return nil, newErr(ErrInvalid, "tenant_id is required")
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, tenant_id, owner_user_id, name, actor, scope, source, created_at, expires_at, revoked_at, revoke_reason, rotated_from_id, grace_until, last_used_at
		FROM api_keys WHERE tenant_id=$1
		ORDER BY created_at DESC, id DESC`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("%w: list api keys: %v", ErrStore, err)
	}
	defer rows.Close()
	now := s.now().UTC()
	keys := []APIKey{}
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, fmt.Errorf("%w: scan api key: %v", ErrStore, err)
		}
		k.Status = apiKeyStatus(k, now)
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%w: api key rows: %v", ErrStore, err)
	}
	return keys, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAPIKey(sc rowScanner) (APIKey, error) {
	var (
		k                       APIKey
		tenantID, owner         sql.NullString
		expires, revoked, grace sql.NullTime
		lastUsed                sql.NullTime
		rotatedFrom             sql.NullString
		revokeReason            sql.NullString
	)
	if err := sc.Scan(&k.ID, &tenantID, &owner, &k.Name, &k.Actor, &k.Scope, &k.Source,
		&k.CreatedAt, &expires, &revoked, &revokeReason, &rotatedFrom, &grace, &lastUsed); err != nil {
		return APIKey{}, err
	}
	k.TenantID = nullableString(tenantID)
	k.OwnerUserID = nullableString(owner)
	k.RevokeReason = revokeReason.String
	k.RotatedFromID = nullableString(rotatedFrom)
	if expires.Valid {
		t := expires.Time
		k.ExpiresAt = &t
	}
	if revoked.Valid {
		t := revoked.Time
		k.RevokedAt = &t
	}
	if grace.Valid {
		t := grace.Time
		k.GraceUntil = &t
	}
	if lastUsed.Valid {
		t := lastUsed.Time
		k.LastUsedAt = &t
	}
	return k, nil
}

func stringPtr(s string) *string {
	if s == "" {
		return nil
	}
	v := s
	return &v
}

func nullableString(ns sql.NullString) *string {
	if !ns.Valid || ns.String == "" {
		return nil
	}
	v := ns.String
	return &v
}

// RevokeAPIKey immediately revokes a tenant key. Cross-tenant IDs return
// ErrNotFound to avoid revealing their existence.
func (s *Store) RevokeAPIKey(ctx context.Context, tenantID, actorUserID, keyID, reason string) (APIKey, error) {
	if strings.TrimSpace(keyID) == "" {
		return APIKey{}, newErr(ErrInvalid, "key id is required")
	}
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) > maxAPIKeyRevoke {
		return APIKey{}, newErr(ErrInvalid, fmt.Sprintf("reason must be at most %d characters", maxAPIKeyRevoke))
	}
	if reason == "" {
		reason = "revoked"
	}
	now := s.now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return APIKey{}, fmt.Errorf("%w: begin revoke: %v", ErrStore, err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := checkAPIKeyManager(ctx, tx, tenantID, actorUserID); err != nil {
		return APIKey{}, err
	}
	row := tx.QueryRowContext(ctx, `
		UPDATE api_keys SET revoked_at=$1, revoke_reason=$2
		WHERE id=$3 AND tenant_id=$4 AND revoked_at IS NULL
		RETURNING id, tenant_id, owner_user_id, name, actor, scope, source, created_at, expires_at, revoked_at, revoke_reason, rotated_from_id, grace_until, last_used_at`,
		now, reason, keyID, tenantID)
	k, err := scanAPIKey(row)
	if errors.Is(err, sql.ErrNoRows) {
		var exists bool
		if qerr := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM api_keys WHERE id=$1 AND tenant_id=$2)`, keyID, tenantID).Scan(&exists); qerr != nil {
			return APIKey{}, fmt.Errorf("%w: check api key: %v", ErrStore, qerr)
		}
		if exists {
			return APIKey{}, newErr(ErrConflict, "API key is already revoked")
		}
		return APIKey{}, newErr(ErrNotFound, "API key not found")
	}
	if err != nil {
		return APIKey{}, fmt.Errorf("%w: revoke api key: %v", ErrStore, err)
	}
	if err := tx.Commit(); err != nil {
		return APIKey{}, fmt.Errorf("%w: commit revoke: %v", ErrStore, err)
	}
	k.Status = apiKeyStatus(k, now)
	return k, nil
}

// RotateAPIKey issues a replacement key with the same tenant, identity and
// scope, and keeps the old key valid only until now+grace (the grace window).
func (s *Store) RotateAPIKey(ctx context.Context, tenantID, actorUserID, keyID string, grace time.Duration) (APIKeyWithSecret, error) {
	if strings.TrimSpace(keyID) == "" {
		return APIKeyWithSecret{}, newErr(ErrInvalid, "key id is required")
	}
	if grace < 0 || grace > maxRotationGrace {
		return APIKeyWithSecret{}, newErr(ErrInvalid, "grace period must be between 0 and 30 days")
	}
	now := s.now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return APIKeyWithSecret{}, fmt.Errorf("%w: begin rotate: %v", ErrStore, err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := checkAPIKeyManager(ctx, tx, tenantID, actorUserID); err != nil {
		return APIKeyWithSecret{}, err
	}
	old, err := scanAPIKey(tx.QueryRowContext(ctx, `
		SELECT id, tenant_id, owner_user_id, name, actor, scope, source, created_at, expires_at, revoked_at, revoke_reason, rotated_from_id, grace_until, last_used_at
		FROM api_keys WHERE id=$1 AND tenant_id=$2 FOR UPDATE`, keyID, tenantID))
	if errors.Is(err, sql.ErrNoRows) {
		return APIKeyWithSecret{}, newErr(ErrNotFound, "API key not found")
	}
	if err != nil {
		return APIKeyWithSecret{}, fmt.Errorf("%w: load api key: %v", ErrStore, err)
	}
	if old.RevokedAt != nil {
		return APIKeyWithSecret{}, newErr(ErrConflict, "cannot rotate a revoked API key")
	}
	if old.ExpiresAt != nil && !now.Before(*old.ExpiresAt) {
		return APIKeyWithSecret{}, newErr(ErrConflict, "cannot rotate an expired API key")
	}
	if old.GraceUntil != nil && now.Before(*old.GraceUntil) {
		return APIKeyWithSecret{}, newErr(ErrConflict, "API key is already in a rotation grace period")
	}
	secret, err := newAPIKeySecret(s.rand)
	if err != nil {
		return APIKeyWithSecret{}, err
	}
	newID, err := newPrefixedID("key", now, s.rand)
	if err != nil {
		return APIKeyWithSecret{}, err
	}
	var ownerID string
	if old.OwnerUserID != nil {
		ownerID = *old.OwnerUserID
	}
	owner := sql.NullString{String: ownerID, Valid: ownerID != ""}
	var expires *time.Time
	if old.ExpiresAt != nil {
		e := *old.ExpiresAt
		expires = &e
	}
	newKey := APIKey{
		ID:            newID,
		TenantID:      stringPtr(tenantID),
		OwnerUserID:   nullableString(owner),
		Name:          old.Name,
		Actor:         old.Actor,
		Scope:         old.Scope,
		Source:        "managed",
		CreatedAt:     now,
		ExpiresAt:     expires,
		RotatedFromID: stringPtr(old.ID),
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO api_keys (id, tenant_id, owner_user_id, name, actor, scope, secret_hash, created_at, expires_at, rotated_from_id, source)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		newKey.ID, tenantID, owner, newKey.Name, newKey.Actor, newKey.Scope, hashAPIKeySecret(secret), now, expires, old.ID, newKey.Source); err != nil {
		if isUniqueViolation(err) {
			return APIKeyWithSecret{}, newErr(ErrConflict, "API key generation collided; retry")
		}
		return APIKeyWithSecret{}, fmt.Errorf("%w: insert rotated api key: %v", ErrStore, err)
	}
	if grace > 0 {
		g := now.Add(grace)
		if _, err := tx.ExecContext(ctx, `UPDATE api_keys SET grace_until=$1 WHERE id=$2 AND tenant_id=$3`, g, old.ID, tenantID); err != nil {
			return APIKeyWithSecret{}, fmt.Errorf("%w: set rotation grace: %v", ErrStore, err)
		}
	} else {
		if _, err := tx.ExecContext(ctx, `UPDATE api_keys SET revoked_at=$1, revoke_reason='rotated' WHERE id=$2 AND tenant_id=$3`, now, old.ID, tenantID); err != nil {
			return APIKeyWithSecret{}, fmt.Errorf("%w: revoke rotated key: %v", ErrStore, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return APIKeyWithSecret{}, fmt.Errorf("%w: commit rotate: %v", ErrStore, err)
	}
	newKey.Status = apiKeyStatus(newKey, now)
	return APIKeyWithSecret{APIKey: newKey, Secret: secret}, nil
}

// AuthenticateAPIKey resolves a raw managed key secret. It returns ok=false for
// unknown, revoked, expired or post-grace keys. Last-used is recorded when a
// key successfully authenticates; a tracking failure fails authentication.
func (s *Store) AuthenticateAPIKey(ctx context.Context, rawSecret string) (APIKeyPrincipal, bool, error) {
	rawSecret = strings.TrimSpace(rawSecret)
	if rawSecret == "" {
		return APIKeyPrincipal{}, false, nil
	}
	now := s.now().UTC()
	sum := hashAPIKeySecret(rawSecret)
	var (
		p                       APIKeyPrincipal
		tenantID                sql.NullString
		storedHash              string
		expires, revoked, grace sql.NullTime
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT id, tenant_id, actor, scope, secret_hash, expires_at, revoked_at, grace_until
		FROM api_keys WHERE secret_hash=$1`, sum).
		Scan(&p.KeyID, &tenantID, &p.Actor, &p.Scope, &storedHash, &expires, &revoked, &grace)
	if errors.Is(err, sql.ErrNoRows) {
		return APIKeyPrincipal{}, false, nil
	}
	if err != nil {
		return APIKeyPrincipal{}, false, fmt.Errorf("%w: lookup api key: %v", ErrStore, err)
	}
	if subtle.ConstantTimeCompare([]byte(storedHash), []byte(sum)) != 1 {
		return APIKeyPrincipal{}, false, nil
	}
	if revoked.Valid {
		return APIKeyPrincipal{}, false, nil
	}
	if expires.Valid && !now.Before(expires.Time) {
		return APIKeyPrincipal{}, false, nil
	}
	if grace.Valid && !now.Before(grace.Time) {
		return APIKeyPrincipal{}, false, nil
	}
	if p.Scope != ScopeRead && p.Scope != ScopeWrite {
		return APIKeyPrincipal{}, false, nil
	}
	p.TenantID = tenantID.String
	p.ServiceWide = !tenantID.Valid || tenantID.String == ""
	if _, err := s.db.ExecContext(ctx, `UPDATE api_keys SET last_used_at=$1 WHERE id=$2`, now, p.KeyID); err != nil {
		return APIKeyPrincipal{}, false, fmt.Errorf("%w: record api key last_used_at: %v", ErrStore, err)
	}
	return p, true, nil
}

// ImportLegacyServiceKeys records hashes of static API_KEYS entries as
// service-wide keys (tenant_id NULL) so operators can inventory service-wide
// credentials. Existing rows are left unchanged (including revocations).
func (s *Store) ImportLegacyServiceKeys(ctx context.Context, keys []LegacyAPIKey) error {
	if len(keys) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%w: begin legacy key import: %v", ErrStore, err)
	}
	defer func() { _ = tx.Rollback() }()
	now := s.now().UTC()
	for _, k := range keys {
		_, actor, scope, err := validateAPIKeyIdentity("legacy env key", k.Actor, k.Scope)
		if err != nil {
			return err
		}
		if !keyHashRe.MatchString(k.SecretHash) {
			return newErr(ErrInvalid, "legacy api key hash is invalid")
		}
		id := "key-env-" + k.SecretHash[:16]
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO api_keys (id, tenant_id, owner_user_id, name, actor, scope, secret_hash, created_at, source)
			VALUES ($1, NULL, NULL, 'legacy env key', $2, $3, $4, $5, 'legacy-env')
			ON CONFLICT DO NOTHING`, id, actor, scope, k.SecretHash, now); err != nil {
			return fmt.Errorf("%w: import legacy api key: %v", ErrStore, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%w: commit legacy key import: %v", ErrStore, err)
	}
	return nil
}
