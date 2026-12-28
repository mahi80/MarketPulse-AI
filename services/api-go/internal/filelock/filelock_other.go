//go:build !unix && !windows

package filelock

import (
	"fmt"
	"os"
)

// Fallback for non-unix builds: best-effort exclusive create marker. The lock
// is removed on Release; a crashed process leaves a stale marker that requires
// manual removal, which is fail-closed rather than risking two writers.
func lockFile(f *os.File) error {
	name := f.Name() + ".held"
	h, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		if os.IsExist(err) {
			return ErrLocked
		}
		return fmt.Errorf("filelock: create marker: %w", err)
	}
	_ = h.Close()
	return nil
}

func unlockFile(f *os.File) error {
	_ = os.Remove(f.Name() + ".held")
	return nil
}
