package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestCorruptStoresReturnStoreCorrupt(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	h := s.Handler()
	dataDir := s.cfg.DataDir

	// Corrupt stored bars CSV.
	if err := os.MkdirAll(filepath.Join(dataDir, "bars"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "bars", "BROKEN.csv"), []byte("time,open\nnope\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/bars", "/api/v1/bars/BROKEN"} {
		rec := do(t, h, http.MethodGet, path)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("GET %s status = %d, want 500 (body %s)", path, rec.Code, rec.Body.String())
		}
		var body struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Code != "store_corrupt" {
			t.Fatalf("GET %s code = %q, want store_corrupt (body %s)", path, body.Code, rec.Body.String())
		}
	}

	// Corrupt stored run JSON.
	if err := os.MkdirAll(filepath.Join(dataDir, "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "runs", "run-broken.json"), []byte(`{"id":"run-broken",`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/backtests", "/api/v1/backtests/run-broken"} {
		rec := do(t, h, http.MethodGet, path)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("GET %s status = %d, want 500 (body %s)", path, rec.Code, rec.Body.String())
		}
		var body struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Code != "store_corrupt" {
			t.Fatalf("GET %s code = %q, want store_corrupt (body %s)", path, body.Code, rec.Body.String())
		}
	}
}
