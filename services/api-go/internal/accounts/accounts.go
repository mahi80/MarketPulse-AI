// Package accounts implements PostgreSQL-backed multi-tenant user accounts:
// users, workspaces (tenants), memberships with roles, and opaque sessions.
//
// Every workspace-owned record is scoped by tenant_id and every membership
// check is performed server-side. Passwords are stored as PBKDF2-HMAC-SHA256
// verifiers (stdlib only) and session tokens are stored as SHA-256 hashes.
package accounts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

var (
	// ErrInvalid marks input validation failures with a safe public message.
	ErrInvalid = errors.New("invalid account input")
	// ErrConflict marks uniqueness or last-owner conflicts.
	ErrConflict = errors.New("account conflict")
	// ErrInvalidCredentials is returned for any failed login attempt.
	ErrInvalidCredentials = errors.New("invalid email or password")
	// ErrUnauthenticated is returned when a session is missing, expired or revoked.
	ErrUnauthenticated = errors.New("authentication required")
	// ErrForbidden is returned when the caller role cannot perform an action.
	ErrForbidden = errors.New("forbidden")
	// ErrNotFound is returned when a tenant or membership is not found.
	ErrNotFound = errors.New("not found")
	// ErrUserNotFound is returned when adding a member by an unknown email.
	ErrUserNotFound = errors.New("user not found")
	// ErrSingleTenant rejects operations that would create a second workspace
	// while the store is in fail-closed single-tenant mode.
	ErrSingleTenant = errors.New("single-tenant deployment does not allow additional workspaces")
	// ErrStore wraps unexpected database errors.
	ErrStore = errors.New("account store failure")
)

const (
	RoleOwner  = "owner"
	RoleAdmin  = "admin"
	RoleMember = "member"
	RoleViewer = "viewer"

	defaultSessionTTL = 30 * 24 * time.Hour
	defaultIterations = 600_000

	maxNameRunes     = 120
	maxTenantRunes   = 120
	maxEmailBytes    = 254
	minPasswordBytes = 8
	maxPasswordBytes = 256
)

// kindError carries a user-safe message while preserving errors.Is matching.
type kindError struct {
	kind error
	msg  string
}

func (e *kindError) Error() string {
	if e.msg != "" {
		return e.msg
	}
	return e.kind.Error()
}

func (e *kindError) Unwrap() error { return e.kind }

func newErr(kind error, msg string) error { return &kindError{kind: kind, msg: msg} }

// User is a registered account profile.
type User struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

// Tenant is an isolated workspace.
type Tenant struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

// Membership links a user to a tenant with a role.
type Membership struct {
	TenantID   string    `json:"tenant_id"`
	TenantName string    `json:"tenant_name"`
	Role       string    `json:"role"`
	JoinedAt   time.Time `json:"joined_at"`
}

// Member is a tenant member with profile fields for the members UI.
type Member struct {
	UserID   string    `json:"user_id"`
	Email    string    `json:"email"`
	Name     string    `json:"name"`
	Role     string    `json:"role"`
	JoinedAt time.Time `json:"joined_at"`
}

// AuthContext is the authenticated user's active workspace context.
type AuthContext struct {
	User        User         `json:"user"`
	Tenant      Tenant       `json:"tenant"`
	Role        string       `json:"role"`
	Memberships []Membership `json:"memberships"`
}

// SessionBundle is returned by register/login. Token is the raw session secret
// and is only ever sent to the client inside an HttpOnly cookie.
type SessionBundle struct {
	Account   AuthContext
	Token     string
	ExpiresAt time.Time
}

// RegisterInput carries public signup fields.
type RegisterInput struct {
	Email      string
	Name       string
	Password   string
	TenantName string
}

// Options configures a Store. Zero values use production defaults.
type Options struct {
	SessionTTL time.Duration
	Iterations int
	Now        func() time.Time
	Rand       io.Reader
	// SingleTenant rejects registration after the first workspace and all
	// additional workspace creation. Concurrent registration is serialized
	// with a transaction-scoped advisory lock.
	SingleTenant bool
}

// Store is the PostgreSQL-backed account repository.
type Store struct {
	db           *sql.DB
	now          func() time.Time
	rand         io.Reader
	sessionTTL   time.Duration
	iterations   int
	dummyHash    string
	singleTenant bool
}

type dbtx interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

var schemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS users (
		id TEXT PRIMARY KEY,
		email TEXT NOT NULL UNIQUE,
		name TEXT NOT NULL,
		password_hash TEXT NOT NULL,
		created_at TIMESTAMPTZ NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS tenants (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		created_at TIMESTAMPTZ NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS memberships (
		tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
		user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		role TEXT NOT NULL CHECK (role IN ('owner','admin','member','viewer')),
		created_at TIMESTAMPTZ NOT NULL,
		PRIMARY KEY (tenant_id, user_id)
	)`,
	`CREATE INDEX IF NOT EXISTS memberships_user_idx ON memberships(user_id)`,
	`CREATE TABLE IF NOT EXISTS sessions (
		token_hash TEXT PRIMARY KEY,
		user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		active_tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
		created_at TIMESTAMPTZ NOT NULL,
		expires_at TIMESTAMPTZ NOT NULL,
		revoked_at TIMESTAMPTZ
	)`,
	`CREATE INDEX IF NOT EXISTS sessions_user_idx ON sessions(user_id)`,
	`CREATE TABLE IF NOT EXISTS api_keys (
		id TEXT PRIMARY KEY,
		tenant_id TEXT REFERENCES tenants(id) ON DELETE CASCADE,
		owner_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
		name TEXT NOT NULL,
		actor TEXT NOT NULL,
		scope TEXT NOT NULL CHECK (scope IN ('read','write')),
		secret_hash TEXT NOT NULL UNIQUE,
		created_at TIMESTAMPTZ NOT NULL,
		expires_at TIMESTAMPTZ,
		revoked_at TIMESTAMPTZ,
		revoke_reason TEXT NOT NULL DEFAULT '',
		rotated_from_id TEXT,
		grace_until TIMESTAMPTZ,
		last_used_at TIMESTAMPTZ,
		source TEXT NOT NULL DEFAULT 'managed'
	)`,
	`CREATE INDEX IF NOT EXISTS api_keys_tenant_idx ON api_keys(tenant_id)`,
}

// New builds a Store with production defaults and applies the schema.
func New(db *sql.DB) (*Store, error) {
	return NewWithOptions(db, Options{})
}

// NewWithOptions builds a Store and applies the idempotent schema migrations.
func NewWithOptions(db *sql.DB, opts Options) (*Store, error) {
	if db == nil {
		return nil, errors.New("accounts: database handle is required")
	}
	if opts.SessionTTL <= 0 {
		opts.SessionTTL = defaultSessionTTL
	}
	if opts.Iterations <= 0 {
		opts.Iterations = defaultIterations
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Rand == nil {
		opts.Rand = rand.Reader
	}
	for _, stmt := range schemaStatements {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			return nil, fmt.Errorf("%w: migrate: %v", ErrStore, err)
		}
	}
	dummy, err := hashPassword("marketpulse-invalid-placeholder", opts.Iterations, opts.Rand)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrStore, err)
	}
	return &Store{
		db:           db,
		now:          opts.Now,
		rand:         opts.Rand,
		sessionTTL:   opts.SessionTTL,
		iterations:   opts.Iterations,
		dummyHash:    dummy,
		singleTenant: opts.SingleTenant,
	}, nil
}

// Ping verifies database connectivity for readiness probes.
func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.db == nil {
		return errors.New("accounts: not configured")
	}
	return s.db.PingContext(ctx)
}

// CountTenants returns the number of workspaces in the database so startup and
// readiness can enforce the fail-closed single-tenant deployment guard.
func (s *Store) CountTenants(ctx context.Context) (int, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("accounts: not configured")
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM tenants`).Scan(&n); err != nil {
		return 0, fmt.Errorf("%w: count tenants: %v", ErrStore, err)
	}
	return n, nil
}

// SoleTenantID returns the single workspace ID when exactly one exists.
func (s *Store) SoleTenantID(ctx context.Context) (string, error) {
	if s == nil || s.db == nil {
		return "", errors.New("accounts: not configured")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM tenants ORDER BY created_at ASC, id ASC LIMIT 2`)
	if err != nil {
		return "", fmt.Errorf("%w: list tenants: %v", ErrStore, err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return "", fmt.Errorf("%w: scan tenant: %v", ErrStore, err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("%w: tenant rows: %v", ErrStore, err)
	}
	if len(ids) != 1 {
		return "", newErr(ErrSingleTenant, fmt.Sprintf("single-tenant deployment requires exactly one workspace (found %d)", len(ids)))
	}
	return ids[0], nil
}

// lockSingleTenant serializes registration in single-tenant mode and rejects
// registration once any workspace exists. The advisory lock is released when
// the transaction commits or rolls back.
func lockSingleTenant(ctx context.Context, tx *sql.Tx) error {
	const lockKey = 735019431
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, lockKey); err != nil {
		return fmt.Errorf("%w: single-tenant lock: %v", ErrStore, err)
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM tenants`).Scan(&n); err != nil {
		return fmt.Errorf("%w: count tenants: %v", ErrStore, err)
	}
	if n > 0 {
		return newErr(ErrSingleTenant, ErrSingleTenant.Error())
	}
	return nil
}

// ValidRole reports whether role is a known membership role.
func ValidRole(role string) bool {
	switch role {
	case RoleOwner, RoleAdmin, RoleMember, RoleViewer:
		return true
	default:
		return false
	}
}

// CanWrite reports whether role may mutate workspace data.
func CanWrite(role string) bool {
	return role == RoleOwner || role == RoleAdmin || role == RoleMember
}

// CanManageMembers reports whether role may view/manage the member list.
func CanManageMembers(role string) bool {
	return role == RoleOwner || role == RoleAdmin
}

// CanManageRole reports whether actorRole may add, modify or remove a member
// holding targetRole. Owners manage every role; admins manage members/viewers.
func CanManageRole(actorRole, targetRole string) bool {
	if !ValidRole(actorRole) || !ValidRole(targetRole) {
		return false
	}
	switch actorRole {
	case RoleOwner:
		return true
	case RoleAdmin:
		return targetRole == RoleMember || targetRole == RoleViewer
	default:
		return false
	}
}

var (
	emailRe   = regexp.MustCompile(`^[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}$`)
	idPattern = `^%s-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`
)

func validPrefixedID(prefix, id string) bool {
	re := regexp.MustCompile(fmt.Sprintf(idPattern, prefix))
	return re.MatchString(id)
}

// ValidTenantID reports whether id has the canonical workspace identifier
// form. HTTP and CLI edges validate tenant IDs with it before using an ID as a
// directory component under DATA_DIR/tenants.
func ValidTenantID(id string) bool { return validPrefixedID("ten", id) }

func normalizeEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" {
		return "", newErr(ErrInvalid, "email is required")
	}
	if len(email) > maxEmailBytes || !emailRe.MatchString(email) {
		return "", newErr(ErrInvalid, "email is invalid")
	}
	return email, nil
}

func normalizeName(raw, field string, maxRunes int) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", newErr(ErrInvalid, field+" is required")
	}
	if len([]rune(name)) > maxRunes {
		return "", newErr(ErrInvalid, fmt.Sprintf("%s must be at most %d characters", field, maxRunes))
	}
	return name, nil
}

func validatePassword(password string) error {
	if len(password) < minPasswordBytes {
		return newErr(ErrInvalid, fmt.Sprintf("password must be at least %d characters", minPasswordBytes))
	}
	if len(password) > maxPasswordBytes {
		return newErr(ErrInvalid, fmt.Sprintf("password must be at most %d characters", maxPasswordBytes))
	}
	return nil
}

func newPrefixedID(prefix string, t time.Time, r io.Reader) (string, error) {
	b := make([]byte, 4)
	if _, err := io.ReadFull(r, b); err != nil {
		return "", fmt.Errorf("%w: generate id: %v", ErrStore, err)
	}
	return prefix + "-" + t.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b), nil
}

func newSessionToken(r io.Reader) (string, error) {
	b := make([]byte, 32)
	if _, err := io.ReadFull(r, b); err != nil {
		return "", fmt.Errorf("%w: generate session token: %v", ErrStore, err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashSessionToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (s *Store) insertSession(ctx context.Context, q dbtx, userID, tenantID string, now time.Time) (token string, expires time.Time, err error) {
	token, err = newSessionToken(s.rand)
	if err != nil {
		return "", time.Time{}, err
	}
	expires = now.Add(s.sessionTTL)
	_, err = q.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, user_id, active_tenant_id, created_at, expires_at) VALUES ($1,$2,$3,$4,$5)`,
		hashSessionToken(token), userID, tenantID, now, expires)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("%w: create session: %v", ErrStore, err)
	}
	return token, expires, nil
}

// Register creates a user, their first workspace (tenant) with an owner
// membership, and an authenticated session in one transaction.
func (s *Store) Register(ctx context.Context, in RegisterInput) (SessionBundle, error) {
	email, err := normalizeEmail(in.Email)
	if err != nil {
		return SessionBundle{}, err
	}
	name, err := normalizeName(in.Name, "name", maxNameRunes)
	if err != nil {
		return SessionBundle{}, err
	}
	if err := validatePassword(in.Password); err != nil {
		return SessionBundle{}, err
	}
	tenantName := strings.TrimSpace(in.TenantName)
	if tenantName == "" {
		tenantName = name + " workspace"
	}
	if len([]rune(tenantName)) > maxTenantRunes {
		return SessionBundle{}, newErr(ErrInvalid, fmt.Sprintf("tenant_name must be at most %d characters", maxTenantRunes))
	}
	passwordHash, err := hashPassword(in.Password, s.iterations, s.rand)
	if err != nil {
		return SessionBundle{}, fmt.Errorf("%w: %v", ErrStore, err)
	}
	now := s.now().UTC()
	userID, err := newPrefixedID("usr", now, s.rand)
	if err != nil {
		return SessionBundle{}, err
	}
	tenantID, err := newPrefixedID("ten", now, s.rand)
	if err != nil {
		return SessionBundle{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SessionBundle{}, fmt.Errorf("%w: begin: %v", ErrStore, err)
	}
	defer func() { _ = tx.Rollback() }()

	if s.singleTenant {
		if err := lockSingleTenant(ctx, tx); err != nil {
			return SessionBundle{}, err
		}
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO users (id, email, name, password_hash, created_at) VALUES ($1,$2,$3,$4,$5)`,
		userID, email, name, passwordHash, now); err != nil {
		if isUniqueViolation(err) {
			return SessionBundle{}, newErr(ErrConflict, "email is already registered")
		}
		return SessionBundle{}, fmt.Errorf("%w: create user: %v", ErrStore, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO tenants (id, name, created_at) VALUES ($1,$2,$3)`,
		tenantID, tenantName, now); err != nil {
		return SessionBundle{}, fmt.Errorf("%w: create tenant: %v", ErrStore, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO memberships (tenant_id, user_id, role, created_at) VALUES ($1,$2,$3,$4)`,
		tenantID, userID, RoleOwner, now); err != nil {
		return SessionBundle{}, fmt.Errorf("%w: create membership: %v", ErrStore, err)
	}
	if s.singleTenant {
		var workspaceCount int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM tenants`).Scan(&workspaceCount); err != nil {
			return SessionBundle{}, fmt.Errorf("%w: count tenants: %v", ErrStore, err)
		}
		if workspaceCount > 1 {
			return SessionBundle{}, newErr(ErrSingleTenant, ErrSingleTenant.Error())
		}
	}
	token, expires, err := s.insertSession(ctx, tx, userID, tenantID, now)
	if err != nil {
		return SessionBundle{}, err
	}
	if err := tx.Commit(); err != nil {
		return SessionBundle{}, fmt.Errorf("%w: commit: %v", ErrStore, err)
	}

	memberships := []Membership{{TenantID: tenantID, TenantName: tenantName, Role: RoleOwner, JoinedAt: now}}
	return SessionBundle{
		Account: AuthContext{
			User:        User{ID: userID, Email: email, Name: name, CreatedAt: now},
			Tenant:      Tenant{ID: tenantID, Name: tenantName, CreatedAt: now},
			Role:        RoleOwner,
			Memberships: memberships,
		},
		Token:     token,
		ExpiresAt: expires,
	}, nil
}

// Login verifies credentials and starts a session in the user's earliest
// membership. Unknown emails still run a verifier to reduce timing signals.
func (s *Store) Login(ctx context.Context, emailRaw, password string) (SessionBundle, error) {
	email, err := normalizeEmail(emailRaw)
	if err != nil || password == "" {
		return SessionBundle{}, ErrInvalidCredentials
	}
	var user User
	var passwordHash string
	err = s.db.QueryRowContext(ctx,
		`SELECT id, email, name, created_at, password_hash FROM users WHERE email = $1`, email).
		Scan(&user.ID, &user.Email, &user.Name, &user.CreatedAt, &passwordHash)
	if errors.Is(err, sql.ErrNoRows) {
		_ = verifyPassword(s.dummyHash, password)
		return SessionBundle{}, ErrInvalidCredentials
	}
	if err != nil {
		return SessionBundle{}, fmt.Errorf("%w: load user: %v", ErrStore, err)
	}
	if !verifyPassword(passwordHash, password) {
		return SessionBundle{}, ErrInvalidCredentials
	}
	if iters := passwordIterations(passwordHash); iters > 0 && iters < s.iterations {
		newHash, herr := hashPassword(password, s.iterations, s.rand)
		if herr != nil {
			return SessionBundle{}, fmt.Errorf("%w: %v", ErrStore, herr)
		}
		if _, uerr := s.db.ExecContext(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, user.ID, newHash); uerr != nil {
			return SessionBundle{}, fmt.Errorf("%w: rehash password: %v", ErrStore, uerr)
		}
	}
	var tenant Tenant
	var role string
	var joined time.Time
	err = s.db.QueryRowContext(ctx,
		`SELECT t.id, t.name, t.created_at, m.role, m.created_at
		 FROM memberships m JOIN tenants t ON t.id = m.tenant_id
		 WHERE m.user_id = $1 ORDER BY m.created_at ASC, t.id ASC LIMIT 1`, user.ID).
		Scan(&tenant.ID, &tenant.Name, &tenant.CreatedAt, &role, &joined)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionBundle{}, fmt.Errorf("%w: user has no workspace", ErrStore)
	}
	if err != nil {
		return SessionBundle{}, fmt.Errorf("%w: load workspace: %v", ErrStore, err)
	}
	now := s.now().UTC()
	token, expires, err := s.insertSession(ctx, s.db, user.ID, tenant.ID, now)
	if err != nil {
		return SessionBundle{}, err
	}
	memberships, err := listMemberships(ctx, s.db, user.ID)
	if err != nil {
		return SessionBundle{}, err
	}
	return SessionBundle{
		Account: AuthContext{
			User:        user,
			Tenant:      tenant,
			Role:        role,
			Memberships: memberships,
		},
		Token:     token,
		ExpiresAt: expires,
	}, nil
}

// Logout revokes the session identified by rawToken. Unknown tokens are a no-op.
func (s *Store) Logout(ctx context.Context, rawToken string) error {
	if strings.TrimSpace(rawToken) == "" {
		return nil
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET revoked_at = $2 WHERE token_hash = $1 AND revoked_at IS NULL`,
		hashSessionToken(rawToken), s.now().UTC()); err != nil {
		return fmt.Errorf("%w: revoke session: %v", ErrStore, err)
	}
	return nil
}

// SessionByToken resolves a raw session cookie token to its user and active
// tenant context. Expired or revoked sessions return ErrUnauthenticated.
func (s *Store) SessionByToken(ctx context.Context, rawToken string) (AuthContext, error) {
	token := strings.TrimSpace(rawToken)
	if token == "" || len(token) < 20 {
		return AuthContext{}, newErr(ErrUnauthenticated, "session is missing or invalid")
	}
	now := s.now().UTC()
	var ac AuthContext
	var expires time.Time
	err := s.db.QueryRowContext(ctx,
		`SELECT s.expires_at, u.id, u.email, u.name, u.created_at,
		        t.id, t.name, t.created_at, m.role
		 FROM sessions s
		 JOIN users u ON u.id = s.user_id
		 JOIN tenants t ON t.id = s.active_tenant_id
		 JOIN memberships m ON m.tenant_id = s.active_tenant_id AND m.user_id = s.user_id
		 WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > $2`,
		hashSessionToken(token), now).
		Scan(&expires, &ac.User.ID, &ac.User.Email, &ac.User.Name, &ac.User.CreatedAt,
			&ac.Tenant.ID, &ac.Tenant.Name, &ac.Tenant.CreatedAt, &ac.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return AuthContext{}, newErr(ErrUnauthenticated, "session is expired or invalid")
	}
	if err != nil {
		return AuthContext{}, fmt.Errorf("%w: load session: %v", ErrStore, err)
	}
	memberships, err := listMemberships(ctx, s.db, ac.User.ID)
	if err != nil {
		return AuthContext{}, err
	}
	ac.Memberships = memberships
	return ac, nil
}

func listMemberships(ctx context.Context, q dbtx, userID string) ([]Membership, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT m.tenant_id, t.name, m.role, m.created_at
		 FROM memberships m JOIN tenants t ON t.id = m.tenant_id
		 WHERE m.user_id = $1 ORDER BY m.created_at ASC, m.tenant_id ASC`, userID)
	if err != nil {
		return nil, fmt.Errorf("%w: list memberships: %v", ErrStore, err)
	}
	defer rows.Close()
	memberships := make([]Membership, 0)
	for rows.Next() {
		var m Membership
		if err := rows.Scan(&m.TenantID, &m.TenantName, &m.Role, &m.JoinedAt); err != nil {
			return nil, fmt.Errorf("%w: scan membership: %v", ErrStore, err)
		}
		memberships = append(memberships, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%w: membership rows: %v", ErrStore, err)
	}
	return memberships, nil
}

// CreateTenant creates a new workspace owned by userID.
func (s *Store) CreateTenant(ctx context.Context, userID, nameRaw string) (Tenant, error) {
	if s.singleTenant {
		return Tenant{}, newErr(ErrSingleTenant, ErrSingleTenant.Error())
	}
	if !validPrefixedID("usr", userID) {
		return Tenant{}, newErr(ErrNotFound, "user not found")
	}
	name, err := normalizeName(nameRaw, "name", maxTenantRunes)
	if err != nil {
		return Tenant{}, newErr(ErrInvalid, "workspace name is required and must be at most 120 characters")
	}
	now := s.now().UTC()
	tenantID, err := newPrefixedID("ten", now, s.rand)
	if err != nil {
		return Tenant{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Tenant{}, fmt.Errorf("%w: begin: %v", ErrStore, err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO tenants (id, name, created_at) VALUES ($1,$2,$3)`, tenantID, name, now); err != nil {
		return Tenant{}, fmt.Errorf("%w: create tenant: %v", ErrStore, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO memberships (tenant_id, user_id, role, created_at) VALUES ($1,$2,$3,$4)`,
		tenantID, userID, RoleOwner, now); err != nil {
		return Tenant{}, fmt.Errorf("%w: create membership: %v", ErrStore, err)
	}
	if err := tx.Commit(); err != nil {
		return Tenant{}, fmt.Errorf("%w: commit: %v", ErrStore, err)
	}
	return Tenant{ID: tenantID, Name: name, CreatedAt: now}, nil
}

// SwitchTenant moves the session's active workspace after verifying that the
// session user is a member of tenantID.
func (s *Store) SwitchTenant(ctx context.Context, rawToken, tenantID string) error {
	if !validPrefixedID("ten", tenantID) {
		return newErr(ErrInvalid, "invalid tenant_id")
	}
	token := strings.TrimSpace(rawToken)
	if token == "" {
		return newErr(ErrUnauthenticated, "session is missing or invalid")
	}
	now := s.now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%w: begin: %v", ErrStore, err)
	}
	defer func() { _ = tx.Rollback() }()
	var userID string
	err = tx.QueryRowContext(ctx,
		`SELECT user_id FROM sessions WHERE token_hash = $1 AND revoked_at IS NULL AND expires_at > $2 FOR UPDATE`,
		hashSessionToken(token), now).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return newErr(ErrUnauthenticated, "session is expired or invalid")
	}
	if err != nil {
		return fmt.Errorf("%w: load session: %v", ErrStore, err)
	}
	var exists int
	if err := tx.QueryRowContext(ctx,
		`SELECT 1 FROM memberships WHERE tenant_id = $1 AND user_id = $2`, tenantID, userID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return newErr(ErrForbidden, "not a member of this workspace")
		}
		return fmt.Errorf("%w: verify membership: %v", ErrStore, err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE sessions SET active_tenant_id = $1 WHERE token_hash = $2`,
		tenantID, hashSessionToken(token)); err != nil {
		return fmt.Errorf("%w: switch tenant: %v", ErrStore, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%w: commit: %v", ErrStore, err)
	}
	return nil
}

// ListMembers returns all members of tenantID ordered by role then email.
func (s *Store) ListMembers(ctx context.Context, tenantID string) ([]Member, error) {
	if !validPrefixedID("ten", tenantID) {
		return nil, newErr(ErrInvalid, "invalid tenant_id")
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT m.user_id, u.email, u.name, m.role, m.created_at
		 FROM memberships m JOIN users u ON u.id = m.user_id
		 WHERE m.tenant_id = $1`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("%w: list members: %v", ErrStore, err)
	}
	defer rows.Close()
	members := make([]Member, 0)
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.UserID, &m.Email, &m.Name, &m.Role, &m.JoinedAt); err != nil {
			return nil, fmt.Errorf("%w: scan member: %v", ErrStore, err)
		}
		members = append(members, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%w: member rows: %v", ErrStore, err)
	}
	sort.Slice(members, func(i, j int) bool {
		ri, rj := roleWeight(members[i].Role), roleWeight(members[j].Role)
		if ri != rj {
			return ri < rj
		}
		return members[i].Email < members[j].Email
	})
	return members, nil
}

func roleWeight(role string) int {
	switch role {
	case RoleOwner:
		return 0
	case RoleAdmin:
		return 1
	case RoleMember:
		return 2
	case RoleViewer:
		return 3
	default:
		return 4
	}
}

// AddMember attaches an already-registered user (by email) to tenantID.
func (s *Store) AddMember(ctx context.Context, tenantID, actorRole, emailRaw, role string) (Member, error) {
	if !ValidRole(role) {
		return Member{}, newErr(ErrInvalid, "role must be owner, admin, member or viewer")
	}
	if !CanManageRole(actorRole, role) {
		return Member{}, newErr(ErrForbidden, "your role cannot grant this role")
	}
	email, err := normalizeEmail(emailRaw)
	if err != nil {
		return Member{}, err
	}
	var userID string
	err = s.db.QueryRowContext(ctx, `SELECT id FROM users WHERE email = $1`, email).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return Member{}, newErr(ErrUserNotFound, "no registered user with that email")
	}
	if err != nil {
		return Member{}, fmt.Errorf("%w: find user: %v", ErrStore, err)
	}
	now := s.now().UTC()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO memberships (tenant_id, user_id, role, created_at) VALUES ($1,$2,$3,$4)`,
		tenantID, userID, role, now); err != nil {
		if isUniqueViolation(err) {
			return Member{}, newErr(ErrConflict, "user is already a member of this workspace")
		}
		return Member{}, fmt.Errorf("%w: add member: %v", ErrStore, err)
	}
	return s.memberByID(ctx, tenantID, userID)
}

func (s *Store) memberByID(ctx context.Context, tenantID, userID string) (Member, error) {
	var m Member
	err := s.db.QueryRowContext(ctx,
		`SELECT m.user_id, u.email, u.name, m.role, m.created_at
		 FROM memberships m JOIN users u ON u.id = m.user_id
		 WHERE m.tenant_id = $1 AND m.user_id = $2`, tenantID, userID).
		Scan(&m.UserID, &m.Email, &m.Name, &m.Role, &m.JoinedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Member{}, newErr(ErrNotFound, "member not found")
	}
	if err != nil {
		return Member{}, fmt.Errorf("%w: load member: %v", ErrStore, err)
	}
	return m, nil
}

// UpdateMemberRole changes a member's role, protecting the last owner.
func (s *Store) UpdateMemberRole(ctx context.Context, tenantID, actorRole, targetUserID, newRole string) (Member, error) {
	if !ValidRole(newRole) {
		return Member{}, newErr(ErrInvalid, "role must be owner, admin, member or viewer")
	}
	if !validPrefixedID("usr", targetUserID) {
		return Member{}, newErr(ErrNotFound, "member not found")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Member{}, fmt.Errorf("%w: begin: %v", ErrStore, err)
	}
	defer func() { _ = tx.Rollback() }()
	var currentRole string
	err = tx.QueryRowContext(ctx,
		`SELECT role FROM memberships WHERE tenant_id = $1 AND user_id = $2 FOR UPDATE`,
		tenantID, targetUserID).Scan(&currentRole)
	if errors.Is(err, sql.ErrNoRows) {
		return Member{}, newErr(ErrNotFound, "member not found")
	}
	if err != nil {
		return Member{}, fmt.Errorf("%w: load member role: %v", ErrStore, err)
	}
	if !CanManageRole(actorRole, currentRole) || !CanManageRole(actorRole, newRole) {
		return Member{}, newErr(ErrForbidden, "your role cannot change this member to that role")
	}
	if currentRole == RoleOwner && newRole != RoleOwner {
		owners, err := countOwners(ctx, tx, tenantID)
		if err != nil {
			return Member{}, err
		}
		if owners <= 1 {
			return Member{}, newErr(ErrConflict, "cannot demote the last owner of a workspace")
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE memberships SET role = $1 WHERE tenant_id = $2 AND user_id = $3`,
		newRole, tenantID, targetUserID); err != nil {
		return Member{}, fmt.Errorf("%w: update member role: %v", ErrStore, err)
	}
	var m Member
	err = tx.QueryRowContext(ctx,
		`SELECT m.user_id, u.email, u.name, m.role, m.created_at
		 FROM memberships m JOIN users u ON u.id = m.user_id
		 WHERE m.tenant_id = $1 AND m.user_id = $2`, tenantID, targetUserID).
		Scan(&m.UserID, &m.Email, &m.Name, &m.Role, &m.JoinedAt)
	if err != nil {
		return Member{}, fmt.Errorf("%w: load updated member: %v", ErrStore, err)
	}
	if err := tx.Commit(); err != nil {
		return Member{}, fmt.Errorf("%w: commit: %v", ErrStore, err)
	}
	return m, nil
}

// RemoveMember removes a member, protecting the last owner.
func (s *Store) RemoveMember(ctx context.Context, tenantID, actorRole, targetUserID string) error {
	if !validPrefixedID("usr", targetUserID) {
		return newErr(ErrNotFound, "member not found")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%w: begin: %v", ErrStore, err)
	}
	defer func() { _ = tx.Rollback() }()
	var currentRole string
	err = tx.QueryRowContext(ctx,
		`SELECT role FROM memberships WHERE tenant_id = $1 AND user_id = $2 FOR UPDATE`,
		tenantID, targetUserID).Scan(&currentRole)
	if errors.Is(err, sql.ErrNoRows) {
		return newErr(ErrNotFound, "member not found")
	}
	if err != nil {
		return fmt.Errorf("%w: load member role: %v", ErrStore, err)
	}
	if !CanManageRole(actorRole, currentRole) {
		return newErr(ErrForbidden, "your role cannot remove this member")
	}
	if currentRole == RoleOwner {
		owners, err := countOwners(ctx, tx, tenantID)
		if err != nil {
			return err
		}
		if owners <= 1 {
			return newErr(ErrConflict, "cannot remove the last owner of a workspace")
		}
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM memberships WHERE tenant_id = $1 AND user_id = $2`, tenantID, targetUserID); err != nil {
		return fmt.Errorf("%w: remove member: %v", ErrStore, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%w: commit: %v", ErrStore, err)
	}
	return nil
}

func countOwners(ctx context.Context, q dbtx, tenantID string) (int, error) {
	var n int
	if err := q.QueryRowContext(ctx,
		`SELECT count(*) FROM memberships WHERE tenant_id = $1 AND role = 'owner'`, tenantID).Scan(&n); err != nil {
		return 0, fmt.Errorf("%w: count owners: %v", ErrStore, err)
	}
	return n, nil
}
