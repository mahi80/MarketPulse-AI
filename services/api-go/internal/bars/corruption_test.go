package bars

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestListAndLoadRejectCorruptAndSymlinkStores(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if err := os.WriteFile(filepath.Join(dir, "BROKEN.csv"), []byte("ts,open,high,low,close,volume\nbad,row\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load("BROKEN"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Load corrupt err = %v, want ErrCorrupt", err)
	}
	if _, err := s.List(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("List corrupt err = %v, want ErrCorrupt", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "EMPTY.csv"), []byte("ts,open,high,low,close,volume\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load("EMPTY"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Load empty err = %v, want ErrCorrupt", err)
	}
	_ = os.Remove(filepath.Join(dir, "BROKEN.csv"))
	_ = os.Remove(filepath.Join(dir, "EMPTY.csv"))
	target := filepath.Join(t.TempDir(), "target.csv")
	if err := os.WriteFile(target, []byte("100,10,11,9,10,1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "LINK.csv")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, err := s.List(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("List symlink err = %v, want ErrCorrupt", err)
	}
}
