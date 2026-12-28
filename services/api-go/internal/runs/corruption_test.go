package runs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestListAndGetRejectCorruptAndSymlinkRuns(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	bad := filepath.Join(dir, "run-bad.json")
	if err := os.WriteFile(bad, []byte(`{"id":"run-bad","created_at":"2026-12-28T09:00:00Z","report":`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("run-bad"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Get corrupt err = %v, want ErrCorrupt", err)
	}
	if _, err := s.List(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("List corrupt err = %v, want ErrCorrupt", err)
	}
	// Embedded ID mismatch is corrupt even when JSON parses.
	if err := os.WriteFile(bad, []byte(`{"id":"run-other","created_at":"2026-12-28T09:00:00Z","strategy":{},"config":{},"report":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("run-bad"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Get id mismatch err = %v, want ErrCorrupt", err)
	}
	if _, err := s.List(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("List id mismatch err = %v, want ErrCorrupt", err)
	}
	_ = os.Remove(bad)
	run := sampleRun()
	run.ID = "run-ok"
	run.CreatedAt = time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	if err := s.Save(run); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "run-link.json")
	if err := os.Symlink(filepath.Join(dir, "run-ok.json"), link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, err := s.Get("run-link"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Get symlink err = %v, want ErrCorrupt", err)
	}
	if _, err := s.List(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("List symlink err = %v, want ErrCorrupt", err)
	}
}
