package accounts

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// integrationStore connects to TEST_DATABASE_URL (e.g. a localhost tunnel to
// the kavyansh PostgreSQL container) and resets the account schema. Tests are
// skipped in CI where no database is configured.
func integrationStore(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping PostgreSQL integration test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("database unreachable: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`DROP TABLE IF EXISTS messages, conversations, sessions, memberships, users, tenants CASCADE`); err != nil {
		t.Fatalf("reset schema: %v", err)
	}
	store, err := NewWithOptions(db, Options{Iterations: 1500, Rand: rand.Reader})
	if err != nil {
		t.Fatalf("NewWithOptions: %v", err)
	}
	return store, db
}

func TestIntegrationRegisterLoginSessionAndLogout(t *testing.T) {
	store, db := integrationStore(t)
	ctx := context.Background()

	// Input validation failures are safe ErrInvalid errors.
	invalidCases := []RegisterInput{
		{Email: "not-an-email", Name: "A", Password: "password123"},
		{Email: "a@example.com", Name: "   ", Password: "password123"},
		{Email: "a@example.com", Name: "A", Password: "short"},
		{Email: "a@example.com", Name: "A", Password: strings.Repeat("x", 257)},
		{Email: "a@example.com", Name: "A", Password: "password123", TenantName: strings.Repeat("t", 121)},
	}
	for i, in := range invalidCases {
		if _, err := store.Register(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid case %d err = %v, want ErrInvalid", i, err)
		}
	}

	bundle, err := store.Register(ctx, RegisterInput{
		Email: " Alice@Example.com ", Name: "Alice", Password: "password123", TenantName: "Alpha Desk",
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if !validPrefixedID("usr", bundle.Account.User.ID) || !validPrefixedID("ten", bundle.Account.Tenant.ID) {
		t.Fatalf("unexpected ids: user=%q tenant=%q", bundle.Account.User.ID, bundle.Account.Tenant.ID)
	}
	if bundle.Account.User.Email != "alice@example.com" || bundle.Account.User.Name != "Alice" {
		t.Fatalf("account user = %+v", bundle.Account.User)
	}
	if bundle.Account.Role != RoleOwner || bundle.Account.Tenant.Name != "Alpha Desk" || len(bundle.Account.Memberships) != 1 {
		t.Fatalf("account context = %+v", bundle.Account)
	}
	if len(bundle.Token) < 32 || !bundle.ExpiresAt.After(time.Now()) {
		t.Fatalf("session token/expiry not set: len=%d expires=%v", len(bundle.Token), bundle.ExpiresAt)
	}

	// Password verifier is stored hashed, never plaintext.
	var storedHash string
	if err := db.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id = $1`, bundle.Account.User.ID).Scan(&storedHash); err != nil {
		t.Fatalf("load password_hash: %v", err)
	}
	if strings.Contains(storedHash, "password123") || !verifyPassword(storedHash, "password123") {
		t.Fatalf("unexpected stored password hash: %q", storedHash)
	}

	// Duplicate email (case-insensitive) conflicts.
	if _, err := store.Register(ctx, RegisterInput{Email: "ALICE@example.com", Name: "Alice 2", Password: "password456"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate register err = %v, want ErrConflict", err)
	}

	// Login failures are generic.
	if _, err := store.Login(ctx, "alice@example.com", "wrong-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password err = %v", err)
	}
	if _, err := store.Login(ctx, "nobody@example.com", "password123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unknown email err = %v", err)
	}
	login, err := store.Login(ctx, "ALICE@example.com", "password123")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if login.Token == bundle.Token || login.Account.User.ID != bundle.Account.User.ID {
		t.Fatalf("login bundle unexpected: token same=%v user=%q", login.Token == bundle.Token, login.Account.User.ID)
	}

	ac, err := store.SessionByToken(ctx, login.Token)
	if err != nil {
		t.Fatalf("SessionByToken: %v", err)
	}
	if ac.User.ID != bundle.Account.User.ID || ac.Tenant.ID != bundle.Account.Tenant.ID || ac.Role != RoleOwner || len(ac.Memberships) != 1 {
		t.Fatalf("session context = %+v", ac)
	}
	for _, bad := range []string{"", "short", strings.Repeat("x", 64)} {
		if _, err := store.SessionByToken(ctx, bad); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("bad session token %q err = %v", bad, err)
		}
	}

	// Logout revokes the token; the registration token stays valid.
	if err := store.Logout(ctx, login.Token); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := store.SessionByToken(ctx, login.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("session after logout err = %v, want ErrUnauthenticated", err)
	}
	if _, err := store.SessionByToken(ctx, bundle.Token); err != nil {
		t.Fatalf("other session was revoked: %v", err)
	}
	if err := store.Logout(ctx, "unknown-token"); err != nil {
		t.Fatalf("Logout unknown token: %v", err)
	}

	// Expired sessions are rejected.
	if _, err := db.ExecContext(ctx, `UPDATE sessions SET expires_at = now() - interval '1 minute' WHERE token_hash = $1`, hashSessionToken(bundle.Token)); err != nil {
		t.Fatalf("expire session: %v", err)
	}
	if _, err := store.SessionByToken(ctx, bundle.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expired session err = %v, want ErrUnauthenticated", err)
	}
}

func TestIntegrationTenantsMembersAndRoles(t *testing.T) {
	store, _ := integrationStore(t)
	ctx := context.Background()

	alice, err := store.Register(ctx, RegisterInput{Email: "alice@example.com", Name: "Alice", Password: "password123", TenantName: "Alpha"})
	if err != nil {
		t.Fatalf("register alice: %v", err)
	}
	bob, err := store.Register(ctx, RegisterInput{Email: "bob@example.com", Name: "Bob", Password: "password123", TenantName: "Bob Home"})
	if err != nil {
		t.Fatalf("register bob: %v", err)
	}
	carol, err := store.Register(ctx, RegisterInput{Email: "carol@example.com", Name: "Carol", Password: "password123"})
	if err != nil {
		t.Fatalf("register carol: %v", err)
	}
	alphaID := alice.Account.Tenant.ID

	// Alice creates a second workspace; membership is owner and switching works.
	beta, err := store.CreateTenant(ctx, alice.Account.User.ID, "Beta Research")
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	if !validPrefixedID("ten", beta.ID) || beta.Name != "Beta Research" {
		t.Fatalf("created tenant = %+v", beta)
	}
	if _, err := store.CreateTenant(ctx, "usr-bad", "X"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("CreateTenant bad user err = %v", err)
	}
	if _, err := store.CreateTenant(ctx, alice.Account.User.ID, "  "); !errors.Is(err, ErrInvalid) {
		t.Fatalf("CreateTenant blank name err = %v", err)
	}
	if err := store.SwitchTenant(ctx, alice.Token, beta.ID); err != nil {
		t.Fatalf("SwitchTenant beta: %v", err)
	}
	ac, err := store.SessionByToken(ctx, alice.Token)
	if err != nil || ac.Tenant.ID != beta.ID || len(ac.Memberships) != 2 {
		t.Fatalf("switched context = %+v err=%v", ac, err)
	}
	// Bob cannot switch to Alice's workspace.
	if err := store.SwitchTenant(ctx, bob.Token, beta.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-tenant switch err = %v, want ErrForbidden", err)
	}
	if err := store.SwitchTenant(ctx, bob.Token, "ten-20260101T000000Z-deadbeef"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unknown tenant switch err = %v, want ErrForbidden", err)
	}
	if err := store.SwitchTenant(ctx, bob.Token, "not-an-id"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid tenant id err = %v, want ErrInvalid", err)
	}
	if err := store.SwitchTenant(ctx, "bad-token-value-1234567890", beta.ID); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("bad session switch err = %v, want ErrUnauthenticated", err)
	}

	// Member management in Beta: owner Alice adds Bob as viewer.
	if _, err := store.AddMember(ctx, beta.ID, RoleOwner, "nobody@example.com", RoleViewer); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("add unknown user err = %v", err)
	}
	if _, err := store.AddMember(ctx, beta.ID, RoleOwner, bob.Account.User.Email, "superuser"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("add invalid role err = %v", err)
	}
	member, err := store.AddMember(ctx, beta.ID, RoleOwner, bob.Account.User.Email, RoleViewer)
	if err != nil {
		t.Fatalf("AddMember: %v", err)
	}
	if member.UserID != bob.Account.User.ID || member.Role != RoleViewer || member.Email != "bob@example.com" {
		t.Fatalf("member = %+v", member)
	}
	if _, err := store.AddMember(ctx, beta.ID, RoleOwner, bob.Account.User.Email, RoleMember); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate member err = %v, want ErrConflict", err)
	}

	// Bob can now switch to Beta, with viewer role.
	if err := store.SwitchTenant(ctx, bob.Token, beta.ID); err != nil {
		t.Fatalf("bob switch beta: %v", err)
	}
	bobCtx, err := store.SessionByToken(ctx, bob.Token)
	if err != nil || bobCtx.Tenant.ID != beta.ID || bobCtx.Role != RoleViewer {
		t.Fatalf("bob beta context = %+v err=%v", bobCtx, err)
	}
	// Viewer cannot manage members.
	if _, err := store.AddMember(ctx, beta.ID, bobCtx.Role, carol.Account.User.Email, RoleMember); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer add member err = %v, want ErrForbidden", err)
	}
	if err := store.RemoveMember(ctx, beta.ID, bobCtx.Role, alice.Account.User.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer remove member err = %v, want ErrForbidden", err)
	}

	// Owner promotes Bob to admin; admin manages members/viewers only.
	if _, err := store.UpdateMemberRole(ctx, beta.ID, RoleOwner, bob.Account.User.ID, RoleAdmin); err != nil {
		t.Fatalf("promote bob admin: %v", err)
	}
	if _, err := store.AddMember(ctx, beta.ID, RoleAdmin, carol.Account.User.Email, RoleAdmin); !errors.Is(err, ErrForbidden) {
		t.Fatalf("admin grant admin err = %v, want ErrForbidden", err)
	}
	if _, err := store.AddMember(ctx, beta.ID, RoleAdmin, carol.Account.User.Email, RoleMember); err != nil {
		t.Fatalf("admin add member: %v", err)
	}
	if _, err := store.UpdateMemberRole(ctx, beta.ID, RoleAdmin, alice.Account.User.ID, RoleMember); !errors.Is(err, ErrForbidden) {
		t.Fatalf("admin modify owner err = %v, want ErrForbidden", err)
	}
	if err := store.RemoveMember(ctx, beta.ID, RoleAdmin, alice.Account.User.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("admin remove owner err = %v, want ErrForbidden", err)
	}

	members, err := store.ListMembers(ctx, beta.ID)
	if err != nil {
		t.Fatalf("ListMembers: %v", err)
	}
	if len(members) != 3 || members[0].Role != RoleOwner || members[1].Role != RoleAdmin || members[2].Role != RoleMember {
		t.Fatalf("members sorted = %+v", members)
	}

	// Last owner protection: Alice cannot be demoted or removed while sole owner.
	if _, err := store.UpdateMemberRole(ctx, beta.ID, RoleOwner, alice.Account.User.ID, RoleMember); !errors.Is(err, ErrConflict) {
		t.Fatalf("demote last owner err = %v, want ErrConflict", err)
	}
	if err := store.RemoveMember(ctx, beta.ID, RoleOwner, alice.Account.User.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("remove last owner err = %v, want ErrConflict", err)
	}
	// Promote Bob to owner (owner can grant owner), then Bob can remove Alice.
	if _, err := store.UpdateMemberRole(ctx, beta.ID, RoleOwner, bob.Account.User.ID, RoleOwner); err != nil {
		t.Fatalf("promote bob owner: %v", err)
	}
	if err := store.RemoveMember(ctx, beta.ID, RoleOwner, alice.Account.User.ID); err != nil {
		t.Fatalf("remove co-owner: %v", err)
	}
	if err := store.RemoveMember(ctx, beta.ID, RoleOwner, bob.Account.User.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("remove sole remaining owner err = %v, want ErrConflict", err)
	}
	if _, err := store.UpdateMemberRole(ctx, beta.ID, RoleOwner, "usr-20260101T000000Z-deadbeef", RoleMember); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update unknown member err = %v, want ErrNotFound", err)
	}
	if err := store.RemoveMember(ctx, beta.ID, RoleOwner, carol.Account.User.ID); err != nil {
		t.Fatalf("owner remove member: %v", err)
	}

	// Removing Alice's own Beta membership happened above, but her session was
	// in Beta; that session must no longer resolve.
	if _, err := store.SessionByToken(ctx, alice.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("session in removed workspace err = %v, want ErrUnauthenticated", err)
	}
	// Alpha still lists Alice as owner.
	alphaMembers, err := store.ListMembers(ctx, alphaID)
	if err != nil || len(alphaMembers) != 1 || alphaMembers[0].UserID != alice.Account.User.ID {
		t.Fatalf("alpha members = %+v err=%v", alphaMembers, err)
	}
}
