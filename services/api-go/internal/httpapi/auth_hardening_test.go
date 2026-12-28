package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
)

func TestLoginRateLimitProgressivePerAccountAndAudit(t *testing.T) {
	s, auditBuf, _ := authTestServer(t, config.Config{Env: "test", Version: "test", DataDir: t.TempDir()})
	store := &fakeAccountStore{}
	store.loginFn = func(ctx context.Context, email, password string) (accounts.SessionBundle, error) {
		return accounts.SessionBundle{}, accounts.ErrInvalidCredentials
	}
	s.accounts = store
	s.loginLimiter = newRateLimiter(2, time.Minute, 100*time.Millisecond, time.Second)
	h := s.Handler()
	body := `{"email":"victim@example.com","password":"wrong-password"}`
	for i := 0; i < 2; i++ {
		rec := jsonRequest(t, h, http.MethodPost, "/api/v1/account/login", body, "", "", "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status=%d body=%s", i, rec.Code, rec.Body.String())
		}
	}
	rec := jsonRequest(t, h, http.MethodPost, "/api/v1/account/login", body, "", "", "")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("third attempt status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatalf("missing Retry-After header")
	}
	// Per-account lock blocks the same account from a different source.
	reqBody := `{"email":"victim@example.com","password":"wrong-password"}`
	req2 := newRequestWithSource(t, http.MethodPost, "/api/v1/account/login", reqBody, "198.51.100.7:9999")
	rec2 := serveRequest(h, req2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("same account from other source status=%d body=%s", rec2.Code, rec2.Body.String())
	}
	// Unknown account receives the same generic error path and is also counted.
	store.loginFn = func(ctx context.Context, email, password string) (accounts.SessionBundle, error) {
		return accounts.SessionBundle{}, accounts.ErrInvalidCredentials
	}
	s.loginLimiter = newRateLimiter(1, time.Minute, 50*time.Millisecond, time.Second)
	rec3 := jsonRequest(t, h, http.MethodPost, "/api/v1/account/login",
		`{"email":"nobody@example.com","password":"wrong-password"}`, "", "", "")
	if rec3.Code != http.StatusUnauthorized || rec3.Body.String() != `{"error":"invalid email or password"}`+"\n" {
		t.Fatalf("unknown account response=%d %s", rec3.Code, rec3.Body.String())
	}
	rec4 := jsonRequest(t, h, http.MethodPost, "/api/v1/account/login",
		`{"email":"nobody@example.com","password":"wrong-password"}`, "", "", "")
	if rec4.Code != http.StatusTooManyRequests {
		t.Fatalf("unknown account second attempt status=%d", rec4.Code)
	}
	aud := auditBuf.String()
	for _, want := range []string{"account_login_failed", "account_login_rate_limited"} {
		if !strings.Contains(aud, want) {
			t.Fatalf("audit missing %q: %s", want, aud)
		}
	}
	for _, leak := range []string{"victim@example.com", "wrong-password"} {
		if strings.Contains(aud, leak) {
			t.Fatalf("audit leaked %q: %s", leak, aud)
		}
	}
}

func TestInvalidAPIKeyAndSessionAreAuditedWithoutSecrets(t *testing.T) {
	s, auditBuf, _ := authTestServer(t, authConfig(t, testAPIKeys))
	h := s.Handler()
	badSecret := "super-secret-invalid-key-0123456789"
	rec := authedRequest(t, h, http.MethodGet, "/api/v1/bars", "X-API-Key", badSecret, "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("invalid api key status=%d", rec.Code)
	}
	req2 := newRequestWithSource(t, http.MethodGet, "/api/v1/bars", "", "192.0.2.9:1234")
	req2.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "bogus-session-token"})
	rec2 := serveRequest(h, req2)
	if rec2.Code != http.StatusUnauthorized {
		t.Fatalf("invalid session status=%d body=%s", rec2.Code, rec2.Body.String())
	}
	aud := auditBuf.String()
	if !strings.Contains(aud, "api_key_auth_failed") || !strings.Contains(aud, "session_invalid") {
		t.Fatalf("audit missing auth failures: %s", aud)
	}
	if strings.Contains(aud, badSecret) || strings.Contains(aud, "bogus-session-token") {
		t.Fatalf("audit leaked credential: %s", aud)
	}
}

func TestRegisterRateLimitedPerSource(t *testing.T) {
	s, _, _ := authTestServer(t, config.Config{Env: "test", Version: "test", DataDir: t.TempDir(), AllowMultiTenant: true})
	store := &fakeAccountStore{}
	store.registerFn = func(ctx context.Context, in accounts.RegisterInput) (accounts.SessionBundle, error) {
		return accounts.SessionBundle{}, accounts.ErrConflict
	}
	s.accounts = store
	s.registerLimit = newRateLimiter(1, time.Minute, 50*time.Millisecond, time.Second)
	h := s.Handler()
	rec := jsonRequest(t, h, http.MethodPost, "/api/v1/account/register",
		`{"email":"a@example.com","name":"A","password":"password123"}`, "", "", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("first register status=%d", rec.Code)
	}
	// Even a new account from the same source is blocked.
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/register",
		`{"email":"b@example.com","name":"B","password":"password123"}`, "", "", "")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second register status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func newRequestWithSource(t *testing.T, method, path, body, remoteAddr string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = remoteAddr
	return req
}

func serveRequest(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}
