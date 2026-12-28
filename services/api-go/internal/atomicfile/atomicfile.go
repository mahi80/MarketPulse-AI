// Package atomicfile provides small helpers for writing files without exposing
// partially written content and without overwriting existing files.
package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
)

// WriteExclusive atomically creates path with data and returns true. If path
// already exists it leaves the existing file untouched and returns false, nil.
//
// The data is first written and fsynced to a temporary file in the target
// directory, then hard-linked into place. Readers therefore see either no file
// or the complete file, never a partial write; the exclusive link preserves the
// create-if-not-exists behavior callers rely on for collision handling.
func WriteExclusive(path string, data []byte) (bool, error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return false, err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = os.Remove(tmpName)
	}()
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := os.Link(tmpName, path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return false, nil
		}
		return false, err
	}
	// Best-effort directory sync makes the new link durable across a crash on
	// filesystems that support directory fsync (Linux); unsupported platforms
	// return an error which must not turn a committed write into a failure.
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return true, nil
}
