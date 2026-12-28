package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/fills"
)

const (
	testReadSecret  = "read-secret-0123456789"
	testWriteSecret = "write-secret-0123456789"
	testAPIKeys     = "reader:read:" + testReadSecret + ",trader:write:" + testWriteSecret
)

func authTestServer(t *testing.T, cfg config.Config) (*Server, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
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

func authConfig(t *testing.T, keys string) config.Config {
	t.Helper()
	return config.Config{
		Port: "0", Env: "test", Version: "9.9.9-test",
		DataDir: t.TempDir(), APIKeys: keys,
	}
}

func authedRequest(t *testing.T, h http.Handler, method, path, header, value, body, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if header != "" {
		req.Header.Set(header, value)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestNewValidatesAPIKeys(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	aud := audit.New(io.Discard)

	makeServer := func(cfg config.Config) (*Server, error) {
		s, err := New(cfg, log, aud, nil)
		if err == nil {
			t.Cleanup(func() { _ = s.Close() })
		}
		return s, err
	}

	// Production without keys must fail closed.
	cfg := config.Config{Env: "production", DataDir: t.TempDir()}
	if _, err := makeServer(cfg); err == nil || !strings.Contains(err.Error(), "API_KEYS is required") {
		t.Fatalf("production without keys err = %v", err)
	}
	// Production with keys starts.
	cfg.APIKeys = testAPIKeys
	if _, err := makeServer(cfg); err != nil {
		t.Fatalf("production with keys: %v", err)
	}
	// Non-production without keys stays disabled.
	cfg = config.Config{Env: "test", DataDir: t.TempDir()}
	s, err := makeServer(cfg)
	if err != nil {
		t.Fatalf("test without keys: %v", err)
	}
	if s.auth.Enabled() {
		t.Fatal("auth should be disabled without API_KEYS")
	}

	// Malformed keys fail startup without leaking secrets.
	secret := "too-short"
	cfg = config.Config{Env: "test", DataDir: t.TempDir(), APIKeys: "reader:read:" + secret}
	_, err = makeServer(cfg)
	if err == nil {
		t.Fatal("expected malformed API_KEYS error")
	}
	if !strings.Contains(err.Error(), "secret must be at least") {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("error leaked secret: %v", err)
	}
}

func TestRequireAuthPublicAndRejectsMissingOrBadKeys(t *testing.T) {
	cfg := authConfig(t, testAPIKeys)
	cfg.AuditFile = cfg.DataDir + "/audit.jsonl"
	s, auditBuf, logBuf := authTestServer(t, cfg)
	h := s.Handler()

	for _, path := range []string{"/healthz", "/readyz"} {
		rec := authedRequest(t, h, http.MethodGet, path, "", "", "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s without key status = %d body %s", path, rec.Code, rec.Body.String())
		}
	}

	rec := authedRequest(t, h, http.MethodGet, "/api/v1/meta", "", "", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing key status = %d, want 401", rec.Code)
	}
	if got := rec.Header().Get("WWW-Authenticate"); got != `Bearer realm="marketpulse"` {
		t.Fatalf("WWW-Authenticate = %q", got)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] != "missing API key" {
		t.Fatalf("missing key body = %s err=%v", rec.Body.String(), err)
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Fatal("401 response missing request id")
	}

	badRequests := []struct {
		name, header, value string
	}{
		{"wrong bearer", "Authorization", "Bearer wrong-secret-0123456789"},
		{"malformed scheme", "Authorization", "Basic " + testReadSecret},
		{"bearer without token", "Authorization", "Bearer"},
		{"wrong x-api-key", "X-API-Key", "wrong-secret-0123456789"},
		{"empty x-api-key", "X-API-Key", "   "},
	}
	for _, tc := range badRequests {
		t.Run(tc.name, func(t *testing.T) {
			rec := authedRequest(t, h, http.MethodGet, "/api/v1/meta", tc.header, tc.value, "", "")
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401 body=%s", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("WWW-Authenticate"); got != `Bearer realm="marketpulse"` {
				t.Fatalf("WWW-Authenticate = %q", got)
			}
			if strings.Contains(rec.Body.String(), "wrong-secret") || strings.Contains(rec.Body.String(), testReadSecret) {
				t.Fatalf("response leaked a credential: %s", rec.Body.String())
			}
		})
	}

	// Authorization takes precedence over X-API-Key when both are present.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/meta", nil)
	req.Header.Set("Authorization", "Bearer wrong-secret-0123456789")
	req.Header.Set("X-API-Key", testReadSecret)
	prec := httptest.NewRecorder()
	h.ServeHTTP(prec, req)
	if prec.Code != http.StatusUnauthorized {
		t.Fatalf("Authorization precedence status = %d, want 401", prec.Code)
	}

	// Unknown non-API paths are not intercepted by auth.
	rec = authedRequest(t, h, http.MethodGet, "/not-api", "", "", "", "")
	if rec.Code == http.StatusUnauthorized {
		t.Fatalf("non-API path was challenged: %d", rec.Code)
	}

	for _, buf := range []string{auditBuf.String(), logBuf.String()} {
		if strings.Contains(buf, testReadSecret) || strings.Contains(buf, testWriteSecret) {
			t.Fatalf("secrets leaked into logs/audit: %s", buf)
		}
	}
}

func TestRequireAuthScopesAndActorAttribution(t *testing.T) {
	s, auditBuf, logBuf := authTestServer(t, authConfig(t, testAPIKeys))
	h := s.Handler()

	// Read key can call safe methods and sees its principal in meta.
	rec := authedRequest(t, h, http.MethodGet, "/api/v1/meta", "Authorization", "Bearer "+testReadSecret, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("reader meta status = %d body %s", rec.Code, rec.Body.String())
	}
	var meta map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	if meta["auth_enabled"] != true || meta["actor"] != "reader" || meta["scope"] != "read" {
		t.Fatalf("meta auth fields = %v", meta)
	}
	if rec := authedRequest(t, h, http.MethodGet, "/api/v1/tradebooks", "X-API-Key", testReadSecret, "", ""); rec.Code != http.StatusOK {
		t.Fatalf("reader list tradebooks status = %d body %s", rec.Code, rec.Body.String())
	}

	// Read key cannot mutate state.
	journalBody := `{"symbol":"NIFTY","side":"long","thesis":"auth test"}`
	rec = authedRequest(t, h, http.MethodPost, "/api/v1/journal", "Authorization", "Bearer "+testReadSecret, journalBody, "application/json")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("reader journal create status = %d, want 403 body %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "API key is read-only") {
		t.Fatalf("403 body = %s", rec.Body.String())
	}
	if rec := authedRequest(t, h, http.MethodGet, "/api/v1/journal", "Authorization", "Bearer "+testReadSecret, "", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"entries":[]`) {
		t.Fatalf("read-only request created data: %d %s", rec.Code, rec.Body.String())
	}

	// Write key via X-API-Key can create a journal entry attributed to its actor.
	rec = authedRequest(t, h, http.MethodPost, "/api/v1/journal", "X-API-Key", testWriteSecret, journalBody, "application/json")
	if rec.Code != http.StatusCreated {
		t.Fatalf("writer journal create status = %d body %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(auditBuf.String(), `"actor":"trader"`) || !strings.Contains(auditBuf.String(), `"action":"journal_entry_created"`) {
		t.Fatalf("audit missing actor attribution: %s", auditBuf.String())
	}
	rec = authedRequest(t, h, http.MethodGet, "/api/v1/meta", "X-API-Key", testWriteSecret, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("writer meta status = %d body %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"actor":"trader"`) || !strings.Contains(rec.Body.String(), `"scope":"write"`) {
		t.Fatalf("writer meta = %s", rec.Body.String())
	}

	// Write key via Bearer on a multipart/CSV import records the actor on the
	// stored import and in the audit trail.
	rec = authedRequest(t, h, http.MethodPost, "/api/v1/tradebooks?source=zerodha&file_name=book.csv", "Authorization", "Bearer "+testWriteSecret, tradebookCSV, "text/csv")
	if rec.Code != http.StatusOK {
		t.Fatalf("writer tradebook import status = %d body %s", rec.Code, rec.Body.String())
	}
	var imp fills.Import
	if err := json.Unmarshal(rec.Body.Bytes(), &imp); err != nil {
		t.Fatalf("decode import: %v", err)
	}
	if imp.Actor != "trader" {
		t.Fatalf("import actor = %q, want trader", imp.Actor)
	}
	rec = authedRequest(t, h, http.MethodGet, "/api/v1/tradebooks/"+imp.ImportID, "Authorization", "Bearer "+testReadSecret, "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"actor":"trader"`) {
		t.Fatalf("stored import actor missing: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(auditBuf.String(), `"action":"tradebook_imported"`) {
		t.Fatalf("audit missing tradebook import: %s", auditBuf.String())
	}
	if !strings.Contains(auditBuf.String(), `"actor":"trader"`) {
		t.Fatalf("audit missing trader actor: %s", auditBuf.String())
	}

	// Read key remains allowed to download exports while unauthenticated
	// requests are rejected.
	if rec := authedRequest(t, h, http.MethodGet, "/api/v1/backtests/run-x/export?format=json", "", "", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous export status = %d, want 401", rec.Code)
	}
	if rec := authedRequest(t, h, http.MethodGet, "/api/v1/backtests/run-x/export?format=json", "Authorization", "Bearer "+testWriteSecret, "", ""); rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden {
		t.Fatalf("writer export rejected: %d %s", rec.Code, rec.Body.String())
	}

	for _, buf := range []string{auditBuf.String(), logBuf.String()} {
		if strings.Contains(buf, testReadSecret) || strings.Contains(buf, testWriteSecret) {
			t.Fatalf("secrets leaked into logs/audit: %s", buf)
		}
	}
}

func TestReadyzReportsAuthStatus(t *testing.T) {
	s := newReadyServerConfig(t, authConfig(t, testAPIKeys), nil)
	code, body := decodeReady(t, s)
	if code != http.StatusOK {
		t.Fatalf("readyz status = %d body=%+v", code, body)
	}
	authCheck := checkByName(t, body, "auth")
	if !authCheck.OK || authCheck.Status != "ok" || authCheck.Detail != "API key required" {
		t.Fatalf("auth check = %+v", authCheck)
	}
	// Health probes stay public even when /api/* is protected.
	rec := do(t, s.Handler(), http.MethodGet, "/readyz")
	if rec.Code != http.StatusOK {
		t.Fatalf("unauthenticated readyz status = %d", rec.Code)
	}
	rec = do(t, s.Handler(), http.MethodGet, "/api/v1/meta")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated meta status = %d, want 401", rec.Code)
	}
}

func TestMetaAuthFieldsWhenDisabled(t *testing.T) {
	rec := do(t, testServer(t).Handler(), http.MethodGet, "/api/v1/meta")
	if rec.Code != http.StatusOK {
		t.Fatalf("meta status = %d body %s", rec.Code, rec.Body.String())
	}
	var meta map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	if meta["auth_enabled"] != false {
		t.Fatalf("auth_enabled = %v, want false", meta["auth_enabled"])
	}
	if _, ok := meta["actor"]; ok {
		t.Fatalf("disabled auth should not advertise actor: %v", meta)
	}
}
