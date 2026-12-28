package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
)

type healthBacktester struct {
	fakeBacktester
	healthErr error
}

func (h *healthBacktester) CheckHealth() error { return h.healthErr }

func newReadyServerConfig(t *testing.T, cfg config.Config, bt Backtester) *Server {
	t.Helper()
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	s, err := New(cfg, log, audit.New(io.Discard), bt)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func newReadyServer(t *testing.T, dataDir, auditFile string, bt Backtester) *Server {
	t.Helper()
	cfg := config.Config{Env: "test", Version: "9.9.9-test", DataDir: dataDir, AuditFile: auditFile}
	return newReadyServerConfig(t, cfg, bt)
}

func decodeReady(t *testing.T, s *Server) (int, readyResponse) {
	t.Helper()
	rec := do(t, s.Handler(), http.MethodGet, "/readyz")
	var body readyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode readyz: %v (body=%s)", err, rec.Body.String())
	}
	return rec.Code, body
}

func checkByName(t *testing.T, body readyResponse, name string) readyCheck {
	t.Helper()
	for _, c := range body.Checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("check %q missing from %+v", name, body.Checks)
	return readyCheck{}
}

func TestReadyzAllGreen(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	auditFile := filepath.Join(root, "audit.jsonl")
	cfg := config.Config{
		Env: "test", Version: "9.9.9-test", DataDir: dataDir, AuditFile: auditFile,
		APIKeys: "reader:read:ready-secret-0123456789",
	}
	s := newReadyServerConfig(t, cfg, &healthBacktester{})
	code, body := decodeReady(t, s)
	if code != http.StatusOK || body.Status != "ready" || body.Version != "9.9.9-test" || body.Env != "test" {
		t.Fatalf("code=%d body=%+v", code, body)
	}
	if len(body.Checks) != 7 {
		t.Fatalf("checks = %+v", body.Checks)
	}
	wantOrder := []string{"data_dir", "audit", "engine", "auth", "database", "llm", "stt"}
	for i, name := range wantOrder {
		c := body.Checks[i]
		if c.Name != name || !c.OK {
			t.Fatalf("check[%d] = %+v, want %s ok", i, c, name)
		}
		if i < 4 && c.Status != "ok" {
			t.Fatalf("check[%d] = %+v, want ok status", i, c)
		}
		if i >= 4 && (c.Status != "disabled" || c.Detail == "") {
			t.Fatalf("check[%d] = %+v, want disabled with detail", i, c)
		}
	}
	if dc := checkByName(t, body, "data_dir"); dc.Detail != "writable" {
		t.Fatalf("data_dir detail = %q", dc.Detail)
	}
	if ac := checkByName(t, body, "audit"); ac.Detail != "writable" {
		t.Fatalf("audit detail = %q", ac.Detail)
	}
	if ec := checkByName(t, body, "engine"); ec.Detail != "configured" {
		t.Fatalf("engine detail = %q", ec.Detail)
	}
	if au := checkByName(t, body, "auth"); au.Detail != "API key required" {
		t.Fatalf("auth detail = %q", au.Detail)
	}
	// The readiness probe leaves no temp files behind and creates the audit file.
	// The persistent single-writer lock marker is expected.
	entries, err := os.ReadDir(dataDir)
	if err != nil || len(entries) != 1 || entries[0].Name() != ".write.lock" {
		t.Fatalf("data dir entries after probe = %v err=%v", entries, err)
	}
	if _, err := os.Stat(auditFile); err != nil {
		t.Fatalf("audit file not created by probe: %v", err)
	}
}

func TestReadyzDisabledOptionalDependencies(t *testing.T) {
	s := testServer(t)
	code, body := decodeReady(t, s)
	if code != http.StatusOK || body.Status != "ready" {
		t.Fatalf("code=%d body=%+v", code, body)
	}
	auditCheck := checkByName(t, body, "audit")
	if !auditCheck.OK || auditCheck.Status != "disabled" || auditCheck.Detail == "" {
		t.Fatalf("audit check = %+v", auditCheck)
	}
	eng := checkByName(t, body, "engine")
	if !eng.OK || eng.Status != "disabled" || eng.Detail == "" {
		t.Fatalf("engine check = %+v", eng)
	}
	if dd := checkByName(t, body, "data_dir"); !dd.OK || dd.Status != "ok" {
		t.Fatalf("data_dir check = %+v", dd)
	}
	au := checkByName(t, body, "auth")
	if !au.OK || au.Status != "disabled" || !strings.Contains(au.Detail, "unauthenticated") {
		t.Fatalf("auth check = %+v", au)
	}
	for _, name := range []string{"database", "llm", "stt"} {
		c := checkByName(t, body, name)
		if !c.OK || c.Status != "disabled" || c.Detail == "" {
			t.Fatalf("%s check = %+v", name, c)
		}
	}
}

func TestReadyzEngineWithoutHealthCheckerIsConfigured(t *testing.T) {
	s := newReadyServer(t, t.TempDir(), "", &fakeBacktester{})
	code, body := decodeReady(t, s)
	if code != http.StatusOK || body.Status != "ready" {
		t.Fatalf("code=%d body=%+v", code, body)
	}
	eng := checkByName(t, body, "engine")
	if !eng.OK || eng.Status != "ok" || eng.Detail != "configured" {
		t.Fatalf("engine check = %+v", eng)
	}
}

func TestReadyzDataDirFailure(t *testing.T) {
	root := t.TempDir()
	fileAsDir := filepath.Join(root, "not-a-dir")
	if err := os.WriteFile(fileAsDir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newReadyServer(t, filepath.Join(root, "data"), "", nil)
	// Simulate DATA_DIR becoming unusable after startup; startup itself fails
	// closed if the single-writer lock cannot be created.
	s.cfg.DataDir = fileAsDir
	code, body := decodeReady(t, s)
	if code != http.StatusServiceUnavailable || body.Status != "not_ready" {
		t.Fatalf("code=%d body=%+v", code, body)
	}
	dd := checkByName(t, body, "data_dir")
	if dd.OK || dd.Status != "failed" || dd.Detail == "" {
		t.Fatalf("data_dir check = %+v", dd)
	}
	if dd.Detail == fileAsDir {
		t.Fatalf("detail leaks server path: %q", dd.Detail)
	}
	if eng := checkByName(t, body, "engine"); !eng.OK || eng.Status != "disabled" {
		t.Fatalf("engine check = %+v", eng)
	}
}

func TestReadyzAuditFailure(t *testing.T) {
	root := t.TempDir()
	auditDir := filepath.Join(root, "audit-dir")
	if err := os.MkdirAll(auditDir, 0o755); err != nil {
		t.Fatal(err)
	}
	s := newReadyServer(t, filepath.Join(root, "data"), auditDir, nil)
	code, body := decodeReady(t, s)
	if code != http.StatusServiceUnavailable || body.Status != "not_ready" {
		t.Fatalf("code=%d body=%+v", code, body)
	}
	if ac := checkByName(t, body, "audit"); ac.OK || ac.Status != "failed" {
		t.Fatalf("audit check = %+v", ac)
	}
}

func TestReadyzEngineFailure(t *testing.T) {
	s := newReadyServer(t, t.TempDir(), "", &healthBacktester{healthErr: errors.New("missing binary at /secret/path")})
	code, body := decodeReady(t, s)
	if code != http.StatusServiceUnavailable || body.Status != "not_ready" {
		t.Fatalf("code=%d body=%+v", code, body)
	}
	eng := checkByName(t, body, "engine")
	if eng.OK || eng.Status != "failed" || eng.Detail == "" {
		t.Fatalf("engine check = %+v", eng)
	}
	if eng.Detail == "missing binary at /secret/path" {
		t.Fatalf("detail leaks internal error: %q", eng.Detail)
	}
	// /healthz stays liveness-only even when readiness is failing.
	rec := do(t, s.Handler(), http.MethodGet, "/healthz")
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz = %d", rec.Code)
	}
}
