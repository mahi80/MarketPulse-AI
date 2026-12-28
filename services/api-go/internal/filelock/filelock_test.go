package filelock

import (
	"errors"
	"os"
	"os/exec"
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

func TestLockReleasedWhenOwningProcessExitsWithoutRelease(t *testing.T) {
	path := os.Getenv("MP_FILELOCK_CRASH_PATH")
	if path != "" {
		if _, err := Acquire(path); err != nil {
			os.Exit(2)
		}
		// Exit without Release to model a process crash.
		os.Exit(0)
	}
	path = filepath.Join(t.TempDir(), ".write.lock")
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockReleasedWhenOwningProcessExitsWithoutRelease$")
	cmd.Env = append(os.Environ(), "MP_FILELOCK_CRASH_PATH="+path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("helper process: %v output=%s", err, out)
	}
	l, err := Acquire(path)
	if err != nil {
		t.Fatalf("acquire after owner crash exit: %v", err)
	}
	if err := l.Release(); err != nil {
		t.Fatalf("release after crash recovery: %v", err)
	}
}
