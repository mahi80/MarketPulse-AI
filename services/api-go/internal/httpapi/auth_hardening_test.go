package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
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

func TestLoginAuditFailureRevokesSessionAndSetsNoCookie(t *testing.T) {
	s, _, _ := authTestServer(t, config.Config{Env: "test", Version: "test", DataDir: t.TempDir()})
	owner := testAccountContext("owner")
	var revoked []string
	store := &fakeAccountStore{}
	store.loginFn = func(ctx context.Context, email, password string) (accounts.SessionBundle, error) {
		if email == "owner@example.com" && password == "correct-password" {
			return accounts.SessionBundle{
				Account: owner, Token: "tok-login-audit-fail-0123456789", ExpiresAt: time.Now().Add(time.Hour),
			}, nil
		}
		return accounts.SessionBundle{}, accounts.ErrInvalidCredentials
	}
	store.countTenantsFn = func(context.Context) (int, error) { return 0, nil }
	store.logoutFn = func(ctx context.Context, token string) error {
		revoked = append(revoked, token)
		return nil
	}
	s.accounts = store
	s.audit = audit.New(failingWriter{})
	h := s.Handler()

	rec := jsonRequest(t, h, http.MethodPost, "/api/v1/account/login",
		`{"email":"owner@example.com","password":"correct-password"}`, "", "", "")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "audit_persist_failed") {
		t.Fatalf("login with audit failure status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatalf("session cookie must not be issued when login audit failed: %v", rec.Result().Cookies())
	}
	if len(revoked) != 1 || revoked[0] != "tok-login-audit-fail-0123456789" {
		t.Fatalf("revoked tokens after login audit failure = %v", revoked)
	}
}

func TestRegisterAuditFailureRevokesSessionAndSetsNoCookie(t *testing.T) {
	s, _, _ := authTestServer(t, config.Config{Env: "test", Version: "test", DataDir: t.TempDir()})
	owner := testAccountContext("owner")
	var revoked []string
	store := &fakeAccountStore{}
	store.registerFn = func(ctx context.Context, in accounts.RegisterInput) (accounts.SessionBundle, error) {
		return accounts.SessionBundle{
			Account: owner, Token: "tok-register-audit-fail-0123456789", ExpiresAt: time.Now().Add(time.Hour),
		}, nil
	}
	store.countTenantsFn = func(context.Context) (int, error) { return 0, nil }
	store.logoutFn = func(ctx context.Context, token string) error {
		revoked = append(revoked, token)
		return nil
	}
	s.accounts = store
	s.audit = audit.New(failingWriter{})
	h := s.Handler()

	rec := jsonRequest(t, h, http.MethodPost, "/api/v1/account/register",
		`{"email":"owner@example.com","name":"Owner","password":"password123"}`, "", "", "")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "audit_persist_failed") {
		t.Fatalf("register with audit failure status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatalf("session cookie must not be issued when register audit failed: %v", rec.Result().Cookies())
	}
	if len(revoked) != 1 || revoked[0] != "tok-register-audit-fail-0123456789" {
		t.Fatalf("revoked tokens after register audit failure = %v", revoked)
	}
}

func TestLoginCorrectPasswordSucceedsWhileAccountThrottled(t *testing.T) {
	s, auditBuf, _ := authTestServer(t, config.Config{Env: "test", Version: "test", DataDir: t.TempDir()})
	owner := testAccountContext("owner")
	store := &fakeAccountStore{}
	store.loginFn = func(ctx context.Context, email, password string) (accounts.SessionBundle, error) {
		if email == "victim@example.com" && password == "correct-password" {
			return accounts.SessionBundle{
				Account: owner, Token: "tok-victim-correct-0123456789", ExpiresAt: time.Now().Add(time.Hour),
			}, nil
		}
		return accounts.SessionBundle{}, accounts.ErrInvalidCredentials
	}
	s.accounts = store
	s.loginLimiter = newRateLimiter(1, time.Minute, time.Minute, time.Minute)
	h := s.Handler()

	// An attacker's failed guess blocks the account-wide bucket and the
	// attacker's source, but must not deny the owner's correct password.
	req := newRequestWithSource(t, http.MethodPost, "/api/v1/account/login",
		`{"email":"victim@example.com","password":"wrong-password"}`, "198.51.100.10:4000")
	rec := serveRequest(h, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("attacker attempt status=%d body=%s", rec.Code, rec.Body.String())
	}
	req = newRequestWithSource(t, http.MethodPost, "/api/v1/account/login",
		`{"email":"victim@example.com","password":"correct-password"}`, "198.51.100.11:4001")
	rec = serveRequest(h, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("correct password from another source status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(rec.Result().Cookies()) == 0 {
		t.Fatal("correct login did not issue a session cookie")
	}
	// A successful login clears the account bucket for later failed guesses.
	req = newRequestWithSource(t, http.MethodPost, "/api/v1/account/login",
		`{"email":"victim@example.com","password":"wrong-password"}`, "198.51.100.12:4002")
	rec = serveRequest(h, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("post-success wrong password status=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(auditBuf.String(), "correct-password") || strings.Contains(auditBuf.String(), "victim@example.com") {
		t.Fatalf("audit leaked login credentials: %s", auditBuf.String())
	}
}

func TestTrustedProxiesConfigAndClientSource(t *testing.T) {
	for _, raw := range []string{"not-an-ip", "10.0.0.0/33", "127.0.0.1, bad"} {
		cfg := config.Config{Env: "test", Version: "test", DataDir: t.TempDir(), TrustedProxies: raw}
		s, err := New(cfg, nil, nil, nil)
		if err == nil {
			_ = s.Close()
			t.Fatalf("TRUSTED_PROXIES=%q accepted, want config error", raw)
		}
		if !strings.Contains(err.Error(), "invalid TRUSTED_PROXIES") {
			t.Fatalf("TRUSTED_PROXIES=%q err=%v", raw, err)
		}
	}

	trusted := &Server{}
	nets, err := parseTrustedProxies("10.0.0.0/8, 192.0.2.1, 2001:db8:1::/48")
	if err != nil {
		t.Fatalf("parseTrustedProxies: %v", err)
	}
	trusted.trustedProxies = nets
	cases := []struct {
		name       string
		srv        *Server
		remoteAddr string
		xff        []string
		want       string
	}{
		{"untrusted ignores xff", &Server{}, "203.0.113.5:1234", []string{"198.51.100.1"}, "203.0.113.5"},
		{"trusted uses rightmost untrusted", trusted, "10.0.0.1:1234", []string{"198.51.100.7, 10.0.0.2"}, "198.51.100.7"},
		{"spoofed prefix ignored", trusted, "10.0.0.1:1234", []string{"203.0.113.9, 198.51.100.8"}, "198.51.100.8"},
		{"malformed xff fails closed", trusted, "10.0.0.1:1234", []string{"198.51.100.7, garbage"}, "invalid-xff"},
		{"trusted peer no xff", trusted, "10.0.0.1:1234", nil, "10.0.0.1"},
		{"all hops trusted", trusted, "10.0.0.1:1234", []string{"192.0.2.1"}, "10.0.0.1"},
		{"multiple xff headers", trusted, "10.0.0.1:1234", []string{"203.0.113.9", "198.51.100.8, 10.0.0.2"}, "198.51.100.8"},
		{"ipv6 grouped by 64", trusted, "10.0.0.1:1234", []string{"2001:db8:abcd:2:aaaa:bbbb:cccc:dddd"}, "2001:db8:abcd:2::/64"},
		{"ipv4 mapped normalized", &Server{}, "[::ffff:203.0.113.5]:1234", nil, "203.0.113.5"},
		{"ipv6 peer grouped by 64", &Server{}, "[2001:db8:1:2::1]:1234", nil, "2001:db8:1:2::/64"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tc.remoteAddr
			for _, v := range tc.xff {
				req.Header.Add("X-Forwarded-For", v)
			}
			if got := tc.srv.clientSource(req); got != tc.want {
				t.Fatalf("clientSource = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLoginRateLimitBehindTrustedProxyIsPerClient(t *testing.T) {
	cfg := config.Config{
		Env: "test", Version: "test", DataDir: t.TempDir(), TrustedProxies: "10.0.0.0/8",
	}
	s, _, _ := authTestServer(t, cfg)
	store := &fakeAccountStore{loginFn: func(context.Context, string, string) (accounts.SessionBundle, error) {
		return accounts.SessionBundle{}, accounts.ErrInvalidCredentials
	}}
	s.accounts = store
	s.loginLimiter = newRateLimiter(1, time.Minute, time.Minute, time.Minute)
	h := s.Handler()

	login := func(xff, email string) *httptest.ResponseRecorder {
		req := newRequestWithSource(t, http.MethodPost, "/api/v1/account/login",
			`{"email":"`+email+`","password":"wrong-password"}`, "10.0.0.5:8080")
		req.Header.Set("X-Forwarded-For", xff)
		return serveRequest(h, req)
	}
	if rec := login("198.51.100.10", "a@example.com"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("client A first attempt status=%d body=%s", rec.Code, rec.Body.String())
	}
	// The same client rotating a leftmost spoofed prefix is still blocked.
	if rec := login("203.0.113.99, 198.51.100.10", "a@example.com"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("client A spoofed attempt status=%d body=%s", rec.Code, rec.Body.String())
	}
	// A different client behind the same proxy has its own bucket.
	if rec := login("198.51.100.11", "b@example.com"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("client B first attempt status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestLoginRateLimitIgnoresForwardedHeadersWithoutTrustedProxy(t *testing.T) {
	s, _, _ := authTestServer(t, config.Config{Env: "test", Version: "test", DataDir: t.TempDir()})
	store := &fakeAccountStore{loginFn: func(context.Context, string, string) (accounts.SessionBundle, error) {
		return accounts.SessionBundle{}, accounts.ErrInvalidCredentials
	}}
	s.accounts = store
	s.loginLimiter = newRateLimiter(1, time.Minute, time.Minute, time.Minute)
	h := s.Handler()

	login := func(xff, email string) *httptest.ResponseRecorder {
		req := newRequestWithSource(t, http.MethodPost, "/api/v1/account/login",
			`{"email":"`+email+`","password":"wrong-password"}`, "10.0.0.5:8080")
		req.Header.Set("X-Forwarded-For", xff)
		return serveRequest(h, req)
	}
	if rec := login("198.51.100.10", "a@example.com"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("first attempt status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := login("198.51.100.11", "b@example.com"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("spoofed XFF without trusted proxy status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestLoginRateLimitGroupsIPv6ByPrefix(t *testing.T) {
	s, _, _ := authTestServer(t, config.Config{Env: "test", Version: "test", DataDir: t.TempDir()})
	store := &fakeAccountStore{loginFn: func(context.Context, string, string) (accounts.SessionBundle, error) {
		return accounts.SessionBundle{}, accounts.ErrInvalidCredentials
	}}
	s.accounts = store
	s.loginLimiter = newRateLimiter(1, time.Minute, time.Minute, time.Minute)
	h := s.Handler()

	login := func(remoteAddr, email string) *httptest.ResponseRecorder {
		req := newRequestWithSource(t, http.MethodPost, "/api/v1/account/login",
			`{"email":"`+email+`","password":"wrong-password"}`, remoteAddr)
		return serveRequest(h, req)
	}
	if rec := login("[2001:db8:abcd:1::10]:4321", "a@example.com"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("first v6 attempt status=%d body=%s", rec.Code, rec.Body.String())
	}
	// Rotating within the same /64 is still the same source bucket.
	if rec := login("[2001:db8:abcd:1:ffff::20]:5555", "b@example.com"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("rotated same /64 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// A different /64 is a different client.
	if rec := login("[2001:db8:abcd:2::10]:1234", "c@example.com"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("different /64 status=%d body=%s", rec.Code, rec.Body.String())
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
