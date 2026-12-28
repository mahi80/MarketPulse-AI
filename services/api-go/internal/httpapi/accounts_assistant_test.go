package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/assistant"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
)

// fakeAccountStore is a programmable AccountStore for HTTP handler tests.
type fakeAccountStore struct {
	registerFn     func(context.Context, accounts.RegisterInput) (accounts.SessionBundle, error)
	loginFn        func(context.Context, string, string) (accounts.SessionBundle, error)
	logoutFn       func(context.Context, string) error
	sessionFn      func(context.Context, string) (accounts.AuthContext, error)
	createTenantFn func(context.Context, string, string) (accounts.Tenant, error)
	switchTenantFn func(context.Context, string, string) error
	listMembersFn  func(context.Context, string) ([]accounts.Member, error)
	addMemberFn    func(context.Context, string, string, string, string) (accounts.Member, error)
	updateMemberFn func(context.Context, string, string, string, string) (accounts.Member, error)
	removeMemberFn func(context.Context, string, string, string) error
	pingFn         func(context.Context) error
	countTenantsFn func(context.Context) (int, error)
	soleTenantFn   func(context.Context) (string, error)
}

func (f *fakeAccountStore) Register(ctx context.Context, in accounts.RegisterInput) (accounts.SessionBundle, error) {
	if f.registerFn != nil {
		return f.registerFn(ctx, in)
	}
	return accounts.SessionBundle{}, accounts.ErrInvalid
}

func (f *fakeAccountStore) Login(ctx context.Context, email, password string) (accounts.SessionBundle, error) {
	if f.loginFn != nil {
		return f.loginFn(ctx, email, password)
	}
	return accounts.SessionBundle{}, accounts.ErrInvalidCredentials
}

func (f *fakeAccountStore) Logout(ctx context.Context, rawToken string) error {
	if f.logoutFn != nil {
		return f.logoutFn(ctx, rawToken)
	}
	return nil
}

func (f *fakeAccountStore) SessionByToken(ctx context.Context, rawToken string) (accounts.AuthContext, error) {
	if f.sessionFn != nil {
		return f.sessionFn(ctx, rawToken)
	}
	return accounts.AuthContext{}, accounts.ErrUnauthenticated
}

func (f *fakeAccountStore) CreateTenant(ctx context.Context, userID, name string) (accounts.Tenant, error) {
	if f.createTenantFn != nil {
		return f.createTenantFn(ctx, userID, name)
	}
	return accounts.Tenant{}, accounts.ErrInvalid
}

func (f *fakeAccountStore) SwitchTenant(ctx context.Context, rawToken, tenantID string) error {
	if f.switchTenantFn != nil {
		return f.switchTenantFn(ctx, rawToken, tenantID)
	}
	return nil
}

func (f *fakeAccountStore) ListMembers(ctx context.Context, tenantID string) ([]accounts.Member, error) {
	if f.listMembersFn != nil {
		return f.listMembersFn(ctx, tenantID)
	}
	return nil, nil
}

func (f *fakeAccountStore) AddMember(ctx context.Context, tenantID, actorRole, email, role string) (accounts.Member, error) {
	if f.addMemberFn != nil {
		return f.addMemberFn(ctx, tenantID, actorRole, email, role)
	}
	return accounts.Member{}, accounts.ErrInvalid
}

func (f *fakeAccountStore) UpdateMemberRole(ctx context.Context, tenantID, actorRole, targetUserID, newRole string) (accounts.Member, error) {
	if f.updateMemberFn != nil {
		return f.updateMemberFn(ctx, tenantID, actorRole, targetUserID, newRole)
	}
	return accounts.Member{}, accounts.ErrInvalid
}

func (f *fakeAccountStore) RemoveMember(ctx context.Context, tenantID, actorRole, targetUserID string) error {
	if f.removeMemberFn != nil {
		return f.removeMemberFn(ctx, tenantID, actorRole, targetUserID)
	}
	return nil
}

func (f *fakeAccountStore) CountTenants(ctx context.Context) (int, error) {
	if f.countTenantsFn != nil {
		return f.countTenantsFn(ctx)
	}
	return 1, nil
}

func (f *fakeAccountStore) SoleTenantID(ctx context.Context) (string, error) {
	if f.soleTenantFn != nil {
		return f.soleTenantFn(ctx)
	}
	return "ten-20261228T100000Z-bbbbbbbb", nil
}

func (f *fakeAccountStore) Ping(ctx context.Context) error {
	if f.pingFn != nil {
		return f.pingFn(ctx)
	}
	return nil
}

// fakeAssistantService is a programmable AssistantService for handler tests.
type fakeAssistantService struct {
	createFn     func(context.Context, string, string, string) (assistant.Conversation, error)
	listFn       func(context.Context, string, string) ([]assistant.Conversation, error)
	getFn        func(context.Context, string, string, string) (assistant.ConversationDetail, error)
	deleteFn     func(context.Context, string, string, string) error
	sendFn       func(context.Context, string, string, string, string) (assistant.SendResult, error)
	transcribeFn func(context.Context, string, string, []byte) (assistant.Transcript, error)
	feedbackFn   func(context.Context, string, string, string, string, string) (assistant.Feedback, error)
	listMemFn    func(context.Context, string, string) ([]assistant.Memory, error)
	createMemFn  func(context.Context, string, string, string) (assistant.Memory, error)
	updateMemFn  func(context.Context, string, string, string, string) (assistant.Memory, error)
	deleteMemFn  func(context.Context, string, string, string) error
}

func (f *fakeAssistantService) CreateConversation(ctx context.Context, tenantID, userID, title string) (assistant.Conversation, error) {
	if f.createFn != nil {
		return f.createFn(ctx, tenantID, userID, title)
	}
	return assistant.Conversation{}, assistant.ErrInvalid
}

func (f *fakeAssistantService) ListConversations(ctx context.Context, tenantID, userID string) ([]assistant.Conversation, error) {
	if f.listFn != nil {
		return f.listFn(ctx, tenantID, userID)
	}
	return nil, nil
}

func (f *fakeAssistantService) GetConversation(ctx context.Context, tenantID, userID, id string) (assistant.ConversationDetail, error) {
	if f.getFn != nil {
		return f.getFn(ctx, tenantID, userID, id)
	}
	return assistant.ConversationDetail{}, assistant.ErrNotFound
}

func (f *fakeAssistantService) DeleteConversation(ctx context.Context, tenantID, userID, id string) error {
	if f.deleteFn != nil {
		return f.deleteFn(ctx, tenantID, userID, id)
	}
	return nil
}

func (f *fakeAssistantService) SendMessage(ctx context.Context, tenantID, userID, conversationID, content string) (assistant.SendResult, error) {
	if f.sendFn != nil {
		return f.sendFn(ctx, tenantID, userID, conversationID, content)
	}
	return assistant.SendResult{}, assistant.ErrInvalid
}

func (f *fakeAssistantService) Transcribe(ctx context.Context, filename, contentType string, audio []byte) (assistant.Transcript, error) {
	if f.transcribeFn != nil {
		return f.transcribeFn(ctx, filename, contentType, audio)
	}
	return assistant.Transcript{}, assistant.ErrInvalid
}

func (f *fakeAssistantService) SubmitFeedback(ctx context.Context, tenantID, userID, messageID, rating, reason string) (assistant.Feedback, error) {
	if f.feedbackFn != nil {
		return f.feedbackFn(ctx, tenantID, userID, messageID, rating, reason)
	}
	return assistant.Feedback{}, assistant.ErrInvalid
}

func (f *fakeAssistantService) ListMemory(ctx context.Context, tenantID, userID string) ([]assistant.Memory, error) {
	if f.listMemFn != nil {
		return f.listMemFn(ctx, tenantID, userID)
	}
	return nil, nil
}

func (f *fakeAssistantService) CreateMemory(ctx context.Context, tenantID, userID, content string) (assistant.Memory, error) {
	if f.createMemFn != nil {
		return f.createMemFn(ctx, tenantID, userID, content)
	}
	return assistant.Memory{}, assistant.ErrInvalid
}

func (f *fakeAssistantService) UpdateMemory(ctx context.Context, tenantID, userID, id, content string) (assistant.Memory, error) {
	if f.updateMemFn != nil {
		return f.updateMemFn(ctx, tenantID, userID, id, content)
	}
	return assistant.Memory{}, assistant.ErrInvalid
}

func (f *fakeAssistantService) DeleteMemory(ctx context.Context, tenantID, userID, id string) error {
	if f.deleteMemFn != nil {
		return f.deleteMemFn(ctx, tenantID, userID, id)
	}
	return nil
}

// fakeSTT satisfies assistant.Transcriber so the transcribe handler's
// STT_URL configured gate is open. The actual transcription call goes through
// AssistantService.
type fakeSTT struct {
	healthErr error
}

func (f fakeSTT) Transcribe(ctx context.Context, filename, contentType string, audio []byte) (assistant.Transcript, error) {
	return assistant.Transcript{}, errors.New("unused")
}

func (f fakeSTT) Health(ctx context.Context) error { return f.healthErr }

func testAccountContext(role string) accounts.AuthContext {
	created := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	user := accounts.User{ID: "usr-20261228T100000Z-aaaaaaaa", Email: "owner@example.com", Name: "Owner", CreatedAt: created}
	tenant := accounts.Tenant{ID: "ten-20261228T100000Z-bbbbbbbb", Name: "Alpha", CreatedAt: created}
	return accounts.AuthContext{
		User:   user,
		Tenant: tenant,
		Role:   role,
		Memberships: []accounts.Membership{{
			TenantID: tenant.ID, TenantName: tenant.Name, Role: role, JoinedAt: created,
		}},
	}
}

func accountServer(t *testing.T, cfg config.Config) (*Server, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	if cfg.DataDir == "" {
		cfg.DataDir = t.TempDir()
	}
	if cfg.Env == "" {
		cfg.Env = "test"
	}
	if cfg.Version == "" {
		cfg.Version = "9.9.9-test"
	}
	// The account/assistant handler suite exercises explicit multi-tenant
	// account APIs; production defaults to fail-closed single-tenant mode.
	// fakeAccountStore reports a single existing workspace so file-backed
	// research endpoints remain reachable in this fixture.
	cfg.AllowMultiTenant = true
	var auditBuf, logBuf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logBuf, nil))
	aud := audit.New(&auditBuf)
	s, err := New(cfg, log, aud, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, &auditBuf, &logBuf
}

func jsonRequest(t *testing.T, h http.Handler, method, path, body, cookieToken, header, headerValue string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookieToken != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookieToken})
	}
	if header != "" {
		req.Header.Set(header, headerValue)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func findCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func decodeBodyMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	return body
}

func TestAccountAndAssistantEndpointsUnavailableWithoutDatabase(t *testing.T) {
	s := testServer(t)
	h := s.Handler()

	cases := []struct {
		name, method, path, body string
	}{
		{"register", http.MethodPost, "/api/v1/account/register", `{"email":"a@example.com","name":"A","password":"password123"}`},
		{"login", http.MethodPost, "/api/v1/account/login", `{"email":"a@example.com","password":"password123"}`},
		{"me", http.MethodGet, "/api/v1/account/me", ""},
		{"logout", http.MethodPost, "/api/v1/account/logout", ""},
		{"tenants", http.MethodPost, "/api/v1/account/tenants", `{"name":"Second"}`},
		{"members", http.MethodGet, "/api/v1/account/members", ""},
		{"assistant conversations", http.MethodGet, "/api/v1/assistant/conversations", ""},
		{"assistant create", http.MethodPost, "/api/v1/assistant/conversations", `{"title":"x"}`},
		{"assistant messages", http.MethodPost, "/api/v1/assistant/messages", `{"content":"hi"}`},
		{"assistant feedback", http.MethodPost, "/api/v1/assistant/messages/msg-20261228T100000Z-22222222/feedback", `{"rating":"up"}`},
		{"assistant memory list", http.MethodGet, "/api/v1/assistant/memory", ""},
		{"assistant memory add", http.MethodPost, "/api/v1/assistant/memory", `{"content":"note"}`},
		{"assistant memory update", http.MethodPut, "/api/v1/assistant/memory/mem-20261228T100000Z-22222222", `{"content":"note"}`},
		{"assistant memory delete", http.MethodDelete, "/api/v1/assistant/memory/mem-20261228T100000Z-22222222", ""},
		{"assistant transcribe", http.MethodPost, "/api/v1/assistant/transcribe", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := jsonRequest(t, h, tc.method, tc.path, tc.body, "", "", "")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want 503 body=%s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "DATABASE_URL not configured") {
				t.Fatalf("body = %s", rec.Body.String())
			}
		})
	}

	rec := jsonRequest(t, h, http.MethodGet, "/api/v1/meta", "", "", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("meta status = %d", rec.Code)
	}
	meta := decodeBodyMap(t, rec)
	for _, key := range []string{"accounts_enabled", "assistant_enabled", "llm_configured", "stt_enabled"} {
		if meta[key] != false {
			t.Fatalf("meta[%s] = %v, want false", key, meta[key])
		}
	}
}

func TestAccountRegisterLoginMeLogoutFlow(t *testing.T) {
	s, auditBuf, _ := accountServer(t, config.Config{})
	ac := testAccountContext("owner")
	expires := time.Now().UTC().Add(time.Hour)
	store := &fakeAccountStore{}
	var registered accounts.RegisterInput
	store.registerFn = func(ctx context.Context, in accounts.RegisterInput) (accounts.SessionBundle, error) {
		registered = in
		return accounts.SessionBundle{Account: ac, Token: "tok-register-123", ExpiresAt: expires}, nil
	}
	store.sessionFn = func(ctx context.Context, token string) (accounts.AuthContext, error) {
		switch token {
		case "tok-register-123", "tok-login-456":
			return ac, nil
		default:
			return accounts.AuthContext{}, accounts.ErrUnauthenticated
		}
	}
	var loginEmail, loginPassword string
	store.loginFn = func(ctx context.Context, email, password string) (accounts.SessionBundle, error) {
		loginEmail, loginPassword = email, password
		if email == "bad@example.com" {
			return accounts.SessionBundle{}, fmt.Errorf("%w: email or password is incorrect", accounts.ErrInvalidCredentials)
		}
		return accounts.SessionBundle{Account: ac, Token: "tok-login-456", ExpiresAt: expires}, nil
	}
	var logoutToken string
	store.logoutFn = func(ctx context.Context, token string) error {
		logoutToken = token
		return nil
	}
	s.accounts = store
	h := s.Handler()

	rec := jsonRequest(t, h, http.MethodPost, "/api/v1/account/register",
		`{"email":" Owner@Example.com ","name":"Owner","password":"password123","tenant_name":"Alpha"}`, "", "", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("register status = %d body=%s", rec.Code, rec.Body.String())
	}
	if registered.Email != " Owner@Example.com " || registered.Password != "password123" || registered.TenantName != "Alpha" {
		t.Fatalf("register input not passed through: %+v", registered)
	}
	body := decodeBodyMap(t, rec)
	if body["role"] != "owner" || body["user"].(map[string]any)["email"] != "owner@example.com" {
		t.Fatalf("register body = %v", body)
	}
	if strings.Contains(rec.Body.String(), "password123") || strings.Contains(rec.Body.String(), "tok-register-123") {
		t.Fatalf("register response leaked credential: %s", rec.Body.String())
	}
	cookie := findCookie(rec, sessionCookieName)
	if cookie == nil || cookie.Value != "tok-register-123" {
		t.Fatalf("register cookie = %+v", cookie)
	}
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.Secure {
		t.Fatalf("register cookie flags = %+v", cookie)
	}
	if !strings.Contains(rec.Header().Get("Set-Cookie"), "HttpOnly") || !strings.Contains(rec.Header().Get("Set-Cookie"), "SameSite=Lax") {
		t.Fatalf("register Set-Cookie raw = %q", rec.Header().Get("Set-Cookie"))
	}

	// /me requires a session; with the cookie it returns the account payload.
	rec = jsonRequest(t, h, http.MethodGet, "/api/v1/account/me", "", "", "", "")
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "login required") {
		t.Fatalf("me without session status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = jsonRequest(t, h, http.MethodGet, "/api/v1/account/me", "", "tok-register-123", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("me status = %d body=%s", rec.Code, rec.Body.String())
	}
	body = decodeBodyMap(t, rec)
	if body["role"] != "owner" || len(body["memberships"].([]any)) != 1 {
		t.Fatalf("me body = %v", body)
	}

	// Bad credentials are rejected without setting a cookie.
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/login",
		`{"email":"bad@example.com","password":"wrong"}`, "", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad login status = %d body=%s", rec.Code, rec.Body.String())
	}
	if findCookie(rec, sessionCookieName) != nil {
		t.Fatalf("bad login set a cookie: %s", rec.Header().Get("Set-Cookie"))
	}
	if loginEmail != "bad@example.com" || loginPassword != "wrong" {
		t.Fatalf("login credentials not passed through: %q %q", loginEmail, loginPassword)
	}

	// Successful login sets a fresh session cookie.
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/login",
		`{"email":"owner@example.com","password":"password123"}`, "", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d body=%s", rec.Code, rec.Body.String())
	}
	if c := findCookie(rec, sessionCookieName); c == nil || c.Value != "tok-login-456" {
		t.Fatalf("login cookie = %+v", c)
	}

	// Logout revokes the cookie token and expires the cookie.
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/logout", "", "tok-login-456", "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"logged_out":true`) {
		t.Fatalf("logout status = %d body=%s", rec.Code, rec.Body.String())
	}
	if logoutToken != "tok-login-456" {
		t.Fatalf("logout token = %q", logoutToken)
	}
	cleared := findCookie(rec, sessionCookieName)
	if cleared == nil || cleared.Value != "" || cleared.MaxAge >= 0 {
		t.Fatalf("cleared cookie = %+v", cleared)
	}
	if !strings.Contains(rec.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("clear Set-Cookie raw = %q", rec.Header().Get("Set-Cookie"))
	}

	// Malformed JSON does not reach the store.
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/register", `{"email":`, "", "", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed register status = %d", rec.Code)
	}

	audits := auditBuf.String()
	for _, action := range []string{"account_registered", "account_login", "account_logout"} {
		if !strings.Contains(audits, action) {
			t.Fatalf("audit log missing %s: %s", action, audits)
		}
	}
}

func TestAccountErrorMapping(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{"invalid", fmt.Errorf("%w: invalid input", accounts.ErrInvalid), http.StatusBadRequest},
		{"conflict", fmt.Errorf("%w: email already registered", accounts.ErrConflict), http.StatusConflict},
		{"bad credentials", fmt.Errorf("%w: wrong password", accounts.ErrInvalidCredentials), http.StatusUnauthorized},
		{"unauthenticated", accounts.ErrUnauthenticated, http.StatusUnauthorized},
		{"forbidden", fmt.Errorf("%w: not a member", accounts.ErrForbidden), http.StatusForbidden},
		{"user not found", accounts.ErrUserNotFound, http.StatusNotFound},
		{"not found", accounts.ErrNotFound, http.StatusNotFound},
		{"internal", errors.New("pq: password authentication failed for secret-db"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := accountServer(t, config.Config{})
			s.accounts = &fakeAccountStore{
				loginFn: func(ctx context.Context, email, password string) (accounts.SessionBundle, error) {
					return accounts.SessionBundle{}, tc.err
				},
			}
			rec := jsonRequest(t, s.Handler(), http.MethodPost, "/api/v1/account/login",
				`{"email":"a@example.com","password":"password123"}`, "", "", "")
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantStatus == http.StatusInternalServerError {
				if strings.Contains(rec.Body.String(), "secret-db") || strings.Contains(rec.Body.String(), "pq:") {
					t.Fatalf("500 response leaked internal error: %s", rec.Body.String())
				}
				if !strings.Contains(rec.Body.String(), "account operation failed") {
					t.Fatalf("500 body = %s", rec.Body.String())
				}
			}
		})
	}
}

func TestSessionCookiesWithAPIKeysEnabled(t *testing.T) {
	cfg := authConfig(t, testAPIKeys)
	cfg.AuditFile = cfg.DataDir + "/audit.jsonl"
	s, _, _ := accountServer(t, cfg)
	owner := testAccountContext("owner")
	viewer := testAccountContext("viewer")
	viewer.User.ID = "usr-20261228T100000Z-cccccccc"
	viewer.User.Email = "viewer@example.com"
	viewer.Memberships[0].Role = "viewer"
	store := &fakeAccountStore{}
	store.sessionFn = func(ctx context.Context, token string) (accounts.AuthContext, error) {
		switch token {
		case "owner-token":
			return owner, nil
		case "viewer-token":
			return viewer, nil
		default:
			return accounts.AuthContext{}, accounts.ErrUnauthenticated
		}
	}
	store.registerFn = func(ctx context.Context, in accounts.RegisterInput) (accounts.SessionBundle, error) {
		return accounts.SessionBundle{Account: owner, Token: "owner-token", ExpiresAt: time.Now().Add(time.Hour)}, nil
	}
	store.loginFn = func(ctx context.Context, email, password string) (accounts.SessionBundle, error) {
		return accounts.SessionBundle{Account: owner, Token: "owner-token", ExpiresAt: time.Now().Add(time.Hour)}, nil
	}
	store.createTenantFn = func(ctx context.Context, userID, name string) (accounts.Tenant, error) {
		return accounts.Tenant{ID: "ten-20261228T100000Z-dddddddd", Name: name, CreatedAt: time.Now().UTC()}, nil
	}
	store.switchTenantFn = func(ctx context.Context, rawToken, tenantID string) error { return nil }
	store.logoutFn = func(ctx context.Context, rawToken string) error { return nil }
	s.accounts = store
	s.assistant = &fakeAssistantService{}
	s.stt = fakeSTT{}
	h := s.Handler()

	// Register and login stay reachable without an API key or session.
	for _, tc := range []struct {
		path, body string
		want       int
	}{
		{"/api/v1/account/register", `{"email":"owner@example.com","name":"Owner","password":"password123"}`, http.StatusCreated},
		{"/api/v1/account/login", `{"email":"owner@example.com","password":"password123"}`, http.StatusOK},
	} {
		rec := jsonRequest(t, h, http.MethodPost, tc.path, tc.body, "", "", "")
		if rec.Code != tc.want {
			t.Fatalf("%s without key status = %d body=%s", tc.path, rec.Code, rec.Body.String())
		}
	}

	// An API key alone cannot access account or assistant endpoints.
	rec := jsonRequest(t, h, http.MethodGet, "/api/v1/account/me", "", "", "X-API-Key", testReadSecret)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "login required") {
		t.Fatalf("api-key me status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/assistant/messages", `{"content":"hi"}`, "", "X-API-Key", testWriteSecret)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "login required") {
		t.Fatalf("api-key assistant status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/watchlists", `{"name":"Main","symbols":["RELIANCE"]}`, "", "X-API-Key", testReadSecret)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "read-only") {
		t.Fatalf("read-only api-key watchlist status = %d body=%s", rec.Code, rec.Body.String())
	}

	// A valid session cookie authenticates protected endpoints and attributes
	// records to the signed-in user email.
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/watchlists", `{"name":"Main","symbols":["RELIANCE"]}`, "owner-token", "", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("session watchlist create status = %d body=%s", rec.Code, rec.Body.String())
	}
	var wlEnv struct {
		Watchlist struct {
			Actor string `json:"actor"`
		} `json:"watchlist"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &wlEnv); err != nil {
		t.Fatalf("decode watchlist: %v", err)
	}
	if wlEnv.Watchlist.Actor != owner.User.Email {
		t.Fatalf("watchlist actor = %q, want %q", wlEnv.Watchlist.Actor, owner.User.Email)
	}

	// /meta reports the account identity attached to the session.
	rec = jsonRequest(t, h, http.MethodGet, "/api/v1/meta", "", "owner-token", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("meta status = %d body=%s", rec.Code, rec.Body.String())
	}
	meta := decodeBodyMap(t, rec)
	if meta["account_actor"] != owner.User.Email || meta["tenant_id"] != owner.Tenant.ID || meta["tenant_role"] != "owner" {
		t.Fatalf("meta account fields = %v", meta)
	}
	if meta["accounts_enabled"] != true || meta["assistant_enabled"] != true || meta["stt_enabled"] != true || meta["llm_configured"] != false {
		t.Fatalf("meta feature flags = %v", meta)
	}

	// Viewer sessions are read-only except for session/workspace membership
	// self-service.
	rec = jsonRequest(t, h, http.MethodGet, "/api/v1/watchlists", "", "viewer-token", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer read status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/watchlists", `{"name":"Blocked","symbols":["RELIANCE"]}`, "viewer-token", "", "")
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "viewer role is read-only") {
		t.Fatalf("viewer write status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/assistant/conversations", `{"title":"Blocked"}`, "viewer-token", "", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer assistant create status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/logout", "", "viewer-token", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer logout status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/tenants", `{"name":"New workspace"}`, "viewer-token", "", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("viewer create tenant status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/switch-tenant", `{"tenant_id":"ten-other"}`, "viewer-token", "", "")
	if rec.Code != http.StatusOK && rec.Code != http.StatusUnauthorized {
		// switch-tenant reaches the handler (allowed by the viewer guard); the
		// fake session lookup happens after the switch and may not resolve if
		// the test fake only knows viewer-token. It must not be a 403.
		t.Fatalf("viewer switch-tenant status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Invalid cookies are rejected with 401 invalid session.
	rec = jsonRequest(t, h, http.MethodGet, "/api/v1/meta", "", "bogus-token", "", "")
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "invalid session") {
		t.Fatalf("invalid cookie status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestTenantAndMemberEndpoints(t *testing.T) {
	s, auditBuf, _ := accountServer(t, config.Config{})
	owner := testAccountContext("owner")
	created := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	current := owner
	store := &fakeAccountStore{}
	store.sessionFn = func(ctx context.Context, token string) (accounts.AuthContext, error) {
		if token == "owner-token" {
			return current, nil
		}
		return accounts.AuthContext{}, accounts.ErrUnauthenticated
	}
	tenant2 := accounts.Tenant{ID: "ten-20261228T100000Z-eeeeeeee", Name: "Beta", CreatedAt: created}
	var createdForUser, createdName string
	store.createTenantFn = func(ctx context.Context, userID, name string) (accounts.Tenant, error) {
		createdForUser, createdName = userID, name
		return tenant2, nil
	}
	var switchedToken, switchedTenant string
	store.switchTenantFn = func(ctx context.Context, rawToken, tenantID string) error {
		switchedToken, switchedTenant = rawToken, tenantID
		if tenantID == "ten-forbidden" {
			return fmt.Errorf("%w: not a member of tenant", accounts.ErrForbidden)
		}
		if tenantID == tenant2.ID {
			updated := owner
			updated.Tenant = tenant2
			updated.Role = "owner"
			updated.Memberships = append(append([]accounts.Membership{}, owner.Memberships...), accounts.Membership{
				TenantID: tenant2.ID, TenantName: tenant2.Name, Role: "owner", JoinedAt: created,
			})
			current = updated
		}
		return nil
	}
	members := []accounts.Member{
		{UserID: owner.User.ID, Email: owner.User.Email, Name: owner.User.Name, Role: "owner", JoinedAt: created},
		{UserID: "usr-20261228T100000Z-ffffffff", Email: "member@example.com", Name: "Member", Role: "member", JoinedAt: created},
	}
	var listTenant string
	store.listMembersFn = func(ctx context.Context, tenantID string) ([]accounts.Member, error) {
		listTenant = tenantID
		return members, nil
	}
	var addTenant, addActor, addEmail, addRole string
	store.addMemberFn = func(ctx context.Context, tenantID, actorRole, email, role string) (accounts.Member, error) {
		addTenant, addActor, addEmail, addRole = tenantID, actorRole, email, role
		return accounts.Member{UserID: "usr-20261228T100000Z-99999999", Email: email, Role: role, JoinedAt: created}, nil
	}
	var updateTenant, updateActor, updateTarget, updateRole string
	store.updateMemberFn = func(ctx context.Context, tenantID, actorRole, targetUserID, newRole string) (accounts.Member, error) {
		updateTenant, updateActor, updateTarget, updateRole = tenantID, actorRole, targetUserID, newRole
		return accounts.Member{UserID: targetUserID, Email: "member@example.com", Role: newRole, JoinedAt: created}, nil
	}
	var removeTenant, removeActor, removeTarget string
	store.removeMemberFn = func(ctx context.Context, tenantID, actorRole, targetUserID string) error {
		removeTenant, removeActor, removeTarget = tenantID, actorRole, targetUserID
		return nil
	}
	s.accounts = store
	h := s.Handler()

	// Create a workspace: create -> switch -> reload session.
	rec := jsonRequest(t, h, http.MethodPost, "/api/v1/account/tenants", `{"name":"Beta"}`, "owner-token", "", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create tenant status = %d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeBodyMap(t, rec)
	if body["tenant"].(map[string]any)["id"] != tenant2.ID || body["role"] != "owner" {
		t.Fatalf("create tenant body = %v", body)
	}
	if createdForUser != owner.User.ID || createdName != "Beta" || switchedToken != "owner-token" || switchedTenant != tenant2.ID {
		t.Fatalf("create tenant calls user=%q name=%q token=%q tenant=%q", createdForUser, createdName, switchedToken, switchedTenant)
	}

	// Switching to a member workspace updates the session payload.
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/switch-tenant", `{"tenant_id":"`+tenant2.ID+`"}`, "owner-token", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("switch tenant status = %d body=%s", rec.Code, rec.Body.String())
	}
	if body := decodeBodyMap(t, rec); body["tenant"].(map[string]any)["id"] != tenant2.ID {
		t.Fatalf("switch tenant body = %v", body)
	}
	if switchedToken != "owner-token" || switchedTenant != tenant2.ID {
		t.Fatalf("switch tenant calls token=%q tenant=%q", switchedToken, switchedTenant)
	}

	// Switching to a tenant the user is not a member of is forbidden.
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/switch-tenant", `{"tenant_id":" ten-forbidden "}`, "owner-token", "", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("forbidden switch status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Members list returns tenant-scoped members.
	rec = jsonRequest(t, h, http.MethodGet, "/api/v1/account/members", "", "owner-token", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("members list status = %d body=%s", rec.Code, rec.Body.String())
	}
	body = decodeBodyMap(t, rec)
	if body["count"].(float64) != 2 || body["tenant_id"] != tenant2.ID {
		t.Fatalf("members body = %v", body)
	}
	if listTenant != tenant2.ID {
		t.Fatalf("list members tenant = %q, want %q", listTenant, tenant2.ID)
	}

	// Add, update and remove a member with server-side actor role and tenant.
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/account/members",
		`{"email":"member@example.com","role":"member"}`, "owner-token", "", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("add member status = %d body=%s", rec.Code, rec.Body.String())
	}
	if addTenant != tenant2.ID || addActor != "owner" || addEmail != "member@example.com" || addRole != "member" {
		t.Fatalf("add member calls tenant=%q actor=%q email=%q role=%q", addTenant, addActor, addEmail, addRole)
	}
	rec = jsonRequest(t, h, http.MethodPut, "/api/v1/account/members/usr-20261228T100000Z-ffffffff",
		`{"role":"admin"}`, "owner-token", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("update member status = %d body=%s", rec.Code, rec.Body.String())
	}
	if updateTenant != tenant2.ID || updateActor != "owner" || updateTarget != "usr-20261228T100000Z-ffffffff" || updateRole != "admin" {
		t.Fatalf("update member calls tenant=%q actor=%q target=%q role=%q", updateTenant, updateActor, updateTarget, updateRole)
	}
	rec = jsonRequest(t, h, http.MethodDelete, "/api/v1/account/members/usr-20261228T100000Z-ffffffff",
		"", "owner-token", "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"removed":"usr-20261228T100000Z-ffffffff"`) {
		t.Fatalf("remove member status = %d body=%s", rec.Code, rec.Body.String())
	}
	if removeTenant != tenant2.ID || removeActor != "owner" || removeTarget != "usr-20261228T100000Z-ffffffff" {
		t.Fatalf("remove member calls tenant=%q actor=%q target=%q", removeTenant, removeActor, removeTarget)
	}

	audits := auditBuf.String()
	for _, action := range []string{"tenant_created", "tenant_switched", "member_added", "member_updated", "member_removed"} {
		if !strings.Contains(audits, action) {
			t.Fatalf("audit missing %s: %s", action, audits)
		}
	}
}

func TestAssistantEndpointsWithFakeService(t *testing.T) {
	s, auditBuf, _ := accountServer(t, config.Config{})
	owner := testAccountContext("owner")
	viewer := testAccountContext("viewer")
	viewer.User.ID = "usr-20261228T100000Z-cccccccc"
	viewer.User.Email = "viewer@example.com"
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	conv := assistant.Conversation{ID: "conv-20261228T100000Z-11111111", Title: "Research", CreatedAt: now, UpdatedAt: now, MessageCount: 2}
	result := assistant.SendResult{
		Conversation:     conv,
		UserMessage:      assistant.Message{ID: "msg-20261228T100000Z-22222222", ConversationID: conv.ID, Role: "user", Content: "Explain VIX", CreatedAt: now},
		AssistantMessage: assistant.Message{ID: "msg-20261228T100000Z-33333333", ConversationID: conv.ID, Role: "assistant", Content: "What changed...", Model: "qwen2.5:7b", CreatedAt: now},
		Source:           "model",
	}
	store := &fakeAccountStore{
		sessionFn: func(ctx context.Context, token string) (accounts.AuthContext, error) {
			switch token {
			case "owner-token":
				return owner, nil
			case "viewer-token":
				return viewer, nil
			default:
				return accounts.AuthContext{}, accounts.ErrUnauthenticated
			}
		},
	}
	s.accounts = store
	svc := &fakeAssistantService{}
	var createdTenant, createdUser, createdTitle string
	svc.createFn = func(ctx context.Context, tenantID, userID, title string) (assistant.Conversation, error) {
		createdTenant, createdUser, createdTitle = tenantID, userID, title
		return conv, nil
	}
	var listTenant, listUser string
	svc.listFn = func(ctx context.Context, tenantID, userID string) ([]assistant.Conversation, error) {
		listTenant, listUser = tenantID, userID
		return []assistant.Conversation{conv}, nil
	}
	svc.getFn = func(ctx context.Context, tenantID, userID, id string) (assistant.ConversationDetail, error) {
		if id != conv.ID {
			return assistant.ConversationDetail{}, assistant.ErrNotFound
		}
		return assistant.ConversationDetail{Conversation: conv, Messages: []assistant.Message{result.UserMessage, result.AssistantMessage}}, nil
	}
	var deletedTenant, deletedUser, deletedID string
	svc.deleteFn = func(ctx context.Context, tenantID, userID, id string) error {
		deletedTenant, deletedUser, deletedID = tenantID, userID, id
		return nil
	}
	var sentTenant, sentUser, sentConv, sentContent string
	svc.sendFn = func(ctx context.Context, tenantID, userID, conversationID, content string) (assistant.SendResult, error) {
		sentTenant, sentUser, sentConv, sentContent = tenantID, userID, conversationID, content
		return result, nil
	}
	s.assistant = svc
	s.stt = fakeSTT{}
	h := s.Handler()

	// Create conversation.
	rec := jsonRequest(t, h, http.MethodPost, "/api/v1/assistant/conversations", `{"title":"Research"}`, "owner-token", "", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create conversation status = %d body=%s", rec.Code, rec.Body.String())
	}
	if createdTenant != owner.Tenant.ID || createdUser != owner.User.ID || createdTitle != "Research" {
		t.Fatalf("create conversation calls tenant=%q user=%q title=%q", createdTenant, createdUser, createdTitle)
	}
	if decodeBodyMap(t, rec)["conversation"].(map[string]any)["id"] != conv.ID {
		t.Fatalf("create conversation body = %s", rec.Body.String())
	}

	// List conversation is scoped to the session tenant and user.
	rec = jsonRequest(t, h, http.MethodGet, "/api/v1/assistant/conversations", "", "owner-token", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeBodyMap(t, rec)
	if body["count"].(float64) != 1 || listTenant != owner.Tenant.ID || listUser != owner.User.ID {
		t.Fatalf("list body=%v tenant=%q user=%q", body, listTenant, listUser)
	}

	// Get conversation detail and unknown conversation 404.
	rec = jsonRequest(t, h, http.MethodGet, "/api/v1/assistant/conversations/"+conv.ID, "", "owner-token", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d body=%s", rec.Code, rec.Body.String())
	}
	var detail assistant.ConversationDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail.Conversation.ID != conv.ID || len(detail.Messages) != 2 {
		t.Fatalf("detail = %+v", detail)
	}
	rec = jsonRequest(t, h, http.MethodGet, "/api/v1/assistant/conversations/conv-unknown", "", "owner-token", "", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown conversation status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Send message via nested path uses path conversation id.
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/assistant/conversations/"+conv.ID+"/messages",
		`{"conversation_id":"ignored","content":"Explain VIX"}`, "owner-token", "", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("send nested status = %d body=%s", rec.Code, rec.Body.String())
	}
	if sentTenant != owner.Tenant.ID || sentUser != owner.User.ID || sentConv != conv.ID || sentContent != "Explain VIX" {
		t.Fatalf("send nested calls tenant=%q user=%q conv=%q content=%q", sentTenant, sentUser, sentConv, sentContent)
	}
	var sendResp assistant.SendResult
	if err := json.Unmarshal(rec.Body.Bytes(), &sendResp); err != nil {
		t.Fatalf("decode send: %v", err)
	}
	if sendResp.Source != "model" || sendResp.Conversation.ID != conv.ID {
		t.Fatalf("send response = %+v", sendResp)
	}

	// Send message via top-level path uses body conversation id (empty auto-create).
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/assistant/messages",
		`{"conversation_id":"conv-body","content":"Second"}`, "owner-token", "", "")
	if rec.Code != http.StatusCreated || sentConv != "conv-body" || sentContent != "Second" {
		t.Fatalf("send body conv status=%d conv=%q content=%q", rec.Code, sentConv, sentContent)
	}
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/assistant/messages", `{"content":"Auto"}`, "owner-token", "", "")
	if rec.Code != http.StatusCreated || sentConv != "" {
		t.Fatalf("send auto conv status=%d conv=%q", rec.Code, sentConv)
	}

	// Malformed JSON.
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/assistant/messages", `{"content":`, "owner-token", "", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed message status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Delete conversation.
	rec = jsonRequest(t, h, http.MethodDelete, "/api/v1/assistant/conversations/"+conv.ID, "", "owner-token", "", "")
	if rec.Code != http.StatusOK || deletedID != conv.ID || deletedTenant != owner.Tenant.ID || deletedUser != owner.User.ID {
		t.Fatalf("delete status=%d id=%q tenant=%q user=%q", rec.Code, deletedID, deletedTenant, deletedUser)
	}
	if !strings.Contains(rec.Body.String(), `"deleted":"`+conv.ID+`"`) {
		t.Fatalf("delete body = %s", rec.Body.String())
	}

	// Viewer can read conversations but not mutate them.
	rec = jsonRequest(t, h, http.MethodGet, "/api/v1/assistant/conversations", "", "viewer-token", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer list status = %d body=%s", rec.Code, rec.Body.String())
	}
	for _, tc := range []struct {
		name, method, path, body string
	}{
		{"create", http.MethodPost, "/api/v1/assistant/conversations", `{"title":"x"}`},
		{"send", http.MethodPost, "/api/v1/assistant/messages", `{"content":"hi"}`},
		{"delete", http.MethodDelete, "/api/v1/assistant/conversations/" + conv.ID, ""},
	} {
		rec = jsonRequest(t, h, tc.method, tc.path, tc.body, "viewer-token", "", "")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("viewer %s status = %d body=%s", tc.name, rec.Code, rec.Body.String())
		}
	}

	audits := auditBuf.String()
	for _, action := range []string{"assistant_conversation_created", "assistant_message_sent", "assistant_conversation_deleted"} {
		if !strings.Contains(audits, action) {
			t.Fatalf("audit missing %s: %s", action, audits)
		}
	}
	if !strings.Contains(audits, "source=model") {
		t.Fatalf("audit missing source: %s", audits)
	}
}

func TestAssistantFeedbackAndMemoryEndpoints(t *testing.T) {
	s, auditBuf, _ := accountServer(t, config.Config{})
	owner := testAccountContext("owner")
	viewer := testAccountContext("viewer")
	viewer.User.ID = "usr-20261228T100000Z-cccccccc"
	viewer.User.Email = "viewer@example.com"
	store := &fakeAccountStore{
		sessionFn: func(ctx context.Context, token string) (accounts.AuthContext, error) {
			switch token {
			case "owner-token":
				return owner, nil
			case "viewer-token":
				return viewer, nil
			default:
				return accounts.AuthContext{}, accounts.ErrUnauthenticated
			}
		},
	}
	s.accounts = store
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	msgID := "msg-20261228T100000Z-33333333"
	memID := "mem-20261228T100000Z-44444444"
	svc := &fakeAssistantService{}
	var fbTenant, fbUser, fbMsg, fbRating, fbReason string
	svc.feedbackFn = func(ctx context.Context, tenantID, userID, messageID, rating, reason string) (assistant.Feedback, error) {
		fbTenant, fbUser, fbMsg, fbRating, fbReason = tenantID, userID, messageID, rating, reason
		if messageID != msgID {
			return assistant.Feedback{}, assistant.ErrNotFound
		}
		return assistant.Feedback{ID: "fbk-20261228T100000Z-55555555", MessageID: msgID, ConversationID: "conv-20261228T100000Z-11111111", Rating: rating, Reason: reason, CreatedAt: now, UpdatedAt: now}, nil
	}
	var memListTenant, memListUser string
	svc.listMemFn = func(ctx context.Context, tenantID, userID string) ([]assistant.Memory, error) {
		memListTenant, memListUser = tenantID, userID
		return []assistant.Memory{{ID: memID, Content: "Prefer cost-first explanations", CreatedAt: now, UpdatedAt: now}}, nil
	}
	var memCreateTenant, memCreateUser, memCreateContent string
	svc.createMemFn = func(ctx context.Context, tenantID, userID, content string) (assistant.Memory, error) {
		memCreateTenant, memCreateUser, memCreateContent = tenantID, userID, content
		return assistant.Memory{ID: memID, Content: content, CreatedAt: now, UpdatedAt: now}, nil
	}
	var memUpdateTenant, memUpdateUser, memUpdateID, memUpdateContent string
	svc.updateMemFn = func(ctx context.Context, tenantID, userID, id, content string) (assistant.Memory, error) {
		memUpdateTenant, memUpdateUser, memUpdateID, memUpdateContent = tenantID, userID, id, content
		if id != memID {
			return assistant.Memory{}, assistant.ErrNotFound
		}
		return assistant.Memory{ID: id, Content: content, CreatedAt: now, UpdatedAt: now}, nil
	}
	var memDeleteTenant, memDeleteUser, memDeleteID string
	svc.deleteMemFn = func(ctx context.Context, tenantID, userID, id string) error {
		memDeleteTenant, memDeleteUser, memDeleteID = tenantID, userID, id
		if id != memID {
			return assistant.ErrNotFound
		}
		return nil
	}
	s.assistant = svc
	h := s.Handler()

	// Feedback upsert for an owned assistant message.
	rec := jsonRequest(t, h, http.MethodPost, "/api/v1/assistant/messages/"+msgID+"/feedback",
		`{"rating":"down","reason":"missing citations"}`, "owner-token", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("feedback status = %d body=%s", rec.Code, rec.Body.String())
	}
	if fbTenant != owner.Tenant.ID || fbUser != owner.User.ID || fbMsg != msgID || fbRating != "down" || fbReason != "missing citations" {
		t.Fatalf("feedback call tenant=%q user=%q msg=%q rating=%q reason=%q", fbTenant, fbUser, fbMsg, fbRating, fbReason)
	}
	if decodeBodyMap(t, rec)["feedback"].(map[string]any)["rating"] != "down" {
		t.Fatalf("feedback body = %s", rec.Body.String())
	}
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/assistant/messages/msg-20261228T100000Z-99999999/feedback",
		`{"rating":"up"}`, "owner-token", "", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown message feedback status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/assistant/messages/"+msgID+"/feedback", `{"rating":`, "owner-token", "", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed feedback status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Memory list is readable by viewer too and scoped to session tenant/user.
	for _, token := range []string{"owner-token", "viewer-token"} {
		rec = jsonRequest(t, h, http.MethodGet, "/api/v1/assistant/memory", "", token, "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("memory list status = %d body=%s", rec.Code, rec.Body.String())
		}
		body := decodeBodyMap(t, rec)
		if body["count"].(float64) != 1 || body["limit"].(float64) != assistant.MaxMemoryItems {
			t.Fatalf("memory list body = %v", body)
		}
		if token == "owner-token" && (memListTenant != owner.Tenant.ID || memListUser != owner.User.ID) {
			t.Fatalf("memory list scope tenant=%q user=%q", memListTenant, memListUser)
		}
	}
	rec = jsonRequest(t, h, http.MethodPost, "/api/v1/assistant/memory", `{"content":"Prefer cost-first explanations"}`, "owner-token", "", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("memory create status = %d body=%s", rec.Code, rec.Body.String())
	}
	if memCreateTenant != owner.Tenant.ID || memCreateUser != owner.User.ID || memCreateContent != "Prefer cost-first explanations" {
		t.Fatalf("memory create call tenant=%q user=%q content=%q", memCreateTenant, memCreateUser, memCreateContent)
	}
	rec = jsonRequest(t, h, http.MethodPut, "/api/v1/assistant/memory/"+memID, `{"content":"Updated note"}`, "owner-token", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("memory update status = %d body=%s", rec.Code, rec.Body.String())
	}
	if memUpdateTenant != owner.Tenant.ID || memUpdateUser != owner.User.ID || memUpdateID != memID || memUpdateContent != "Updated note" {
		t.Fatalf("memory update call tenant=%q user=%q id=%q content=%q", memUpdateTenant, memUpdateUser, memUpdateID, memUpdateContent)
	}
	rec = jsonRequest(t, h, http.MethodPut, "/api/v1/assistant/memory/mem-20261228T100000Z-99999999", `{"content":"x"}`, "owner-token", "", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown memory update status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = jsonRequest(t, h, http.MethodDelete, "/api/v1/assistant/memory/"+memID, "", "owner-token", "", "")
	if rec.Code != http.StatusOK || memDeleteTenant != owner.Tenant.ID || memDeleteUser != owner.User.ID || memDeleteID != memID {
		t.Fatalf("memory delete status=%d tenant=%q user=%q id=%q body=%s", rec.Code, memDeleteTenant, memDeleteUser, memDeleteID, rec.Body.String())
	}

	// Viewer is read-only for feedback and memory mutations.
	for _, tc := range []struct {
		name, method, path, body string
	}{
		{"feedback", http.MethodPost, "/api/v1/assistant/messages/" + msgID + "/feedback", `{"rating":"up"}`},
		{"memory create", http.MethodPost, "/api/v1/assistant/memory", `{"content":"x"}`},
		{"memory update", http.MethodPut, "/api/v1/assistant/memory/" + memID, `{"content":"x"}`},
		{"memory delete", http.MethodDelete, "/api/v1/assistant/memory/" + memID, ""},
	} {
		rec = jsonRequest(t, h, tc.method, tc.path, tc.body, "viewer-token", "", "")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("viewer %s status = %d body=%s", tc.name, rec.Code, rec.Body.String())
		}
	}

	audits := auditBuf.String()
	for _, action := range []string{"assistant_feedback_recorded", "assistant_memory_added", "assistant_memory_updated", "assistant_memory_deleted"} {
		if !strings.Contains(audits, action) {
			t.Fatalf("audit missing %s: %s", action, audits)
		}
	}
}

func TestAssistantErrorMapping(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantBody   string
		forbidBody string
	}{
		{"invalid", fmt.Errorf("%w: content is required", assistant.ErrInvalid), http.StatusBadRequest, "content is required", ""},
		{"not found", assistant.ErrNotFound, http.StatusNotFound, "not found", ""},
		{"unavailable", assistant.ErrUnavailable, http.StatusServiceUnavailable, "unavailable", ""},
		{"no speech", assistant.ErrNoSpeech, http.StatusUnprocessableEntity, "speech", ""},
		{"upstream", fmt.Errorf("%w: ollama secret upstream detail", assistant.ErrUpstream), http.StatusBadGateway, "assistant upstream request failed", "secret upstream"},
		{"internal", errors.New("pq: secret internal detail"), http.StatusInternalServerError, "assistant operation failed", "secret internal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := accountServer(t, config.Config{})
			owner := testAccountContext("owner")
			s.accounts = &fakeAccountStore{
				sessionFn: func(ctx context.Context, token string) (accounts.AuthContext, error) {
					return owner, nil
				},
			}
			s.assistant = &fakeAssistantService{
				sendFn: func(ctx context.Context, tenantID, userID, conversationID, content string) (assistant.SendResult, error) {
					return assistant.SendResult{}, tc.err
				},
			}
			rec := jsonRequest(t, s.Handler(), http.MethodPost, "/api/v1/assistant/messages", `{"content":"hi"}`, "owner-token", "", "")
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Fatalf("body = %s, want substring %q", rec.Body.String(), tc.wantBody)
			}
			if tc.forbidBody != "" && strings.Contains(rec.Body.String(), tc.forbidBody) {
				t.Fatalf("body leaked forbidden text %q: %s", tc.forbidBody, rec.Body.String())
			}
		})
	}
}

func multipartAudio(t *testing.T, field, filename, contentType string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if field != "" {
		h := make(map[string][]string)
		if contentType != "" {
			h["Content-Disposition"] = []string{fmt.Sprintf(`form-data; name=%q; filename=%q`, field, filename)}
			h["Content-Type"] = []string{contentType}
		}
		part, err := w.CreatePart(h)
		if err != nil {
			t.Fatalf("CreatePart: %v", err)
		}
		if _, err := part.Write(data); err != nil {
			t.Fatalf("Write part: %v", err)
		}
	} else {
		if err := w.WriteField("other", "value"); err != nil {
			t.Fatalf("WriteField: %v", err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	return &buf, w.FormDataContentType()
}

func doMultipart(t *testing.T, h http.Handler, cookieToken string, body *bytes.Buffer, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/transcribe", body)
	req.Header.Set("Content-Type", contentType)
	if cookieToken != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookieToken})
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAssistantTranscribeEndpoint(t *testing.T) {
	owner := testAccountContext("owner")
	viewer := testAccountContext("viewer")
	viewer.User.ID = "usr-20261228T100000Z-cccccccc"
	viewer.User.Email = "viewer@example.com"
	setup := func(t *testing.T, withSTT bool) (*Server, *fakeAssistantService, *bytes.Buffer) {
		t.Helper()
		s, auditBuf, _ := accountServer(t, config.Config{})
		s.accounts = &fakeAccountStore{
			sessionFn: func(ctx context.Context, token string) (accounts.AuthContext, error) {
				switch token {
				case "owner-token":
					return owner, nil
				case "viewer-token":
					return viewer, nil
				default:
					return accounts.AuthContext{}, accounts.ErrUnauthenticated
				}
			},
		}
		svc := &fakeAssistantService{}
		s.assistant = svc
		if withSTT {
			s.stt = fakeSTT{}
		}
		return s, svc, auditBuf
	}

	// STT_URL not configured: 503 before parsing the upload.
	s, _, _ := setup(t, false)
	rec := jsonRequest(t, s.Handler(), http.MethodPost, "/api/v1/assistant/transcribe", "", "owner-token", "", "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "STT_URL not configured") {
		t.Fatalf("no stt status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Successful transcription: safe filename, clean mime, audio bytes and audit.
	s, svc, auditBuf := setup(t, true)
	var gotFilename, gotType string
	var gotAudio []byte
	svc.transcribeFn = func(ctx context.Context, filename, contentType string, audio []byte) (assistant.Transcript, error) {
		gotFilename, gotType, gotAudio = filename, contentType, append([]byte(nil), audio...)
		return assistant.Transcript{Text: "hello world", Language: "en", LanguageProbability: 0.98, Duration: 1.5, Model: "small.en"}, nil
	}
	h := s.Handler()
	body, ct := multipartAudio(t, "audio", "../../clip.webm", "audio/webm;codecs=opus", []byte("fake-webm-audio"))
	rec = doMultipart(t, h, "owner-token", body, ct)
	if rec.Code != http.StatusOK {
		t.Fatalf("transcribe status = %d body=%s", rec.Code, rec.Body.String())
	}
	if gotFilename != "upload.webm" || gotType != "audio/webm" || string(gotAudio) != "fake-webm-audio" {
		t.Fatalf("transcribe calls filename=%q type=%q audio=%q", gotFilename, gotType, string(gotAudio))
	}
	var tr assistant.Transcript
	if err := json.Unmarshal(rec.Body.Bytes(), &tr); err != nil {
		t.Fatalf("decode transcript: %v", err)
	}
	if tr.Text != "hello world" || tr.Language != "en" || tr.Model != "small.en" {
		t.Fatalf("transcript = %+v", tr)
	}
	if !strings.Contains(auditBuf.String(), "assistant_transcribed") || !strings.Contains(auditBuf.String(), "chars=11") {
		t.Fatalf("audit = %s", auditBuf.String())
	}

	// A filename without extension derives the safe name from content type.
	body, ct = multipartAudio(t, "audio", "blob", "audio/wav", []byte("wav-bytes"))
	rec = doMultipart(t, h, "owner-token", body, ct)
	if rec.Code != http.StatusOK || gotFilename != "upload.wav" || gotType != "audio/wav" {
		t.Fatalf("content-type-derived upload status=%d filename=%q type=%q", rec.Code, gotFilename, gotType)
	}

	// Unsupported audio type, missing field, empty file.
	body, ct = multipartAudio(t, "audio", "notes.txt", "text/plain", []byte("not audio"))
	rec = doMultipart(t, h, "owner-token", body, ct)
	if rec.Code != http.StatusUnsupportedMediaType || !strings.Contains(rec.Body.String(), "unsupported audio type") {
		t.Fatalf("unsupported type status = %d body=%s", rec.Code, rec.Body.String())
	}
	body, ct = multipartAudio(t, "", "", "", nil)
	rec = doMultipart(t, h, "owner-token", body, ct)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "audio file field is required") {
		t.Fatalf("missing audio field status = %d body=%s", rec.Code, rec.Body.String())
	}
	body, ct = multipartAudio(t, "audio", "empty.wav", "audio/wav", nil)
	rec = doMultipart(t, h, "owner-token", body, ct)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "audio file is empty") {
		t.Fatalf("empty audio status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Oversized file: >10 MB rejected.
	oversized := make([]byte, assistant.MaxAudioBytes+1)
	body, ct = multipartAudio(t, "audio", "big.wav", "audio/wav", oversized)
	rec = doMultipart(t, h, "owner-token", body, ct)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized audio status = %d body=%s", rec.Code, rec.Body.String())
	}
	// Body far beyond the request cap is rejected as 413 too.
	body, ct = multipartAudio(t, "audio", "big.wav", "audio/wav", make([]byte, assistant.MaxAudioBytes+(2<<20)))
	rec = doMultipart(t, h, "owner-token", body, ct)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("far oversized audio status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Viewer is read-only even for transcription.
	body, ct = multipartAudio(t, "audio", "clip.wav", "audio/wav", []byte("wav"))
	rec = doMultipart(t, h, "viewer-token", body, ct)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer transcribe status = %d body=%s", rec.Code, rec.Body.String())
	}

	// No-speech and upstream errors map to 422 and generic 502.
	svc.transcribeFn = func(ctx context.Context, filename, contentType string, audio []byte) (assistant.Transcript, error) {
		return assistant.Transcript{}, assistant.ErrNoSpeech
	}
	body, ct = multipartAudio(t, "audio", "silence.wav", "audio/wav", []byte("wav"))
	rec = doMultipart(t, h, "owner-token", body, ct)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("no speech status = %d body=%s", rec.Code, rec.Body.String())
	}
	svc.transcribeFn = func(ctx context.Context, filename, contentType string, audio []byte) (assistant.Transcript, error) {
		return assistant.Transcript{}, fmt.Errorf("%w: dial tcp secret-stt:8010 failed", assistant.ErrUpstream)
	}
	body, ct = multipartAudio(t, "audio", "clip.wav", "audio/wav", []byte("wav"))
	rec = doMultipart(t, h, "owner-token", body, ct)
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "secret-stt") {
		t.Fatalf("upstream error status = %d body=%s", rec.Code, rec.Body.String())
	}
}
