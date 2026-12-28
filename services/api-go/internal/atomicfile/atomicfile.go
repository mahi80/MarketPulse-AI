// Package atomicfile provides small helpers for writing files without exposing
// partially written content and without overwriting existing files.
package atomicfile

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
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
	if err := writeFull(tmp, data); err != nil {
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

// writeFull writes all bytes, rejecting a zero-progress write as io.ErrShortWrite.
func writeFull(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if n > 0 {
			b = b[n:]
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

// IsTempName reports whether name is an atomic-write temp file created by
// CreateTemp with a ".*.tmp" pattern, in either the dot-prefixed form
// ".<base>.<random>.tmp" (WriteExclusive, journals) or the legacy store form
// "<base>.<random>.tmp" (bars, runs, reviews, watchlists). The final two dot
// components must be a non-empty base and a numeric random suffix, so ordinary
// files are not misclassified.
func IsTempName(name string) bool {
	if name == "" || filepath.Base(name) != name || !strings.HasSuffix(name, ".tmp") {
		return false
	}
	trimmed := strings.TrimSuffix(name, ".tmp")
	dot := strings.LastIndex(trimmed, ".")
	if dot <= 0 || dot == len(trimmed)-1 {
		return false
	}
	for _, r := range trimmed[dot+1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// CleanupStaleTemps removes abandoned atomic-write temp files older than
// maxAge in dir. Only regular files whose names satisfy IsTempName are
// considered; symlinks, directories and recently modified files (possibly
// belonging to a concurrent writer) are left untouched. It returns the number
// of files removed.
func CleanupStaleTemps(dir string, maxAge time.Duration, now time.Time) (int, error) {
	if dir == "" || maxAge <= 0 {
		return 0, nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	cutoff := now.Add(-maxAge)
	removed := 0
	var firstErr error
		for _, e := range entries {
			name := e.Name()
			if !IsTempName(name) {
				continue
			}
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) && firstErr == nil {
				firstErr = err
			}
			continue
		}
		if !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed++
	}
	return removed, firstErr
}
