package httpapi

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
)

func TestTenantPolicySingleTenantFailClosed(t *testing.T) {
	owner := testAccountContext("owner")
	s, _, _ := authTestServer(t, config.Config{Env: "test", Version: "test", DataDir: t.TempDir()})
	store := &fakeAccountStore{}
	store.sessionFn = func(ctx context.Context, token string) (accounts.AuthContext, error) {
		if token == "owner-token" {
			return owner, nil
		}
		return accounts.AuthContext{}, accounts.ErrUnauthenticated
	}
	store.countTenantsFn = func(context.Context) (int, error) { return 1, nil }
	store.soleTenantFn = func(context.Context) (string, error) { return owner.Tenant.ID, nil }
	store.registerFn = func(context.Context, accounts.RegisterInput) (accounts.SessionBundle, error) {
		return accounts.SessionBundle{}, errors.New("register should not be called")
	}
	store.createTenantFn = func(context.Context, string, string) (accounts.Tenant, error) {
		return accounts.Tenant{}, errors.New("create tenant should not be called")
	}
	s.accounts = store
	h := s.Handler()

	// Matching sole workspace is allowed on file-backed research endpoints.
	rec := jsonRequest(t, h, http.MethodGet, "/api/v1/watchlists", "", "owner-token", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("matching sole tenant read status=%d body=%s", rec.Code, rec.Body.String())
	}
	// A session whose active tenant is not the sole workspace is rejected.
	store.soleTenantFn = func(context.Context) (string, error) { return "ten-20261228T100000Z-eeeeeeee", nil }
	rec = jsonRequest(t, h, http.MethodGet, "/api/v1/watchlists", "", "owner-token", "", "")
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "tenant_mismatch") {
		t.Fatalf("mismatched tenant status=%d body=%s", rec.Code, rec.Body.String())
	}
	// An unverifiable policy fails closed rather than allowing access.
	store.soleTenantFn = func(context.Context) (string, error) { return "", errors.New("db down") }
	rec = jsonRequest(t, h, http.MethodGet, "/api/v1/watchlists", "", "owner-token", "", "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "tenant_policy_unverified") {
		t.Fatalf("unverified tenant policy status=%d body=%s", rec.Code, rec.Body.String())
	}
	store.soleTenantFn = func(context.Context) (string, error) { return owner.Tenant.ID, nil }

	// Registration stops once the sole workspace exists, before calling the store.
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/register",
		`{"email":"second@example.com","name":"Second","password":"password123"}`, "", "", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "single-tenant") {
		t.Fatalf("second registration status=%d body=%s", rec.Code, rec.Body.String())
	}
	// Additional workspace creation is rejected.
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/tenants",
		`{"name":"Second"}`, "owner-token", "", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "single-tenant") {
		t.Fatalf("create tenant in single mode status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestTenantPolicyMultiTenantDisablesUnscopedFileStores(t *testing.T) {
	owner := testAccountContext("owner")
	s, _, _ := authTestServer(t, config.Config{
		Env: "test", Version: "test", DataDir: t.TempDir(), AllowMultiTenant: true,
		APIKeys: testAPIKeys,
	})
	store := &fakeAccountStore{}
	store.countTenantsFn = func(context.Context) (int, error) { return 2, nil }
	store.sessionFn = func(ctx context.Context, token string) (accounts.AuthContext, error) {
		return owner, nil
	}
	s.accounts = store
	h := s.Handler()

	// PostgreSQL tenant-scoped endpoints stay available.
	rec := jsonRequest(t, h, http.MethodGet, "/api/v1/account/me", "", "owner-token", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("account me status=%d body=%s", rec.Code, rec.Body.String())
	}
	// File-backed research endpoints fail closed for both session and API key.
	for _, tc := range []struct{ path, token, header, value string }{
		{"/api/v1/watchlists", "owner-token", "", ""},
		{"/api/v1/bars", "", "X-API-Key", testReadSecret},
		{"/api/v1/backtests", "", "X-API-Key", testReadSecret},
	} {
		rec = jsonRequest(t, h, http.MethodGet, tc.path, "", tc.token, tc.header, tc.value)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "file_stores_single_tenant_only") {
			t.Fatalf("%s status=%d body=%s", tc.path, rec.Code, rec.Body.String())
		}
	}
	// With a single workspace the same multi-tenant deployment may still use
	// the unscoped stores (documented interim restriction).
	store.countTenantsFn = func(context.Context) (int, error) { return 1, nil }
	rec = jsonRequest(t, h, http.MethodGet, "/api/v1/watchlists", "", "owner-token", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("single-workspace research status=%d body=%s", rec.Code, rec.Body.String())
	}
}

type failingAuditWriter struct{}

func (failingAuditWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestAuditPersistFailureIsReportedAndReadinessFails(t *testing.T) {
	owner := testAccountContext("owner")
	s, _, _ := authTestServer(t, config.Config{
		Env: "test", Version: "test", DataDir: t.TempDir(),
		AuditFile: t.TempDir() + "/audit.jsonl",
	})
	store := &fakeAccountStore{}
	store.sessionFn = func(context.Context, string) (accounts.AuthContext, error) { return owner, nil }
	store.registerFn = func(ctx context.Context, in accounts.RegisterInput) (accounts.SessionBundle, error) {
		return accounts.SessionBundle{
			Account: owner, Token: "new-session-token-0123456789",
			ExpiresAt: time.Now().Add(time.Hour),
		}, nil
	}
	store.countTenantsFn = func(context.Context) (int, error) { return 0, nil }
	s.accounts = store
	s.audit = audit.New(failingAuditWriter{})
	h := s.Handler()

	rec := jsonRequest(t, h, http.MethodPost, "/api/v1/account/register",
		`{"email":"owner@example.com","name":"Owner","password":"password123"}`, "", "", "")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "audit_persist_failed") {
		t.Fatalf("register with audit failure status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatalf("session cookie must not be issued when required audit failed: %v", rec.Result().Cookies())
	}
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/watchlists",
		`{"name":"Main","symbols":["RELIANCE"]}`, "owner-token", "", "")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "audit_persist_failed") {
		t.Fatalf("watchlist create with audit failure status=%d body=%s", rec.Code, rec.Body.String())
	}
	if check := s.checkAuditFile(); check.OK || !strings.Contains(check.Detail, "audit append failed") {
		t.Fatalf("readiness audit check = %+v", check)
	}
	if s.audit.Healthy() || s.audit.FailureCount() < 2 {
		t.Fatalf("audit failure state healthy=%v failures=%d", s.audit.Healthy(), s.audit.FailureCount())
	}
}

func TestSingleWriterLockRejectsConcurrentProcessAndReleasesOnClose(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{Env: "test", Version: "test", DataDir: dir}
	s1, _, _ := authTestServer(t, cfg)
	if _, err := New(cfg, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "single-writer lock unavailable") {
		t.Fatalf("second server err = %v, want single-writer lock failure", err)
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	s2, _, _ := authTestServer(t, cfg)
	if err := s2.Close(); err != nil {
		t.Fatalf("close second: %v", err)
	}
}

// TestSingleWriterHelperProcess holds the DATA_DIR lock in a child process until
// its stdin is closed, modelling a second independent API process.
func TestSingleWriterHelperProcess(t *testing.T) {
	dir := os.Getenv("MP_SINGLE_WRITER_HELPER_DIR")
	if dir == "" {
		return
	}
	cfg := config.Config{Env: "test", Version: "test", DataDir: dir}
	s, err := New(cfg, nil, nil, nil)
	if err != nil {
		os.Exit(2)
	}
	_, _ = os.Stdout.WriteString("ready\n")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	if err := s.Close(); err != nil {
		os.Exit(3)
	}
	os.Exit(0)
}

func TestSingleWriterLockAcrossIndependentProcesses(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSingleWriterHelperProcess$")
	cmd.Env = append(os.Environ(), "MP_SINGLE_WRITER_HELPER_DIR="+dir)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "ready" {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("helper did not start: line=%q err=%v", line, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".write.lock")); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("persistent lock marker missing: %v", err)
	}
	cfg := config.Config{Env: "test", Version: "test", DataDir: dir}
	if _, err := New(cfg, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "single-writer lock unavailable") {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("second process lock attempt err = %v, want single-writer lock failure", err)
	}
	// Killing/closing the owning process releases the kernel lock and a fresh
	// API process can acquire it.
	if _, err := stdin.Write([]byte("release\n")); err != nil {
		t.Fatal(err)
	}
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("helper exit: %v", err)
	}
	s, err := New(cfg, nil, nil, nil)
	if err != nil {
		t.Fatalf("acquire after owner exit: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
}
