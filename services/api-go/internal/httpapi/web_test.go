package httpapi

import (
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

func webTestServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><div id=root></div>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "app.js"), []byte("console.log('mp')"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Port: "0", Env: "test", Version: "9.9.9-test", DataDir: t.TempDir(), WebDir: dir}
	s, err := New(cfg, slog.New(slog.NewJSONHandler(io.Discard, nil)), audit.New(io.Discard), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestSPAHosting(t *testing.T) {
	h := webTestServer(t).Handler()

	rec := do(t, h, http.MethodGet, "/")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "id=root") {
		t.Fatalf("GET / = %d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("index cache-control = %q", got)
	}

	rec = do(t, h, http.MethodGet, "/assets/app.js")
	if rec.Code != http.StatusOK || rec.Body.String() != "console.log('mp')" {
		t.Fatalf("GET asset = %d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Fatalf("asset cache-control = %q", got)
	}

	rec = do(t, h, http.MethodGet, "/client/route")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "id=root") {
		t.Fatalf("SPA fallback = %d %q", rec.Code, rec.Body.String())
	}

	rec = do(t, h, http.MethodGet, "/missing.png")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing asset = %d, want 404", rec.Code)
	}

	rec = do(t, h, http.MethodGet, "/api/v1/does-not-exist")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"error":"not found"`) {
		t.Fatalf("unknown API path = %d %q", rec.Code, rec.Body.String())
	}

	rec = do(t, h, http.MethodGet, "/healthz")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Fatalf("healthz = %d %q", rec.Code, rec.Body.String())
	}
}

func TestSPAHostingRequiresIndex(t *testing.T) {
	cfg := config.Config{Env: "test", Version: "test", DataDir: t.TempDir(), WebDir: t.TempDir()}
	if _, err := New(cfg, slog.New(slog.NewJSONHandler(io.Discard, nil)), audit.New(io.Discard), nil); err == nil {
		t.Fatal("New with WEB_DIR missing index.html should fail")
	}
}
