package filelock

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestAcquireExclusiveAndRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", ".write.lock")
	l1, err := Acquire(path)
	if err != nil {
		t.Fatalf("acquire 1: %v", err)
	}
	if _, err := Acquire(path); !errors.Is(err, ErrLocked) {
		t.Fatalf("second acquire err=%v, want ErrLocked", err)
	}
	if err := l1.Release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	l2, err := Acquire(path)
	if err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	if err := l2.Release(); err != nil {
		t.Fatal(err)
	}
	if err := l2.Release(); err != nil {
		t.Fatalf("double release: %v", err)
	}
}
