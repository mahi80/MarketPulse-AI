// Package filelock provides a non-blocking advisory single-writer lock.
package filelock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrLocked reports that another process currently holds the lock.
var ErrLocked = errors.New("filelock: already held by another writer")

// Lock is an exclusive advisory lock held on a file descriptor.
type Lock struct {
	file *os.File
	path string
}

// Acquire takes a non-blocking exclusive lock on path, creating parent
// directories and the lock file if needed. The lock is released by Release or
// when the process exits/crashes (kernel closes the descriptor).
func Acquire(path string) (*Lock, error) {
	if path == "" {
		return nil, errors.New("filelock: path is required")
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("filelock: create dir: %w", err)
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("filelock: open: %w", err)
	}
	if err := lockFile(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &Lock{file: f, path: path}, nil
}

// Release releases the lock and closes the descriptor. Safe to call twice.
func (l *Lock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	f := l.file
	l.file = nil
	err := unlockFile(f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Path returns the lock file path.
func (l *Lock) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}
